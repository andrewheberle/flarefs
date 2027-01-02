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
	// leftOut is why the rules leave it out, or empty.
	leftOut string
	// skipped is why it can't be restored, though it should be, or nil.
	skipped error
}

// Why a plan skips something, which carryOut can find as well.
var (
	errPathTaken  = errors.New("something has its name now")
	errAboveTaken = errors.New("a file now has the name of a folder it was in")
)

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
		if c := cmp.Compare(a.stage(), b.stage()); c != 0 || a.stage() == 0 {
			return c
		}
		if a.folder {
			return cmp.Or(cmp.Compare(len(a.to), len(b.to)), cmp.Compare(pathKey(a.to), pathKey(b.to)))
		}
		return cmp.Or(cmp.Compare(pathKey(parentOf(a.to)), pathKey(parentOf(b.to))), cmp.Compare(pathKey(a.to), pathKey(b.to)))
	})
	return plan, nil
}

// stage is when carryOut comes to r: what it only reports, then folders, then files.
func (r plannedRestore) stage() int {
	switch {
	case r.leftOut != "" || r.skipped != nil:
		return 0
	case r.folder:
		return 1
	default:
		return 2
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
	if !r.folder && p.above[key] {
		r.skipped = errors.New("a folder that had its name later is restored instead")
		return r, nil
	}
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
		if !r.folder && pathKey(r.to) == key {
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
	if now == nil {
		return nil
	}
	isFolder := now.GetKind() == flarefsv1.Kind_KIND_FOLDER
	if r.folder {
		if isFolder {
			r.leftOut = "a folder is there again"
		} else {
			r.skipped = errPathTaken
		}
		return nil
	}
	if !isFolder {
		restored, err := p.restoredLater(ctx, now.GetId(), r.deletedNs)
		if err != nil {
			return err
		}
		if restored {
			r.leftOut = "only the newest delete at a path is restored, and a newer one has been already"
			return nil
		}
	}
	if !p.beside {
		r.skipped = errPathTaken
		return nil
	}
	name = besideName(name, r.ref)
	r.to = slices.Concat(parentOf(r.path), []string{name})
	if folder.entries[names.Key(name)] != nil {
		r.leftOut = "it's been restored beside its path already, as " + shownPath(r.to)
	}
	return nil
}

// inheritWithin is how soon after a file leaves a name another has to take it
// to go on with its history (ADR 0022).
const inheritWithin = 15 * time.Second

// restoredLater reports whether file id got its history from a restore of a
// file deleted in the window, after deletedNs: a run that was stopped restored
// that one, and only it. Nothing but a restore gives a file the history of
// another that left the name more than inheritWithin before.
func (p *deletedPlanner) restoredLater(ctx context.Context, id uint64, deletedNs int64) (bool, error) {
	reply, err := p.c.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_ListGenerations{ListGenerations: &flarefsv1.ListGenerations{Id: id}}})
	if err != nil {
		var refusal *session.RefusalError
		if errors.As(err, &refusal) {
			return false, nil // It's gone since, or can't be told, so its name is only taken.
		}
		return false, fmt.Errorf("listing the Generations: %w", err)
	}
	next := reply.GetListGenerations().GetCurrent()
	for _, g := range reply.GetListGenerations().GetGenerations() {
		left := g.GetSupersededNs()
		if left <= deletedNs {
			break
		}
		if next != nil && next.BecameNs != nil && next.GetId() != g.GetId() && !p.window.after(left) &&
			next.GetBecameNs()-left > int64(inheritWithin) {
			return true, nil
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
	r := restorer{c: c, there: map[string]bool{}, dates: map[string]*flarefsv1.Entry{}, moved: map[string]bool{}}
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

// restorer restores files and folders, and puts back the dates of the folders
// it made, which making anything in them moves.
type restorer struct {
	c caller
	// The maps are by pathKey. there holds the folders it has made sure of,
	// dates those it gave their own dates, and moved those of them that
	// something has been made in since.
	there map[string]bool
	dates map[string]*flarefsv1.Entry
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
		if p.stage() == 0 || report.dryRun {
			if err := report.add(p, p.skipped); err != nil {
				return err
			}
			continue
		}
		// A file's own context, so that Ctrl-C can't leave one empty.
		doing := context.WithoutCancel(ctx)
		if p.stage() == 2 {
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
	return errors.As(err, &refusal) || errors.Is(err, session.ErrConnectionLost) || errors.Is(err, session.ErrNoReply)
}

func (r *restorer) restore(ctx context.Context, p plannedRestore) error {
	var err error
	if p.folder {
		err = r.makeFolder(ctx, &flarefsv1.RestoreFolder{Id: p.id}, p.to)
	} else if err = r.makeParent(ctx, parentOf(p.to)); err == nil {
		r.movedDate(parentOf(p.to))
		err = restoreInto(ctx, r.c, p.to, flarefsv1.Disposition_DISPOSITION_CREATE, p.id, p.ref)
	}
	var refusal *session.RefusalError
	if errors.As(err, &refusal) && refusal.Code == flarefsv1.Code_CODE_EXISTS {
		return fmt.Errorf("%w: %w", errPathTaken, err)
	}
	return err
}

// makeParent makes the folder at path, for a file, unless it's there.
func (r *restorer) makeParent(ctx context.Context, path []string) error {
	if len(path) == 0 || r.there[pathKey(path)] {
		return nil
	}
	return r.makeFolder(ctx, &flarefsv1.RestoreFolder{Path: path}, path)
}

// makeFolder makes the folder at path, as call asks, and any missing above it.
func (r *restorer) makeFolder(ctx context.Context, call *flarefsv1.RestoreFolder, path []string) error {
	made, err := restoreFolders(ctx, r.c, call, path)
	if err != nil {
		return err
	}
	r.there[pathKey(path)] = true
	// Everything below the first that was missing was missing too.
	first := len(path) - len(made)
	if len(made) == 0 || first < 0 {
		return nil
	}
	r.movedDate(path[:first])
	for i, f := range made {
		if f.GetRecorded() {
			r.dates[pathKey(path[:first+i+1])] = f.GetEntry()
		}
	}
	return nil
}

// movedDate notes that something is made in the folder at path.
func (r *restorer) movedDate(path []string) {
	if key := pathKey(path); r.dates[key] != nil {
		r.moved[key] = true
	}
}

// putDatesBack gives the folders that moved their written times again.
func (r *restorer) putDatesBack(ctx context.Context) {
	for key := range r.moved {
		if err := setWritten(ctx, r.c, r.dates[key]); err != nil && r.datesErr == nil {
			r.datesErr = fmt.Errorf("setting the written time of a restored folder, %s: %w", printable.Line(r.dates[key].GetName()), err)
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
