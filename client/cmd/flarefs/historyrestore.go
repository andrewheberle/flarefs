package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/backup"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/names"
	"github.com/andrewheberle/flarefs/client/internal/printable"
	"github.com/andrewheberle/flarefs/client/internal/session"
)

// A restore of many files from history works out a plan first, a list of
// plannedRestores, which planDeleted makes for --restore-all. A dry run prints
// the plan, and carryOut does what it says, with the same lines.

// deletedWindow is when what --restore-all restores was deleted, on the
// server's clock.
type deletedWindow struct {
	since time.Time
	// until is the last moment in the window, or zero for no end.
	until time.Time
}

func (w deletedWindow) before(ns int64) bool { return time.Unix(0, ns).Before(w.since) }
func (w deletedWindow) after(ns int64) bool {
	return !w.until.IsZero() && time.Unix(0, ns).After(w.until)
}

// newDeletedWindow parses --since and --until.
func newDeletedWindow(since, until string) (deletedWindow, error) {
	if since == "" {
		return deletedWindow{}, errors.New("--restore-all needs --since <time>, when the deleting to undo began: without it, everything deleted from the folder in the last 30 days would come back, including what people meant to delete")
	}
	var w deletedWindow
	var err error
	if w.since, err = parseMoment(since); err != nil {
		return deletedWindow{}, fmt.Errorf("--since %w", err)
	}
	if until == "" {
		return w, nil
	}
	if w.until, err = parseMoment(until); err != nil {
		return deletedWindow{}, fmt.Errorf("--until %w", err)
	}
	// The listing shows whole seconds, so one copied from it covers all of its second.
	if w.until.Nanosecond() == 0 {
		w.until = w.until.Add(time.Second - 1)
	}
	if w.until.Before(w.since) {
		return deletedWindow{}, fmt.Errorf("--until %q is before --since %q", until, since)
	}
	return w, nil
}

// parseMoment parses a date and time, which is local unless it has a zone, as
// the listings show them, or as --json does.
func parseMoment(s string) (time.Time, error) {
	for _, clock := range []string{"15:04:05", "15:04"} {
		for _, zone := range []string{"", "Z07:00", " Z07:00"} {
			for _, between := range []string{" ", "T"} {
				if t, err := time.ParseInLocation("2006-01-02"+between+clock+zone, s, time.Local); err == nil {
					return t, nil
				}
			}
		}
	}
	return time.Time{}, fmt.Errorf(`%q must be a date and time, such as "2026-12-24 09:00", which is local, or "2026-12-24T09:00:00Z"`, s)
}

// plannedRestore is what a restore of many files does with one file or folder.
type plannedRestore struct {
	// id is the deleted file's or folder's last ID.
	id     uint64
	folder bool
	// path is the path it had, and to where it's restored to.
	path, to []string
	// ref is the Generation restored, unset for a folder.
	ref       generationRef
	deletedNs int64
	// beside is whether to is beside path, where a run that was cut off may
	// have left an empty file.
	beside bool
	// leftOut is why the rules leave it out, or empty.
	leftOut string
	// skipped is why it can't be restored, though it should be, or nil.
	skipped error
}

// Why a plan skips something, which carryOut can find as well.
var (
	errPathTaken  = errors.New("something has its name now")
	errEmptyTaken = errors.New("an empty file has its name now, which may have been left by a run that was cut off: with --beside, this is restored beside it")
	errMaybeMade  = errors.New("something has its name now: an empty file if this made it as the connection dropped, which it can't tell, so it left it alone. With --beside, this is restored beside it")
	errAboveTaken = errors.New("a file now has the name of a folder it was in")
)

// errFolderThere is why a deleted folder needs nothing.
var errFolderThere = errors.New("a folder is there again")

// pathKey is path as the server compares paths (ADR 0011).
func pathKey(path []string) string {
	keys := make([]string, len(path))
	for i, name := range path {
		keys[i] = names.Key(name)
	}
	return strings.Join(keys, "/")
}

// planDeleted plans the restore of what was deleted at or under prefix in the
// window w. What isn't restored comes first, then folders, each after those
// above it, then files, each folder's together.
func planDeleted(ctx context.Context, c caller, prefix []string, w deletedWindow, beside bool) ([]plannedRestore, error) {
	p := deletedPlanner{c: c, window: w, beside: beside, newest: map[string]uint64{}, files: map[string]uint64{}, above: map[string]bool{}, live: map[string]*liveFolder{}}
	var found []*flarefsv1.DeletedFile
	err := eachDeleted(ctx, c, prefix, func(f *flarefsv1.DeletedFile) bool {
		if w.before(f.GetDeletedNs()) {
			return false
		}
		if !w.after(f.GetDeletedNs()) {
			found = append(found, f)
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	plan := make([]plannedRestore, 0, len(found))
	for _, f := range found {
		r, err := p.add(ctx, f)
		if err != nil {
			return nil, err
		}
		plan = append(plan, r)
	}
	slices.SortStableFunc(plan, func(a, b plannedRestore) int {
		if c := cmp.Compare(a.stage(), b.stage()); c != 0 || a.stage() == stageReport {
			return c
		}
		if a.folder {
			return cmp.Or(cmp.Compare(len(a.to), len(b.to)), cmp.Compare(pathKey(a.to), pathKey(b.to)))
		}
		return cmp.Or(cmp.Compare(pathKey(parentOf(a.to)), pathKey(parentOf(b.to))), cmp.Compare(pathKey(a.to), pathKey(b.to)))
	})
	return plan, nil
}

// stage is when carryOut comes to a plannedRestore: first those it only reports.
type stage int

const (
	stageReport stage = iota
	stageFolders
	stageFiles
)

func (r plannedRestore) stage() stage {
	switch {
	case r.leftOut != "" || r.skipped != nil:
		return stageReport
	case r.folder:
		return stageFolders
	default:
		return stageFiles
	}
}

// parentOf is the path of the folder that path is in.
func parentOf(path []string) []string { return path[:max(len(path)-1, 0)] }

// deletedPlanner plans the restore of deleted files and folders, which it's
// given newest first.
type deletedPlanner struct {
	c      caller
	window deletedWindow
	beside bool
	// The maps are by pathKey. newest holds the ID of the newest delete seen at
	// each path, and files those of the files that go back to their paths.
	newest, files map[string]uint64
	// above holds the paths that have to be folders for what's planned.
	above map[string]bool
	live  map[string]*liveFolder
}

func (p *deletedPlanner) add(ctx context.Context, f *flarefsv1.DeletedFile) (plannedRestore, error) {
	path := f.GetPath()
	r := plannedRestore{id: f.GetId(), folder: f.GetFolder() != nil, path: path, to: path, deletedNs: f.GetDeletedNs()}
	if !r.folder {
		r.ref = generationRef{id: f.GetNewest().GetId(), generation: f.GetNewest().GetGeneration()}
	}
	if len(path) == 0 {
		r.skipped = errors.New("the server gave no path for it")
		return r, nil
	}
	if !r.folder && strings.HasPrefix(path[len(path)-1], "~$") {
		r.leftOut = "it's an Office lock file"
		return r, nil
	}
	key := pathKey(path)
	if newer, ok := p.newest[key]; ok {
		r.leftOut = fmt.Sprintf("only the newest delete at a path is restored, which is %d's", newer)
		return r, nil
	}
	p.newest[key] = r.id
	for i := 1; i < len(path); i++ {
		if file, ok := p.files[pathKey(path[:i])]; ok {
			r.skipped = fmt.Errorf("file %d, which later had the name of a folder it was in, is restored instead", file)
			return r, nil
		}
	}
	if err := p.place(ctx, &r); err != nil {
		return r, err
	}
	if r.leftOut == "" && r.skipped == nil {
		for i := 1; i < len(path); i++ {
			p.above[pathKey(path[:i])] = true
		}
		if !r.folder && !r.beside {
			p.files[key] = r.id
		}
	}
	return r, nil
}

// place works out where r is restored to, from what's on the Volume now.
func (p *deletedPlanner) place(ctx context.Context, r *plannedRestore) error {
	folder, err := p.folderAt(ctx, parentOf(r.path))
	if err != nil {
		return err
	}
	if folder.isFile {
		r.skipped = errAboveTaken
		return nil
	}
	name := r.path[len(r.path)-1]
	now := folder.entries[names.Key(name)]
	switch {
	case now == nil && !r.folder && p.above[pathKey(r.path)]:
		p.goBeside(r, folder, errors.New("a folder that had its name later is restored instead"))
		return nil
	case now == nil:
		return nil
	}
	isFolder := now.GetKind() == flarefsv1.Kind_KIND_FOLDER
	if r.folder && isFolder {
		r.leftOut = errFolderThere.Error()
		return nil
	}
	if !isFolder {
		restored, err := p.restoredLater(ctx, now, r.deletedNs)
		if err != nil {
			return err
		}
		if restored {
			r.leftOut = "only the newest delete at a path is restored, and a newer one has been already"
			return nil
		}
	}
	taken := errPathTaken
	if !isFolder && now.GetGeneration() == 0 {
		taken = errEmptyTaken
	}
	p.goBeside(r, folder, taken)
	return nil
}

// goBeside has r, whose path is taken, restored beside it in folder, if it's a
// file and --beside was given. If not, it's skipped, as taken says.
func (p *deletedPlanner) goBeside(r *plannedRestore, folder *liveFolder, taken error) {
	if r.folder || !p.beside {
		r.skipped = taken
		return
	}
	name := besideName(r.path[len(r.path)-1], r.ref)
	to := slices.Concat(parentOf(r.path), []string{name})
	// Only a restore gives a file such a name, and one that has never been
	// saved wasn't finished.
	if now := folder.entries[names.Key(name)]; now != nil {
		if now.GetKind() != flarefsv1.Kind_KIND_FILE {
			r.skipped = fmt.Errorf("%w, and a folder has the name of the file beside it, %s", taken, shownPath(to))
			return
		}
		if now.GetGeneration() > 0 {
			r.leftOut = "it's been restored beside its path already, as " + shownPath(to)
			return
		}
	}
	r.to, r.beside = to, true
}

// restoredLater reports whether the file now is one deleted in the window, after
// deletedNs, that an earlier run restored: then that run left out what was
// deleted before it, as this one does. Its history then goes from the deleted
// file's last Generation to its own first, which has the same size and times,
// as a restore gives them. If they've been changed since, it can't tell.
func (p *deletedPlanner) restoredLater(ctx context.Context, now *flarefsv1.Entry, deletedNs int64) (bool, error) {
	reply, err := p.c.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_ListGenerations{ListGenerations: &flarefsv1.ListGenerations{Id: now.GetId()}}})
	if err != nil {
		var refusal *session.RefusalError
		if errors.As(err, &refusal) {
			return false, nil // It's gone since, or can't be told, so its name is only taken.
		}
		return false, fmt.Errorf("listing the Generations: %w", err)
	}
	next := &flarefsv1.HistoricGeneration{Id: now.GetId(), Size: now.GetSize(), CreatedNs: now.GetCreatedNs(), WrittenNs: now.GetWrittenNs()}
	for _, g := range reply.GetListGenerations().GetGenerations() {
		left := g.GetSupersededNs()
		if left <= deletedNs {
			break
		}
		if next.GetId() == now.GetId() && g.GetId() != now.GetId() {
			return !p.window.after(left) && next.GetSize() == g.GetSize() && next.GetCreatedNs() == g.GetCreatedNs() && next.GetWrittenNs() == g.GetWrittenNs(), nil
		}
		next = g
	}
	return false, nil
}

// liveFolder is what's at a folder's path now.
type liveFolder struct {
	// isFile is whether it, or one above it, is a file, and missing whether
	// nothing is there.
	isFile, missing bool
	// entries are what's in it, by names.Key.
	entries map[string]*flarefsv1.Entry
}

// folderAt returns what's at path, which it asks the server once. It lists the
// folder, as a call for each deleted file would cost far more.
func (p *deletedPlanner) folderAt(ctx context.Context, path []string) (*liveFolder, error) {
	key := pathKey(path)
	if f := p.live[key]; f != nil {
		return f, nil
	}
	// What's under a folder that's missing, or a file, is as it is.
	if len(path) > 0 {
		if f := p.live[pathKey(parentOf(path))]; f != nil && (f.isFile || f.missing) {
			p.live[key] = f
			return f, nil
		}
	}
	f, err := p.readFolder(ctx, path)
	if err != nil {
		return nil, err
	}
	p.live[key] = f
	return f, nil
}

func (p *deletedPlanner) readFolder(ctx context.Context, path []string) (*liveFolder, error) {
	reply, err := p.c.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Lookup{Lookup: &flarefsv1.Lookup{Path: path}}})
	var refusal *session.RefusalError
	if errors.As(err, &refusal) {
		switch refusal.Code {
		case flarefsv1.Code_CODE_NOT_FOUND:
			return &liveFolder{missing: true}, nil
		case flarefsv1.Code_CODE_PATH_NOT_FOUND:
			// One above it is missing, or a file.
			if len(path) > 1 {
				above, err := p.folderAt(ctx, parentOf(path))
				if err != nil {
					return nil, err
				}
				return &liveFolder{isFile: above.isFile, missing: !above.isFile}, nil
			}
		}
	}
	if err != nil {
		return nil, fmt.Errorf("looking up the folder /%s: %w", shownPath(path), err)
	}
	at := reply.GetLookup().GetEntry()
	if at.GetKind() != flarefsv1.Kind_KIND_FOLDER {
		return &liveFolder{isFile: true}, nil
	}
	reply, err = p.c.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_ReadDir{ReadDir: &flarefsv1.ReadDir{Folder: at.GetId()}}})
	if err != nil {
		return nil, fmt.Errorf("listing the folder /%s: %w", shownPath(path), err)
	}
	f := &liveFolder{entries: map[string]*flarefsv1.Entry{}}
	for _, e := range reply.GetReadDir().GetEntries() {
		f.entries[names.Key(e.GetName())] = e
	}
	return f, nil
}

// restoreAllDeleted restores what was deleted at or under cfg's prefix in its
// window, or with a dry run, prints what it would do.
func restoreAllDeleted(ctx context.Context, c caller, cfg historyConfig, out io.Writer) error {
	plan, err := planDeleted(ctx, c, cfg.deleted.prefix, *cfg.deleted.window, cfg.beside)
	if err != nil {
		return err
	}
	return carryOut(ctx, c, plan, &restoreReport{out: out, json: cfg.json, dryRun: cfg.deleted.dryRun})
}

// carryOut does what plan says, and reports each part of it, then the total. A
// failure on one file or folder doesn't stop the rest. It returns
// backup.ErrSkipped if any that should have been restored wasn't.
//
// Once ctx ends, it finishes the file it's on, so that none is left empty, and
// stops. At a Rollback it reports nothing more, as what it restored may be gone.
func carryOut(ctx context.Context, c caller, plan []plannedRestore, report *restoreReport) error {
	r := restorer{c: c, there: map[string]*flarefsv1.Entry{}, moved: map[string]bool{}}
	err := r.each(ctx, plan, report)
	if !isRolledBack(ctx) {
		r.putDatesBack(context.WithoutCancel(ctx))
	}
	if isRolledBack(ctx) {
		return errRolledBack
	}
	if printErr := report.total(); err == nil {
		err = printErr
	}
	if err == nil && report.skipped > 0 {
		err = fmt.Errorf("%w: %d skipped", backup.ErrSkipped, report.skipped)
	}
	return errors.Join(err, r.datesErr)
}

// restorer restores files and folders, and puts back the written time of each
// folder it makes anything in, which that moves. One that was there keeps its
// own too: an earlier run may have restored it, which nothing shows.
type restorer struct {
	c caller
	// The maps are by pathKey. there holds the folders it has made sure of, as
	// they were before anything was made in them, and moved those that
	// something has been made in since their written time was put back.
	there map[string]*flarefsv1.Entry
	moved map[string]bool
	// datesErr is the first error putting a folder's dates back.
	datesErr error
}

func (r *restorer) each(ctx context.Context, plan []plannedRestore, report *restoreReport) error {
	in := ""
	for _, p := range plan {
		if ctx.Err() != nil {
			return fmt.Errorf("stopped before it was done, so run it again to restore the rest: %w", context.Cause(ctx))
		}
		if p.stage() == stageReport || report.dryRun {
			if err := report.add(p, p.skipped); err != nil {
				return err
			}
			continue
		}
		// A file's own context, so that Ctrl-C can't leave one empty.
		doing := context.WithoutCancel(ctx)
		if p.stage() == stageFiles {
			// As each folder is done, so that one that's stopped leaves few.
			if folder := pathKey(parentOf(p.to)); folder != in {
				r.putDatesBack(doing)
				in = folder
			}
		}
		err := r.restore(doing, p)
		if isRolledBack(ctx) {
			return errRolledBack
		}
		if errors.Is(err, errFolderThere) {
			p.leftOut, err = errFolderThere.Error(), nil
		}
		if err != nil && !oneOnly(err) {
			return fmt.Errorf("stopped at %s, so run it again to restore the rest: %w", shownPath(p.to), err)
		}
		if err := report.add(p, err); err != nil {
			return err
		}
	}
	return nil
}

// oneOnly reports whether err, from restoring a file or folder, says nothing of
// whether the next can be.
func oneOnly(err error) bool {
	var refusal *session.RefusalError
	return errors.As(err, &refusal) || errors.Is(err, errPathTaken) || errors.Is(err, errMaybeMade) || errors.Is(err, errAboveTaken) || errors.Is(err, session.ErrConnectionLost) || errors.Is(err, session.ErrNoReply)
}

func (r *restorer) restore(ctx context.Context, p plannedRestore) error {
	parent := parentOf(p.to)
	err := r.ensure(ctx, parent)
	if err != nil {
		return err
	}
	if p.folder {
		return r.makeFolder(ctx, p.to, true)
	}
	r.moving(parent)
	disposition := flarefsv1.Disposition_DISPOSITION_CREATE
	if p.beside {
		disposition = flarefsv1.Disposition_DISPOSITION_OPEN_IF
	}
	err = restoreInto(ctx, r.c, p.to, disposition, p.id, p.ref)
	if isCode(err, flarefsv1.Code_CODE_EXISTS) {
		return errPathTaken
	}
	return err
}

// isCode reports whether err is the server's refusal with code.
func isCode(err error, code flarefsv1.Code) bool {
	var refusal *session.RefusalError
	return errors.As(err, &refusal) && refusal.Code == code
}

// ensure makes the folder at path if it's missing, and those above it.
func (r *restorer) ensure(ctx context.Context, path []string) error {
	key := pathKey(path)
	if len(path) == 0 || r.there[key] != nil {
		return nil
	}
	now, err := r.lookUp(ctx, path)
	if err != nil {
		return err
	}
	if now != nil {
		r.there[key] = now
		return nil
	}
	if err := r.ensure(ctx, parentOf(path)); err != nil {
		return err
	}
	return r.makeFolder(ctx, path, false)
}

// lookUp returns the folder at path, or nil if nothing is there.
func (r *restorer) lookUp(ctx context.Context, path []string) (*flarefsv1.Entry, error) {
	reply, err := r.c.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Lookup{Lookup: &flarefsv1.Lookup{Path: path}}})
	if isCode(err, flarefsv1.Code_CODE_NOT_FOUND) || isCode(err, flarefsv1.Code_CODE_PATH_NOT_FOUND) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("looking up the folder %s: %w", shownPath(path), err)
	}
	now := reply.GetLookup().GetEntry()
	if now.GetKind() != flarefsv1.Kind_KIND_FOLDER {
		return nil, errAboveTaken
	}
	return now, nil
}

// makeFolder makes the folder at path, which ensure has made sure of the one
// above. It does so by its path, as finding one by its ID reads every record of
// a deleted folder. With wanted, it returns errFolderThere if it's there, as it
// was planned to be restored.
func (r *restorer) makeFolder(ctx context.Context, path []string, wanted bool) error {
	r.moving(parentOf(path))
	made, err := restoreFolders(ctx, r.c, path)
	lost := errors.Is(err, session.ErrConnectionLost)
	if lost {
		// Asking again makes it only if the first didn't.
		made, err = restoreFolders(ctx, r.c, path)
	}
	if isCode(err, flarefsv1.Code_CODE_NOT_A_FOLDER) {
		if wanted {
			return errPathTaken
		}
		return errAboveTaken
	}
	if err != nil {
		return err
	}
	if len(made) > 0 {
		r.there[pathKey(path)] = made[len(made)-1].GetEntry()
		return nil
	}
	if r.there[pathKey(path)], err = r.lookUp(ctx, path); err != nil {
		return err
	}
	if wanted && !lost {
		return errFolderThere
	}
	return nil
}

// moving notes that something is made in the folder at path.
func (r *restorer) moving(path []string) {
	if key := pathKey(path); r.there[key] != nil {
		r.moved[key] = true
	}
}

// putDatesBack gives the folders that moved their written times again.
func (r *restorer) putDatesBack(ctx context.Context) {
	for key := range r.moved {
		err := setWritten(ctx, r.c, r.there[key])
		if errors.Is(err, session.ErrConnectionLost) {
			err = setWritten(ctx, r.c, r.there[key])
		}
		if err != nil && r.datesErr == nil {
			r.datesErr = fmt.Errorf("setting the written time of the folder %s: %w", printable.Line(r.there[key].GetName()), err)
		}
	}
	clear(r.moved)
}

// restoreReport prints what became of each file and folder of a plan, and
// counts them.
type restoreReport struct {
	out    io.Writer
	json   bool
	dryRun bool

	files, folders, skipped, leftOut int
}

// What a plannedLine says became of a file or folder, and a totalLine that it's the total.
const (
	resultRestored = "restored"
	resultWould    = "would_restore"
	resultSkipped  = "skipped"
	resultLeftOut  = "left_out"
	resultTotal    = "total"
)

// plannedLine is what became of one file or folder in a restore of many, as
// --json prints it.
type plannedLine struct {
	Result  string `json:"result"`
	ID      uint64 `json:"id"`
	Kind    string `json:"kind"`
	Deleted string `json:"deleted"`
	// Generation is left out for a folder.
	Generation string `json:"generation,omitempty"`
	// Path is where it was or would be restored to, or the path it had if it wasn't.
	Path string `json:"path"`
	// Reason is why it was skipped or left out.
	Reason string `json:"reason,omitempty"`
}

// totalLine is the last line --json prints of a restore of many.
type totalLine struct {
	Result  string `json:"result"`
	DryRun  bool   `json:"dry_run"`
	Files   int    `json:"files"`
	Folders int    `json:"folders"`
	Skipped int    `json:"skipped"`
	LeftOut int    `json:"left_out"`
}

// add reports p, which skipped kept from being restored if it isn't nil.
func (r *restoreReport) add(p plannedRestore, skipped error) error {
	line := plannedLine{Result: resultRestored, ID: p.id, Kind: kindFile, Deleted: jsonTime(p.deletedNs), Path: strings.Join(p.to, "/")}
	if p.folder {
		line.Kind = kindFolder
	} else {
		line.Generation = p.ref.String()
	}
	did := "Restored"
	switch {
	case p.leftOut != "":
		r.leftOut++
		did, line.Result, line.Reason = "Left out", resultLeftOut, p.leftOut
	case skipped != nil:
		r.skipped++
		did, line.Result, line.Reason = "Skipped", resultSkipped, printable.Error(skipped)
	default:
		if p.folder {
			r.folders++
		} else {
			r.files++
		}
		if r.dryRun {
			did, line.Result = "Would restore", resultWould
		}
	}
	var err error
	if line.Reason != "" {
		line.Path = strings.Join(p.path, "/")
	}
	switch {
	case r.json:
		err = printJSON(r.out, line)
	case line.Reason != "":
		_, err = fmt.Fprintf(r.out, "%s deleted %s %d, %s: %s\n", did, line.Kind, p.id, shownPath(p.path), line.Reason)
	case p.folder:
		_, err = fmt.Fprintf(r.out, "%s deleted folder %d to %s\n", did, p.id, shownPath(p.to))
	default:
		_, err = fmt.Fprintf(r.out, "%s deleted file %d, as %s, to %s\n", did, p.id, p.ref, shownPath(p.to))
	}
	if err != nil {
		return fmt.Errorf("printing what was restored: %w", err)
	}
	return nil
}

// total reports the count of each result.
func (r *restoreReport) total() error {
	var err error
	if r.json {
		err = printJSON(r.out, totalLine{Result: resultTotal, DryRun: r.dryRun, Files: r.files, Folders: r.folders, Skipped: r.skipped, LeftOut: r.leftOut})
	} else {
		did := "Restored"
		if r.dryRun {
			did = "Would restore"
		}
		_, err = fmt.Fprintf(r.out, "%s: files %d, folders %d, skipped %d, left out %d\n", did, r.files, r.folders, r.skipped, r.leftOut)
	}
	if err != nil {
		return fmt.Errorf("printing what was restored: %w", err)
	}
	return nil
}
