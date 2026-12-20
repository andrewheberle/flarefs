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
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

const (
	// maxUpload is the largest chunk the server takes: the largest the client
	// cuts (ADR 0016). Older ones can be larger.
	maxUpload = 1 << 20
	// maxName is the longest name the server allows, in UTF-16 code units
	// (ADR 0011), and maxPath the longest path, with one for each name's
	// separator.
	maxName = 255
	maxPath = 32_767
	// publishTries is how many times a file is opened, and then given its
	// content, if the connection drops as it is.
	publishTries = 3
	// settleTimeout is how long each of those tries can go on for, as a call
	// that's sent again after each drop could otherwise never end. It leaves
	// time for a reconnect and a slow reply or two.
	settleTimeout = 5 * time.Minute
	// attributeArchive is FILE_ATTRIBUTE_ARCHIVE.
	attributeArchive = 0x20
)

// Caller makes calls on a Session with the Volume. If its connection drops,
// the Session has to be resumed with the Handles opened and not released
// since (ADR 0040), or the server holds them against this restore too.
type Caller interface {
	Call(ctx context.Context, msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error)
}

// VolumeRestoreConfig says how to restore to the Volume.
type VolumeRestoreConfig struct {
	Calls   Caller
	Uploads data.Uploader
	// Concurrency is how many files are restored at once, and how many chunks
	// are uploaded at once for all of them.
	Concurrency int
	// DryRun is whether to change nothing in the Volume.
	DryRun bool
	// Beside is whether to restore to a new file or folder beside the one
	// that was backed up, with the name BesideName gives, and leave that one
	// as it is.
	Beside bool
	// IntoExisting is whether the whole Volume can be restored into one that
	// has files in it already. A single file or folder always can.
	IntoExisting bool
	Each         EachFunc
	Logger       *slog.Logger
}

// ErrNotEmpty is returned for a restore of the whole Volume into one that has
// files in it, unless VolumeRestoreConfig.IntoExisting is set.
var ErrNotEmpty = errors.New("the Volume has files in it already")

// Reasons to skip a file that's in the Volume.
var (
	errChanged    = errors.New("it was changed while it was being restored")
	errFolderNow  = errors.New("a folder has its name now")
	errFileAbove  = errors.New("a file now has the name of a folder it was in")
	errFileNow    = errors.New("a file has its name now")
	errTooLarge   = fmt.Errorf("the Volume lacks one of its chunks, which is from an old client and larger than the server now takes: restore the file to a local folder, and copy it from there")
	errLost       = errors.New("the Volume lost one of its chunks while it was being restored")
	errMaybeOver  = errors.New("it was changed after the connection dropped, so it isn't known whether it was restored before that")
	errMaybeMade  = errors.New("something with its name is there now: an empty file if the restore made it as the connection dropped, which it can't tell, so it left it alone")
	errBadPath    = errors.New("the Volume can't have a file at its path")
	errVolumeFull = errors.New("the Volume has reached its size")
)

// volumeRestore is a restore to the Volume in progress.
type volumeRestore struct {
	walk

	cfg VolumeRestoreConfig
	// above is the path to the folder to restore into.
	above []string
	// uploads has a slot for each chunk that can be uploaded at once. A chunk
	// is in memory only while it has one.
	uploads slots

	// mu guards what's below, which the files being restored share.
	mu sync.Mutex
	// fresh holds the folders made, by pathKey, as nothing needs looking for
	// in one.
	fresh map[string]bool
	// counted holds the chunks a dry run would have uploaded by now.
	counted map[[32]byte]bool
	// claims holds the chunks of the files being restored now.
	claims map[[32]byte]*claim
	// uploaded counts the chunks uploaded, and uploadedBytes their size.
	uploaded      int
	uploadedBytes uint64
}

// slots limits how many of something happen at once.
type slots chan struct{}

// take waits for a slot, and reports whether it got one before ctx ended.
func (s slots) take(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	select {
	case s <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (s slots) free() { <-s }

// claim is a chunk that files being restored now have. It's there from before
// the first of them asks whether the Volume lacks the chunk until the last is
// done, so that however many are told it does, the chunk is uploaded once.
type claim struct {
	// files is how many have it.
	files int
	// turn is held to upload the chunk.
	turn slots
	// uploads is how many times they have uploaded it, which is more than once
	// only if the Volume lost it in between. The restore's mu guards it.
	uploads int
}

// lack is a chunk the Volume lacked when a file being restored asked.
type lack struct {
	Extent
	// uploads is its claim's, from before the file asked. If that has grown
	// since, the Volume has been given the chunk.
	uploads int
}

// claim claims the chunks of extents for a file, until the function it returns
// is called.
func (r *volumeRestore) claim(extents []Extent) func() {
	each := map[[32]byte]bool{}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, x := range extents {
		if each[x.SHA256] {
			continue
		}
		each[x.SHA256] = true
		c := r.claims[x.SHA256]
		if c == nil {
			c = &claim{turn: make(slots, 1)}
			r.claims[x.SHA256] = c
		}
		c.files++
	}
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		for hash := range each {
			c := r.claims[hash]
			if c.files--; c.files == 0 {
				delete(r.claims, hash)
			}
		}
	}
}

// claimed returns the claim on x, which the file being restored has.
func (r *volumeRestore) claimed(x Extent) *claim {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.claims[x.SHA256]
}

// sent reports whether x has been uploaded since the file being restored asked
// for it.
func (r *volumeRestore) sent(x lack) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.claims[x.SHA256].uploads > x.uploads
}

// isFresh reports whether the restore made the folder at path.
func (r *volumeRestore) isFresh(path []string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fresh[pathKey(path)]
}

// RestoreToVolume puts the file or folder at, with everything in it, back
// into the Volume the Backup is of, as an ordinary client would save it. A
// file that's there gets the content as its next Generation, so its history
// keeps what it had. It deletes nothing. It returns ErrSkipped if it had to
// leave any file out.
func (s *Snapshot) RestoreToVolume(ctx context.Context, at Found, cfg VolumeRestoreConfig) (_ Restored, err error) {
	ctx, span := tracing.Start(ctx, "backup restore to volume")
	defer tracing.End(span, &err)
	if cfg.Concurrency < 1 {
		return Restored{}, fmt.Errorf("the concurrency must be at least 1, not %d", cfg.Concurrency)
	}
	name := at.Name
	if cfg.Beside {
		if at.ID == s.root.ID {
			return Restored{}, errors.New("the whole Volume has nothing to be beside: name a file or folder in it")
		}
		if name = s.BesideName(at.Entry); utf16Len(name) > maxName {
			return Restored{}, fmt.Errorf("the snapshot's ID %q is too long to name a file after", s.ID)
		}
	}
	if at.ID == s.root.ID && !cfg.IntoExisting {
		if err := checkEmpty(ctx, cfg.Calls); err != nil {
			return Restored{}, err
		}
	}
	r := &volumeRestore{
		walk:    walk{s: s, each: cfg.Each, log: cfg.Logger},
		cfg:     cfg,
		above:   folderOf(at.Path),
		uploads: make(slots, cfg.Concurrency),
		fresh:   map[string]bool{}, counted: map[[32]byte]bool{}, claims: map[[32]byte]*claim{},
	}
	done, err := r.all(ctx, at, name, cfg.Concurrency, r.one)
	done.Uploaded, done.UploadedBytes = r.uploaded, r.uploadedBytes
	return done, err
}

// checkEmpty returns ErrNotEmpty if there's anything in the Volume.
func checkEmpty(ctx context.Context, calls Caller) error {
	reply, err := calls.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_ReadDir{ReadDir: &flarefsv1.ReadDir{Folder: vfs.RootID}}})
	if err != nil {
		return fmt.Errorf("checking that the Volume is empty: %w", err)
	}
	if reply.GetReadDir() == nil {
		return errors.New("the server answered ReadDir with something else")
	}
	if len(reply.GetReadDir().GetEntries()) > 0 {
		return ErrNotEmpty
	}
	return nil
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
	for len(runes) > 0 && utf16Len(string(runes)) > maxName-utf16Len(tag)-utf16Len(ext) {
		runes = runes[:len(runes)-1]
	}
	return string(runes) + tag + ext
}

func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }

// pathKey is path as a key of a map. No name has a / in it.
func pathKey(path []string) string { return strings.Join(path, "/") }

func (r *volumeRestore) one(ctx context.Context, to []string, e Entry) (Action, error) {
	target := slices.Concat(r.above, to)
	length := 0
	for _, name := range target {
		length += utf16Len(name) + 1
	}
	if length > maxPath {
		return 0, skipError{errBadPath}
	}
	if e.Folder {
		return r.folder(ctx, target, e)
	}
	return r.file(ctx, target, e)
}

// folder makes the folder at target as e was, if it isn't there.
func (r *volumeRestore) folder(ctx context.Context, target []string, e Entry) (Action, error) {
	created := r.isFresh(folderOf(target))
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
		if created, err = r.makeFolder(ctx, target, e.Attributes); err != nil {
			return 0, err
		}
	}
	if !created {
		if r.cfg.Beside {
			return 0, skipError{errTaken}
		}
		return Unchanged, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fresh[pathKey(target)] = true
	return Created, nil
}

// makeFolder makes the folder at path with these attributes, and any above it
// with none, unless it's there, and reports whether it did.
func (r *volumeRestore) makeFolder(ctx context.Context, path []string, attributes uint32) (bool, error) {
	reply, err := r.cfg.Calls.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Open{Open: &flarefsv1.Open{
		Path:        path,
		Disposition: flarefsv1.Disposition_DISPOSITION_OPEN_IF,
		Want:        flarefsv1.Want_WANT_FOLDER,
		Attributes:  attributes,
		// Asking for no access, it registers no Handle to release.
		Access: &flarefsv1.Access{},
		Share:  &flarefsv1.Access{Read: true, Write: true, Delete: true},
	}}})
	switch codeOf(err) {
	case flarefsv1.Code_CODE_PATH_NOT_FOUND:
		if len(path) < 2 {
			return false, fmt.Errorf("making a folder: %w", err)
		}
		if _, err := r.makeFolder(ctx, folderOf(path), 0); err != nil {
			if errors.Is(err, errFileNow) {
				return false, skipError{errFileAbove}
			}
			return false, err
		}
		return r.makeFolder(ctx, path, attributes)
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
	if !r.isFresh(folderOf(target)) {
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
	defer r.claim(extents)()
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
	return did, r.publish(ctx, target, now, e, extents)
}

// sameGeneration reports whether a and b are one Generation of one file.
func sameGeneration(a, b *flarefsv1.Entry) bool {
	return a.GetId() == b.GetId() && a.GetGeneration() == b.GetGeneration()
}

// unsure reports whether err leaves unknown whether a call was applied, or
// says that its Handle has gone.
func unsure(err error) bool {
	return errors.Is(err, session.ErrConnectionLost) || errors.Is(err, session.ErrNoReply) || codeOf(err) == flarefsv1.Code_CODE_NO_HANDLE
}

// holds reports whether the file now has the content of e. It skips the file
// if that has changed since now was read.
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
	if reply.GetGetExtents().GetGeneration() != now.GetGeneration() {
		return false, skipError{errChanged}
	}
	return slices.EqualFunc(reply.GetGetExtents().GetExtents(), extents, func(a *flarefsv1.Extent, b Extent) bool {
		return a.GetLength() == b.Length && slices.Equal(a.GetSha256(), b.SHA256[:])
	}), nil
}

// missing returns those of extents, which the file being restored has claimed,
// whose chunks the Volume lacks, each once.
func (r *volumeRestore) missing(ctx context.Context, extents []Extent) ([]lack, error) {
	byHash := make(map[[32]byte]lack, len(extents))
	var hashes [][]byte
	r.mu.Lock()
	for _, x := range extents {
		if _, ok := byHash[x.SHA256]; !ok {
			byHash[x.SHA256] = lack{Extent: x, uploads: r.claims[x.SHA256].uploads}
			hashes = append(hashes, x.SHA256[:])
		}
	}
	r.mu.Unlock()
	if len(hashes) == 0 {
		return nil, nil
	}
	reply, err := r.cfg.Calls.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_MissingChunks{MissingChunks: &flarefsv1.MissingChunks{Hashes: hashes}}})
	if err != nil {
		return nil, refused("asking which chunks are missing", err)
	}
	var lacks []lack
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

// upload uploads the chunks of lacks, which the file being restored has
// claimed, from the Backup. For a dry run, it checks that the Backup has them.
func (r *volumeRestore) upload(ctx context.Context, lacks []lack) error {
	if r.cfg.DryRun {
		for _, x := range lacks {
			if err := r.s.hasChunk(ctx, x.Extent); err != nil {
				return r.unread(ctx, err)
			}
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, x := range lacks {
			if !r.counted[x.SHA256] {
				r.counted[x.SHA256] = true
				r.countUpload(x.Extent)
			}
		}
		return nil
	}
	upCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var wg sync.WaitGroup
	var readErr error
	for _, x := range lacks {
		// Its turn first, so that nothing waits for a turn with a slot.
		c := r.claimed(x.Extent)
		if !c.turn.take(upCtx) {
			break
		}
		if r.sent(x) {
			c.turn.free()
			continue
		}
		if !r.uploads.take(upCtx) {
			c.turn.free()
			break
		}
		b, err := r.s.Chunk(ctx, x.Extent)
		if err != nil {
			readErr = r.unread(ctx, err)
			r.uploads.free()
			c.turn.free()
			break
		}
		wg.Go(func() {
			defer c.turn.free()
			defer r.uploads.free()
			if err := r.cfg.Uploads.Upload(upCtx, x.SHA256, b); err != nil {
				cancel(err)
				return
			}
			r.mu.Lock()
			defer r.mu.Unlock()
			c.uploads++
			r.countUpload(x.Extent)
		})
	}
	wg.Wait()
	if err := context.Cause(upCtx); err != nil {
		return fmt.Errorf("uploading a file's chunks: %w", err)
	}
	return readErr
}

// countUpload counts x as uploaded. The caller holds mu.
func (r *volumeRestore) countUpload(x Extent) {
	r.uploaded++
	r.uploadedBytes += uint64(x.Length)
}

// writing is a file that's open to be given its content.
type writing struct {
	target []string
	handle uint64
	// based is the Generation the content goes on top of.
	based *flarefsv1.Entry
	// made is whether the restore made the file, which is then empty until
	// its Commit.
	made bool
	// committed is whether the Commit landed, or may have.
	committed bool
}

// openToWrite opens the file at target to write to it: as a new file, as one
// the restore made, or as one that was there. Only a new one gets the
// attributes.
func (r *volumeRestore) openToWrite(ctx context.Context, target []string, create, made bool, attributes uint32) (*flarefsv1.OpenResult, error) {
	open := &flarefsv1.Open{
		Path:        target,
		Disposition: flarefsv1.Disposition_DISPOSITION_OPEN,
		Want:        flarefsv1.Want_WANT_FILE,
		Access:      &flarefsv1.Access{Write: true},
		Share:       &flarefsv1.Access{Read: true, Write: true, Delete: true},
	}
	if create {
		open.Disposition = flarefsv1.Disposition_DISPOSITION_CREATE
		open.Attributes = attributes
	}
	if create || made {
		// Deleting it is for a Commit that's refused. Nobody else can write
		// to it or take it meanwhile.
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

// open opens the file at target, which was the Generation was when it was
// looked up, or makes it with these attributes if that's nil.
func (r *volumeRestore) open(ctx context.Context, target []string, was *flarefsv1.Entry, attributes uint32) (*writing, error) {
	for try := 1; ; try++ {
		w, again, err := r.tryOpen(ctx, target, was, attributes)
		if err == nil || !again || try == publishTries {
			return w, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err //nolint:wrapcheck // the caller says what was interrupted.
		}
	}
}

// tryOpen opens the file once. again is whether the connection dropped, and
// left no file it may have made, so it can be opened again.
func (r *volumeRestore) tryOpen(ctx context.Context, target []string, was *flarefsv1.Entry, attributes uint32) (w *writing, again bool, err error) {
	ctx, cancel := settling(ctx)
	defer cancel()
	create := was == nil
	opened, err := r.openToWrite(ctx, target, create, false, attributes)
	if create && codeOf(err) == flarefsv1.Code_CODE_PATH_NOT_FOUND && len(target) > 1 {
		if _, err := r.makeFolder(ctx, folderOf(target), 0); err != nil {
			if errors.Is(err, errFileNow) {
				return nil, false, skipError{errFileAbove}
			}
			return nil, false, err
		}
		opened, err = r.openToWrite(ctx, target, create, false, attributes)
	}
	if err == nil {
		w := &writing{target: target, handle: opened.GetHandle(), based: opened.GetEntry(), made: create}
		if !create && !sameGeneration(w.based, was) {
			r.release(ctx, w.handle)
			return nil, false, skipError{errChanged}
		}
		return w, false, nil
	}
	if !unsure(err) {
		return nil, false, err
	}
	// Resuming the Session released the Handle, if there was one. But a file
	// that's there now may be this restore's, or someone else's.
	if create {
		now, lookErr := r.lookup(ctx, target)
		if lookErr != nil {
			return nil, false, fmt.Errorf("it isn't known whether an empty file was made: %w, and then %w", err, lookErr)
		}
		if now != nil {
			return nil, false, skipError{errMaybeMade}
		}
	}
	return nil, true, err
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
	opened, err := r.openToWrite(ctx, target, false, false, 0)
	if err != nil {
		return err
	}
	ctx, cancel := settling(ctx)
	defer cancel()
	r.release(ctx, opened.GetHandle())
	return nil
}

// publish makes e's content the next Generation of the file was, at target,
// or of a new one if it's nil.
func (r *volumeRestore) publish(ctx context.Context, target []string, was *flarefsv1.Entry, e Entry, extents []Extent) error {
	if err := ctx.Err(); err != nil {
		return err //nolint:wrapcheck // the caller says what was interrupted.
	}
	// A read-only file can't be opened again to write to, nor deleted, so it's
	// made read-only only once it has its content.
	first := e.Attributes &^ vfs.AttributeReadOnly
	w, err := r.open(ctx, target, was, first)
	if err != nil {
		return err
	}
	defer func() {
		calls, cancel := settling(ctx)
		defer cancel()
		r.release(calls, w.handle)
	}()
	err = r.settle(ctx, w, e, extents)
	// The server marks a file it makes or commits to with archive.
	if has := first | attributeArchive; err == nil && w.made && has != e.Attributes {
		return r.setAttributes(ctx, w, has, e.Attributes)
	}
	if err != nil && w.made && !w.committed {
		calls, cancel := settling(ctx)
		defer cancel()
		if _, delErr := r.cfg.Calls.Call(calls, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_SetDelete{SetDelete: &flarefsv1.SetDelete{
			Id: w.based.GetId(), Handle: w.handle, DeletePending: true,
		}}}); delErr != nil {
			return errors.Join(err, fmt.Errorf("removing the empty file it made: %w", delErr))
		}
	}
	return err
}

// setAttributes changes the attributes of the file w, which has its content,
// from has to want. If the connection drops, it tries again only if the file
// still has the old ones, so it doesn't undo a change made since. It does so
// even after ctx ends, as a rerun leaves a file that has its content alone.
func (r *volumeRestore) setAttributes(ctx context.Context, w *writing, has, want uint32) error {
	for try := 1; ; try++ {
		calls, cancel := settling(ctx)
		_, err := r.cfg.Calls.Call(calls, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_SetInfo{SetInfo: &flarefsv1.SetInfo{
			Id: w.based.GetId(), Attributes: &want,
		}}})
		var now *flarefsv1.Entry
		var lookErr error
		if unsure(err) {
			now, lookErr = r.lookup(calls, w.target)
		}
		cancel()
		switch {
		case err == nil:
			return nil
		case !unsure(err) || lookErr != nil:
			return refused("setting a file's attributes, after restoring its content", err)
		case now.GetId() != w.based.GetId() || now.GetAttributes() != has:
			return nil
		case try == publishTries:
			return refused("setting a file's attributes, after restoring its content", err)
		}
	}
}

// settling returns the context for calls that would leave an empty file, or
// its Handle, if they stopped in the middle. They go on after ctx ends, for up
// to settleTimeout.
func settling(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
}

// settle commits e's content to the file w. If the connection drops, it finds
// out whether the Commit landed, and makes it again if it didn't.
func (r *volumeRestore) settle(ctx context.Context, w *writing, e Entry, extents []Extent) error {
	repaired := false
	for try := 1; ; {
		again, err := r.tryCommit(ctx, w, e, extents, try > 1)
		switch code := codeOf(err); {
		case err == nil:
			return nil
		case code == flarefsv1.Code_CODE_MISSING_CHUNK && repaired:
			return skipError{errLost}
		case code == flarefsv1.Code_CODE_MISSING_CHUNK:
			// One has gone since, such as by garbage collection.
			repaired = true
			lacks, err := r.missing(ctx, extents)
			if err != nil {
				return err
			}
			if err := r.upload(ctx, lacks); err != nil {
				return err
			}
			continue
		case !again:
			return err
		}
		if try++; try > publishTries {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err //nolint:wrapcheck // the caller says what was interrupted.
		}
	}
}

// tryCommit makes the Commit once, and returns nil if it landed. again is
// whether the connection dropped and the Commit didn't land, so it can be made
// again. retry is whether that has happened already, so that a Commit made
// before can have landed since.
func (r *volumeRestore) tryCommit(ctx context.Context, w *writing, e Entry, extents []Extent, retry bool) (again bool, err error) {
	ctx, cancel := settling(ctx)
	defer cancel()
	err = r.commit(ctx, w, e, extents)
	if err == nil {
		w.committed = true
		return false, nil
	}
	if !unsure(err) && (!retry || codeOf(err) != flarefsv1.Code_CODE_STALE_GENERATION) {
		return false, err
	}
	// It may have landed, until the file says it hasn't.
	w.committed = true
	now, lookErr := r.lookup(ctx, w.target)
	if lookErr != nil {
		return false, unknown(err, lookErr)
	}
	if now.GetId() != w.based.GetId() {
		return false, skipError{errMaybeOver}
	}
	if !sameGeneration(now, w.based) {
		switch landed, holdsErr := r.holds(ctx, now, e, extents); {
		case errors.Is(holdsErr, errChanged) || holdsErr == nil && !landed:
			return false, skipError{errMaybeOver}
		case holdsErr != nil:
			return false, unknown(err, holdsErr)
		}
		return false, nil
	}
	w.committed = false
	if codeOf(err) == flarefsv1.Code_CODE_NO_HANDLE {
		// The Session couldn't be resumed.
		opened, openErr := r.openToWrite(ctx, w.target, false, w.made, 0)
		if openErr != nil {
			return false, openErr
		}
		w.handle = opened.GetHandle()
		if !sameGeneration(opened.GetEntry(), w.based) {
			w.committed = true
			return false, skipError{errChanged}
		}
	}
	return true, err
}

// unknown is the error for a Commit that failed with err, where looking for
// whether it landed failed with lookErr.
func unknown(err, lookErr error) error {
	return fmt.Errorf("it isn't known whether the file was restored: %w, and then %w", err, lookErr)
}

func (r *volumeRestore) commit(ctx context.Context, w *writing, e Entry, extents []Extent) error {
	list := make([]*flarefsv1.Extent, len(extents))
	for i, x := range extents {
		list[i] = &flarefsv1.Extent{Sha256: x.SHA256[:], Length: x.Length}
	}
	_, err := r.cfg.Calls.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Commit{Commit: &flarefsv1.Commit{
		Id: w.based.GetId(), Handle: w.handle, BaseGeneration: w.based.GetGeneration(),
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
		why = errBadPath
	case flarefsv1.Code_CODE_NO_SPACE:
		return fmt.Errorf("%w: %w", errVolumeFull, err)
	default:
		return err
	}
	return skipError{fmt.Errorf("%w (%w)", why, err)}
}
