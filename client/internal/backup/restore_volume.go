package backup

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
)

const (
	// maxUpload is the largest chunk the server takes: the largest the client
	// cuts (ADR 0016). Older ones can be larger.
	maxUpload = 1 << 20
	// maxName is the longest name the server allows, in UTF-16 code units
	// (ADR 0011).
	maxName = 255
	// publishTries is how many times a file is given its content, if the
	// connection goes as it is.
	publishTries = 3
)

// Caller makes calls on a Session with the Volume.
type Caller interface {
	Call(ctx context.Context, msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error)
}

// VolumeRestoreConfig says how to restore to the Volume.
type VolumeRestoreConfig struct {
	Calls   Caller
	Uploads data.Uploader
	// DryRun is whether to change nothing in the Volume.
	DryRun bool
	// Beside is whether to restore to a new file or folder beside the one
	// that was backed up, with the name BesideName gives, and leave that one
	// as it is.
	Beside bool
	Each   EachFunc
	Logger *slog.Logger
}

// Reasons to skip a file that's in the Volume.
var (
	errChanged    = errors.New("it was changed while it was being restored")
	errFolderNow  = errors.New("a folder has its name now")
	errFileAbove  = errors.New("a file now has the name of a folder it was in")
	errFileNow    = errors.New("a file has its name now")
	errTooLarge   = fmt.Errorf("the Volume lacks one of its chunks, which is from an old client and larger than the server now takes: restore the file to a local folder, and copy it from there")
	errLost       = errors.New("the Volume lost one of its chunks while it was being restored")
	errVolumeFull = errors.New("the Volume has reached its size")
)

// volumeRestore is a restore to the Volume in progress.
type volumeRestore struct {
	walk

	cfg VolumeRestoreConfig
	// above is the path to the folder to restore into.
	above []string
	// fresh holds the folders made, by pathKey, as nothing needs looking for
	// in one.
	fresh map[string]bool
	// counted holds the chunks a dry run would have uploaded by now.
	counted map[[32]byte]bool
}

// RestoreToVolume puts the file or folder at, with everything in it, back
// into the Volume the Backup is of, as an ordinary client would save it. A
// file that's there gets the content as its next Generation, so its history
// keeps what it had. It deletes nothing. It returns ErrSkipped if it had to
// leave any file out.
func (s *Snapshot) RestoreToVolume(ctx context.Context, at Found, cfg VolumeRestoreConfig) (_ Restored, err error) {
	ctx, span := tracing.Start(ctx, "backup restore to volume")
	defer tracing.End(span, &err)
	name := at.Name
	if cfg.Beside {
		if at.ID == s.root.ID {
			return Restored{}, errors.New("the whole Volume has nothing to be beside: name a file or folder in it")
		}
		name = s.BesideName(at.Entry)
	}
	r := &volumeRestore{
		walk:  walk{s: s, each: cfg.Each, log: cfg.Logger, logged: time.Now()},
		cfg:   cfg,
		above: folderOf(at.Path),
		fresh: map[string]bool{}, counted: map[[32]byte]bool{},
	}
	return r.all(ctx, at, name, r.one)
}

// BesideName is the name e gets when it's restored beside the one that was
// backed up: "<name> (restored <snapshot ID>)<extension>". A name too long
// loses the end of its stem.
func (s *Snapshot) BesideName(e Entry) string {
	stem, ext := e.Name, ""
	if i := strings.LastIndexByte(e.Name, '.'); i > 0 && !e.Folder {
		stem, ext = e.Name[:i], e.Name[i:]
	}
	tag := fmt.Sprintf(" (restored %s)", s.ID)
	if utf16Len(tag)+utf16Len(ext) >= maxName {
		// An extension this long is no extension worth keeping.
		stem, ext = e.Name, ""
	}
	runes := []rune(stem)
	for utf16Len(string(runes)) > maxName-utf16Len(tag)-utf16Len(ext) {
		runes = runes[:len(runes)-1]
	}
	return string(runes) + tag + ext
}

func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }

// pathKey is path as a key of a map. No name has a / in it.
func pathKey(path []string) string { return strings.Join(path, "/") }

func (r *volumeRestore) one(ctx context.Context, to []string, e Entry) (Action, error) {
	target := slices.Concat(r.above, to)
	if e.Folder {
		return r.folder(ctx, target)
	}
	return r.file(ctx, target, e)
}

// folder makes the folder at target, if it isn't there.
func (r *volumeRestore) folder(ctx context.Context, target []string) (Action, error) {
	created := r.fresh[pathKey(folderOf(target))]
	if r.cfg.DryRun {
		if !created {
			now, err := r.lookup(ctx, target)
			switch {
			case err != nil:
				return 0, err
			case now != nil && now.GetKind() != flarefsv1.Kind_KIND_FOLDER:
				return 0, skipError{errFileNow}
			}
			created = now == nil
		}
	} else {
		var err error
		if created, err = r.makeFolder(ctx, target); err != nil {
			return 0, err
		}
	}
	if !created {
		if r.cfg.Beside {
			return 0, skipError{errTaken}
		}
		return Unchanged, nil
	}
	r.fresh[pathKey(target)] = true
	return Created, nil
}

// makeFolder makes the folder at path, and any above it, unless it's there,
// and reports whether it did.
func (r *volumeRestore) makeFolder(ctx context.Context, path []string) (bool, error) {
	reply, err := r.cfg.Calls.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Open{Open: &flarefsv1.Open{
		Path:        path,
		Disposition: flarefsv1.Disposition_DISPOSITION_OPEN_IF,
		Want:        flarefsv1.Want_WANT_FOLDER,
		// Asking for no access, it registers no Handle to release.
		Access: &flarefsv1.Access{},
		Share:  &flarefsv1.Access{Read: true, Write: true, Delete: true},
	}}})
	switch codeOf(err) {
	case flarefsv1.Code_CODE_PATH_NOT_FOUND:
		if len(path) < 2 {
			return false, fmt.Errorf("making a folder: %w", err)
		}
		if _, err := r.makeFolder(ctx, folderOf(path)); err != nil {
			if errors.Is(err, errFileNow) {
				return false, skipError{errFileAbove}
			}
			return false, err
		}
		return r.makeFolder(ctx, path)
	case flarefsv1.Code_CODE_NOT_A_FOLDER:
		return false, skipError{errFileNow}
	}
	if err != nil {
		return false, refused("making a folder", err)
	}
	return reply.GetOpen().GetCreated(), nil
}

// lookup returns what's at path in the Volume, or nil if nothing is. It
// skips what's at path if a file has the name of a folder above it.
func (r *volumeRestore) lookup(ctx context.Context, path []string) (*flarefsv1.Entry, error) {
	reply, err := r.cfg.Calls.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Lookup{Lookup: &flarefsv1.Lookup{Path: path}}})
	switch codeOf(err) {
	case flarefsv1.Code_CODE_NOT_FOUND:
		return nil, nil
	case flarefsv1.Code_CODE_PATH_NOT_FOUND:
		// A folder above it has gone, or is a file.
		above, err := r.lookup(ctx, folderOf(path))
		if err == nil && above != nil && above.GetKind() != flarefsv1.Kind_KIND_FOLDER {
			err = skipError{errFileAbove}
		}
		return nil, err
	}
	if err != nil {
		return nil, refused("looking up a file", err)
	}
	e := reply.GetLookup().GetEntry()
	if e == nil {
		return nil, errors.New("the server answered Lookup with something else")
	}
	return e, nil
}

// file gives the file at target the content of e, making it if it's gone.
// Every chunk the Volume lacks is uploaded first, so the file is open only
// for the Commit, and nobody sees it in part.
func (r *volumeRestore) file(ctx context.Context, target []string, e Entry) (Action, error) {
	extents, err := r.s.Extents(ctx, e)
	if err != nil {
		return 0, r.unread(ctx, err)
	}
	var now *flarefsv1.Entry
	if !r.fresh[pathKey(folderOf(target))] {
		if now, err = r.lookup(ctx, target); err != nil {
			return 0, err
		}
	}
	if now != nil {
		if r.cfg.Beside {
			return 0, skipError{errTaken}
		}
		if now.GetKind() != flarefsv1.Kind_KIND_FILE {
			return 0, skipError{errFolderNow}
		}
		same, err := r.holds(ctx, now, e, extents)
		if err != nil {
			return 0, err
		}
		if same {
			return Unchanged, nil
		}
	}
	lacks, err := r.missing(ctx, extents)
	if err != nil {
		return 0, err
	}
	if now != nil && (r.cfg.DryRun || len(lacks) > 0) {
		// Find out that it can't be written to before uploading its chunks.
		if err := r.probe(ctx, target); err != nil {
			return 0, err
		}
	}
	if err := r.upload(ctx, lacks); err != nil {
		return 0, err
	}
	did := Created
	if now != nil {
		did = Replaced
	}
	if r.cfg.DryRun {
		return did, nil
	}
	return did, r.settle(ctx, target, now, e, extents)
}

// settle publishes the file, and does so again if the connection goes before
// it's known whether it was.
func (r *volumeRestore) settle(ctx context.Context, target []string, was *flarefsv1.Entry, e Entry, extents []Extent) error {
	based := was
	for try := 1; ; try++ {
		err := r.publish(ctx, target, based, e, extents)
		if err == nil || try == publishTries || !unsure(err) {
			return err
		}
		now, err := r.lookup(ctx, target)
		if err != nil {
			return err
		}
		if now != nil && now.GetKind() == flarefsv1.Kind_KIND_FILE {
			// An empty file where there was none is the one it made, whose
			// Commit didn't land.
			if was == nil && now.GetSize() == 0 {
				based = now
				continue
			}
			if was == nil || now.GetGeneration() != was.GetGeneration() || now.GetId() != was.GetId() {
				if landed, err := r.holds(ctx, now, e, extents); err != nil || landed {
					return err
				}
			}
		}
		if !sameGeneration(now, was) {
			return skipError{errChanged}
		}
	}
}

// sameGeneration reports whether a and b are one Generation of one file, or
// both nil.
func sameGeneration(a, b *flarefsv1.Entry) bool {
	return (a == nil) == (b == nil) && a.GetId() == b.GetId() && a.GetGeneration() == b.GetGeneration()
}

// unsure reports whether err leaves unknown whether a call was applied, or
// says that its Handle went with the connection.
func unsure(err error) bool {
	return errors.Is(err, session.ErrConnectionLost) || codeOf(err) == flarefsv1.Code_CODE_NO_HANDLE
}

// holds reports whether the file now has the content of e.
func (r *volumeRestore) holds(ctx context.Context, now *flarefsv1.Entry, e Entry, extents []Extent) (bool, error) {
	if now.GetSize() != e.Size {
		return false, nil
	}
	if e.Size == 0 {
		return true, nil
	}
	reply, err := r.cfg.Calls.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_GetExtents{GetExtents: &flarefsv1.GetExtents{Id: now.GetId()}}})
	if err != nil {
		return false, refused("reading a file's extents", err)
	}
	return slices.EqualFunc(reply.GetGetExtents().GetExtents(), extents, func(a *flarefsv1.Extent, b Extent) bool {
		return a.GetLength() == b.Length && slices.Equal(a.GetSha256(), b.SHA256[:])
	}), nil
}

// missing returns those of extents whose chunks the Volume lacks, each once.
func (r *volumeRestore) missing(ctx context.Context, extents []Extent) ([]Extent, error) {
	byHash := make(map[[32]byte]Extent, len(extents))
	var hashes [][]byte
	for _, x := range extents {
		if _, ok := byHash[x.SHA256]; !ok {
			byHash[x.SHA256] = x
			hashes = append(hashes, x.SHA256[:])
		}
	}
	if len(hashes) == 0 {
		return nil, nil
	}
	reply, err := r.cfg.Calls.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_MissingChunks{MissingChunks: &flarefsv1.MissingChunks{Hashes: hashes}}})
	if err != nil {
		return nil, refused("asking which chunks are missing", err)
	}
	var lacks []Extent
	for _, h := range reply.GetMissingChunks().GetMissing() {
		if len(h) != 32 {
			return nil, errors.New("the server listed a missing chunk with a bad hash")
		}
		x, ok := byHash[[32]byte(h)]
		if !ok {
			return nil, errors.New("the server listed a missing chunk that wasn't asked about")
		}
		if x.Length > maxUpload {
			return nil, skipError{errTooLarge}
		}
		lacks = append(lacks, x)
	}
	return lacks, nil
}

// upload uploads the chunks of lacks from the Backup, or for a dry run
// checks that the Backup has them.
func (r *volumeRestore) upload(ctx context.Context, lacks []Extent) error {
	if r.cfg.DryRun {
		for _, x := range lacks {
			if err := r.s.hasChunk(ctx, x); err != nil {
				return r.unread(ctx, err)
			}
		}
		for _, x := range lacks {
			if !r.counted[x.SHA256] {
				r.counted[x.SHA256] = true
				r.uploaded(x)
			}
		}
		return nil
	}
	upCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	slots := make(chan struct{}, data.MaxTransfers)
	var wg sync.WaitGroup
	var readErr error
	sent := 0
	for _, x := range lacks {
		select {
		case slots <- struct{}{}:
		case <-upCtx.Done():
		}
		if upCtx.Err() != nil {
			break
		}
		// One at a time, as a Snapshot is read.
		b, err := r.s.Chunk(ctx, x)
		if err != nil {
			readErr = r.unread(ctx, err)
			break
		}
		sent++
		wg.Go(func() {
			defer func() { <-slots }()
			if err := r.cfg.Uploads.Upload(upCtx, x.SHA256, b); err != nil {
				cancel(err)
			}
		})
		r.progress()
	}
	wg.Wait()
	if err := context.Cause(upCtx); err != nil {
		return fmt.Errorf("uploading a file's chunks: %w", err)
	}
	for _, x := range lacks[:sent] {
		r.uploaded(x)
	}
	return readErr
}

func (r *volumeRestore) uploaded(x Extent) {
	r.done.Uploaded++
	r.done.UploadedBytes += uint64(x.Length)
}

// openToWrite opens the file at target to write to it. With create it makes
// the file, which then can't be there.
func (r *volumeRestore) openToWrite(ctx context.Context, target []string, create bool) (*flarefsv1.OpenResult, error) {
	open := &flarefsv1.Open{
		Path:        target,
		Disposition: flarefsv1.Disposition_DISPOSITION_OPEN,
		Want:        flarefsv1.Want_WANT_FILE,
		Access:      &flarefsv1.Access{Write: true},
		Share:       &flarefsv1.Access{Read: true, Write: true, Delete: true},
	}
	if create {
		// Deleting it is for a Commit that's refused. Nobody else can write
		// to it or take it meanwhile.
		open.Disposition = flarefsv1.Disposition_DISPOSITION_CREATE
		open.Access.Delete = true
		open.Share = &flarefsv1.Access{Read: true}
	}
	reply, err := r.cfg.Calls.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Open{Open: open}})
	if err != nil {
		return nil, refused("opening a file", err)
	}
	if reply.GetOpen().GetEntry() == nil {
		return nil, errors.New("the server answered Open with something else")
	}
	return reply.GetOpen(), nil
}

// release releases the Handle. If that fails, the server releases it when
// the Session ends.
func (r *volumeRestore) release(ctx context.Context, handle uint64) {
	if _, err := r.cfg.Calls.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Release{Release: &flarefsv1.Release{Handle: handle}}}); err != nil {
		r.log.Debug("releasing a file's Handle", slog.Any("err", err))
	}
}

// probe checks that the file at target can be opened to write to.
func (r *volumeRestore) probe(ctx context.Context, target []string) error {
	opened, err := r.openToWrite(ctx, target, false)
	if err != nil {
		return err
	}
	r.release(context.WithoutCancel(ctx), opened.GetHandle())
	return nil
}

// publish makes e's content the next Generation of the file based, at
// target, or of a new one if it's nil.
func (r *volumeRestore) publish(ctx context.Context, target []string, based *flarefsv1.Entry, e Entry, extents []Extent) error {
	if err := ctx.Err(); err != nil {
		return err //nolint:wrapcheck // the caller says what was interrupted.
	}
	// Stopping in the middle could leave an empty file.
	ctx = context.WithoutCancel(ctx)
	create := based == nil
	opened, err := r.openToWrite(ctx, target, create)
	if create && codeOf(err) == flarefsv1.Code_CODE_PATH_NOT_FOUND && len(target) > 1 {
		if _, err := r.makeFolder(ctx, folderOf(target)); err != nil {
			if errors.Is(err, errFileNow) {
				return skipError{errFileAbove}
			}
			return err
		}
		opened, err = r.openToWrite(ctx, target, create)
	}
	if err != nil {
		return err
	}
	defer r.release(ctx, opened.GetHandle())
	if !create && !sameGeneration(opened.GetEntry(), based) {
		return skipError{errChanged}
	}
	err = r.commit(ctx, opened, e, extents)
	if codeOf(err) == flarefsv1.Code_CODE_MISSING_CHUNK {
		// One has gone since, such as by garbage collection.
		var lacks []Extent
		if lacks, err = r.missing(ctx, extents); err == nil {
			if err = r.upload(ctx, lacks); err == nil {
				err = r.commit(ctx, opened, e, extents)
			}
		}
		if codeOf(err) == flarefsv1.Code_CODE_MISSING_CHUNK {
			err = skipError{errLost}
		}
	}
	if err != nil && create && !unsure(err) && !errors.Is(err, session.ErrDisconnected) {
		// Nothing was committed, so the file is still empty.
		if _, delErr := r.cfg.Calls.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_SetDelete{SetDelete: &flarefsv1.SetDelete{
			Id: opened.GetEntry().GetId(), Handle: opened.GetHandle(), DeletePending: true,
		}}}); delErr != nil {
			return errors.Join(err, fmt.Errorf("removing the empty file it made: %w", delErr))
		}
	}
	return err
}

func (r *volumeRestore) commit(ctx context.Context, opened *flarefsv1.OpenResult, e Entry, extents []Extent) error {
	list := make([]*flarefsv1.Extent, len(extents))
	for i, x := range extents {
		list[i] = &flarefsv1.Extent{Sha256: x.SHA256[:], Length: x.Length}
	}
	_, err := r.cfg.Calls.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Commit{Commit: &flarefsv1.Commit{
		Id: opened.GetEntry().GetId(), Handle: opened.GetHandle(), BaseGeneration: opened.GetEntry().GetGeneration(),
		Size: e.Size, Extents: list, WrittenNs: &e.WrittenNs, CreatedNs: &e.CreatedNs,
	}}})
	return refused("committing a file", err)
}

// codeOf is the code err was refused with, or CODE_UNSPECIFIED if it isn't a
// refusal.
func codeOf(err error) flarefsv1.Code {
	var refusal *session.RefusalError
	if errors.As(err, &refusal) {
		return refusal.Code
	}
	return flarefsv1.Code_CODE_UNSPECIFIED
}

// refused returns the error for a call that failed with err, or nil if err
// is. One that's about the file alone skips it, and any other stops the
// restore.
func refused(doing string, err error) error {
	if err == nil {
		return nil
	}
	err = fmt.Errorf("%s: %w", doing, err)
	var why error
	switch codeOf(err) {
	case flarefsv1.Code_CODE_SHARING_VIOLATION:
		why = errors.New("it's open elsewhere")
	case flarefsv1.Code_CODE_ACCESS_DENIED:
		why = errors.New("it's read-only")
	case flarefsv1.Code_CODE_DELETE_PENDING:
		why = errors.New("it, or its folder, is being deleted")
	case flarefsv1.Code_CODE_STALE_GENERATION, flarefsv1.Code_CODE_NOT_FOUND, flarefsv1.Code_CODE_PATH_NOT_FOUND:
		why = errChanged
	case flarefsv1.Code_CODE_EXISTS:
		why = errTaken
	case flarefsv1.Code_CODE_IS_A_FOLDER:
		why = errFolderNow
	case flarefsv1.Code_CODE_INVALID_NAME:
		why = errors.New("the Volume can't have a file at its path")
	case flarefsv1.Code_CODE_NO_SPACE:
		return fmt.Errorf("%w: %w", errVolumeFull, err)
	default:
		return err
	}
	return skipError{fmt.Errorf("%w (%w)", why, err)}
}
