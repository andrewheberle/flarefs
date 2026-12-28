package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/filelock"
	"github.com/andrewheberle/flarefs/client/internal/printable"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
)

// format is the version of the folder's layout that this client reads and
// writes.
const format = 1

// What a Backup's folder holds. Nothing in it is changed once it's
// written, except the keys. A file of checksums is replaced by a new one
// when one of its chunks is copied again. So a store that has no rename or
// append can hold the same (#224).
const (
	// identityFile says which Volume the folder is for.
	identityFile = "backup.json"
	// newIdentityFile is identityFile while it's being written.
	newIdentityFile = "backup.json.new"
	// lockFile is locked by a run. It stays, as removing it would let two
	// runs lock different files.
	lockFile = "lock"
	// keysDir holds the Volume's key as each master key has wrapped it,
	// each named by the master key's ID. In a bucket that refused to replace
	// one, there can be more by the same master key, named by its ID, a dash
	// and the SHA-256 of the wrapping. No ID is long enough to look like that.
	keysDir = "keys"
	// snapshotsDir holds each snapshot's records and manifest.
	snapshotsDir = "snapshots"
	// chunksDir holds the chunks as R2 stores them, each in a folder named
	// by the first two digits of its name.
	chunksDir = "chunks"
	// checksumsDir holds the SHA-256s of the chunks, in files that
	// sha256sum can check from the Backup's folder.
	checksumsDir = "checksums"
	// tmpDir holds files being written.
	tmpDir = "tmp"

	keySuffix = ".json"

	manifestSuffix = ".json"
	// partialSuffix ends the manifest of a snapshot whose chunks are still
	// being copied.
	partialSuffix  = ".partial.json"
	recordsSuffix  = ".records"
	checksumSuffix = ".sha256"
)

// idLayout is a snapshot's ID: when its export started, in UTC. IDs sort by
// age.
const idLayout = "20060102T150405Z"

// plainID is what the server's key IDs look like, and is safe as a file name.
var plainID = regexp.MustCompile(`^[0-9A-Za-z_-]{1,64}$`)

// errInUse is another run holding the folder's lock.
var errInUse = errors.New("another flarefs backup is using the folder")

// folder is a store in a folder on this machine. What a bucket has no use for,
// such as its lock and its syncs, is in its own methods.
type folder struct {
	dir  string
	lock *os.File
}

// writer is a Backup being written, locked.
type writer struct {
	store store
	// folder is the store, if it's a folder on this machine, or nil if it's
	// a bucket.
	folder *folder
	// where names the folder or bucket in messages.
	where string
	log   *slog.Logger
	// id is nil until the Backup is first written to.
	id *identity

	// The rest is only for a bucket.

	lock *bucketLock
	// temp is the folder for temporary files, or empty for the system's.
	temp string
	// atOnce is how many requests to make at once.
	atOnce int
	// run names the checksums of chunks that an earlier run left without.
	run string
	// sumsMu guards finding a name for a file of checksums, and sumFiles,
	// the last number used in one, by run.
	sumsMu   sync.Mutex
	sumFiles map[string]int
	// stale are chunks that have gone but whose checksums the bucket keeps.
	stale map[chunkName]bool
}

// identity is the content of identityFile.
type identity struct {
	Format int    `json:"format"`
	Server string `json:"server"`
	Volume string `json:"volume"`
	// KeyID is the Volume's key's, which no other Volume has.
	KeyID string `json:"key_id"`
}

// wrappedKey is the Volume's key as one master key wraps it.
type wrappedKey struct {
	KeyID       string `json:"key_id"`
	MasterKeyID string `json:"master_key_id"`
	Wrapped     []byte `json:"wrapped"`
}

// manifest describes a snapshot. It can be read without the master key, so
// it holds no names.
type manifest struct {
	Format int    `json:"format"`
	Server string `json:"server"`
	Volume string `json:"volume"`
	ID     string `json:"id"`
	// Started is when the export started. The server keeps each chunk the
	// snapshot needs for 30 days from then.
	Started time.Time `json:"started"`
	// Exported is when the records were all there, and Finished when the
	// chunks were.
	Exported time.Time  `json:"exported"`
	Finished *time.Time `json:"finished,omitempty"`
	// Full is whether the records come from a full export.
	Full        bool        `json:"full"`
	KeyID       string      `json:"key_id"`
	MasterKeyID string      `json:"master_key_id"`
	Records     recordsInfo `json:"records"`
	Chunks      chunksInfo  `json:"chunks"`
	// Complete is whether the folder has every chunk the snapshot needs.
	Complete bool `json:"complete"`
	// Missing names the chunks that couldn't be had.
	Missing []string `json:"missing"`
	// Next is where the next export goes on from, sealed by the server.
	Next string `json:"next"`
}

// chunksInfo counts a snapshot's chunks, in its manifest.
type chunksInfo struct {
	// Count is how many the snapshot needs.
	Count int `json:"count"`
	// Added is how many the run that finished it downloaded.
	Added      int   `json:"added"`
	AddedBytes int64 `json:"added_bytes"`
}

// openFolder locks the folder at dir for the Volume. The folder has to
// exist: making it would quietly put a whole Backup on the system disk when
// the one meant for it isn't mounted.
func openFolder(ctx context.Context, dir, volume string, log *slog.Logger) (_ *writer, err error) {
	f := &folder{dir: dir}
	w := &writer{store: f, folder: f, where: "the folder " + dir, log: log}
	// Once before the lock, so it puts nothing in a folder that isn't a
	// Backup's, and again under it, as another run may have made it one.
	if err := w.identify(ctx, volume); err != nil {
		return nil, err
	}
	if f.lock, err = os.OpenFile(f.path(lockFile), os.O_RDWR|os.O_CREATE, 0o600); err != nil {
		return nil, fmt.Errorf("opening the folder's lock: %w", err)
	}
	defer func() {
		if err != nil {
			w.close(ctx)
		}
	}()
	if err := filelock.TryLock(f.lock); errors.Is(err, filelock.ErrLocked) {
		return nil, errInUse
	} else if err != nil {
		return nil, fmt.Errorf("locking the folder: %w", err)
	}
	if err := w.identify(ctx, volume); err != nil {
		return nil, err
	}
	if w.id == nil {
		return w, nil // bind lays it out, once the server has answered.
	}
	// What a run that was stopped was writing is of no use.
	if err := os.RemoveAll(f.path(tmpDir)); err != nil {
		return nil, fmt.Errorf("clearing unfinished files: %w", err)
	}
	return w, f.layOut()
}

// openInBucket locks the Backup of the Volume in s, a bucket. The context it
// returns ends if the lock is lost.
func openInBucket(ctx context.Context, s store, b Bucket, volume string, times lockTimes, atOnce int, log *slog.Logger) (*writer, context.Context, error) {
	w := &writer{store: s, where: b.String(), log: log, temp: b.TempDir, atOnce: atOnce, sumFiles: map[string]int{}, stale: map[chunkName]bool{}}
	// Before the lock and under it, as in a folder.
	if err := w.identify(ctx, volume); err != nil {
		return nil, nil, err
	}
	lock, held, err := takeLock(ctx, s, times, log)
	if err != nil {
		return nil, nil, err
	}
	w.lock, w.store = lock, lockedStore{store: s, lock: lock}
	if err := w.identify(held, volume); err != nil {
		w.close(ctx)
		return nil, nil, err
	}
	return w, held, nil
}

// identify reads which Volume the folder is for, and checks that it's this
// one, or that the folder is new.
func (w *writer) identify(ctx context.Context, volume string) error {
	b, err := readAll(ctx, w.store, identityFile, maxSmallFile)
	if errors.Is(err, fs.ErrNotExist) {
		files, err := w.store.list(ctx, ".")
		if err != nil {
			return fmt.Errorf("opening the folder: %w", err)
		}
		if w.folder != nil && files == nil {
			if _, err := os.Stat(w.folder.dir); errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("%s doesn't exist: make it first, or mount the disk it's on", w.where)
			}
		}
		// A first run that was stopped leaves these before there's an identity.
		ours := []string{lockFile, newIdentityFile, locksDir}
		if slices.ContainsFunc(files, func(f stored) bool { return !slices.Contains(ours, f.name) }) {
			return fmt.Errorf("%s isn't empty, and isn't a Backup: use a new one", w.where)
		}
		w.id = nil
		return nil
	}
	if err != nil {
		return fmt.Errorf("opening the folder: %w", err)
	}
	id, err := parseIdentity(b, w.where)
	if err != nil {
		return err
	}
	if id.Volume != volume {
		return fmt.Errorf("%s is a Backup of the Volume %q: use a folder for each Volume", w.where, id.Volume)
	}
	w.id = id
	return nil
}

// parseIdentity reads the identity of the Backup at where.
func parseIdentity(b []byte, where string) (*identity, error) {
	id := &identity{}
	if err := json.Unmarshal(b, id); err != nil {
		return nil, fmt.Errorf("reading %s in %s: %w", identityFile, where, err)
	}
	if id.Format != format {
		return nil, fmt.Errorf("%s has format %d, and this client knows only format %d: use a newer client", where, id.Format, format)
	}
	return id, nil
}

// layOut makes the folders that aren't there.
func (f *folder) layOut() error {
	for _, d := range []string{tmpDir, keysDir, snapshotsDir, chunksDir, checksumsDir} {
		if err := f.mkdir(d); err != nil {
			return err
		}
	}
	return nil
}

// close releases the lock. ctx may have ended.
func (w *writer) close(ctx context.Context) {
	if w.folder != nil {
		_ = w.folder.lock.Close()
		return
	}
	w.lock.release(ctx)
}

func (f *folder) path(elem ...string) string {
	return filepath.Join(append([]string{f.dir}, elem...)...)
}

func (f *folder) mkdir(elem ...string) error {
	if err := os.MkdirAll(f.path(elem...), 0o700); err != nil {
		return fmt.Errorf("making a folder: %w", err)
	}
	return nil
}

func (f *folder) put(_ context.Context, name string, body io.ReadSeeker, _ int64) error {
	if _, err := body.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("reading what to write: %w", err)
	}
	return f.write(func(w io.Writer) error {
		_, err := io.Copy(w, body)
		return err //nolint:wrapcheck // write says what failed.
	}, name)
}

func (f *folder) get(_ context.Context, name string, at, n int64) (io.ReadCloser, error) {
	file, err := os.Open(f.path(name))
	if err != nil {
		return nil, err //nolint:wrapcheck // the caller says what it's of.
	}
	if n < 0 {
		n = math.MaxInt64 - at
	}
	return struct {
		io.Reader
		io.Closer
	}{io.NewSectionReader(file, at, n), file}, nil
}

func (f *folder) size(_ context.Context, name string) (int64, error) {
	info, err := os.Lstat(f.path(name))
	if err != nil {
		return 0, err //nolint:wrapcheck // the caller says what it's of.
	}
	return info.Size(), nil
}

// delete removes a file, if it's there. Where a folder can't be synced, as on
// Windows, a power cut may bring it back.
func (f *folder) delete(_ context.Context, name string) error {
	path := f.path(name)
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing a file: %w", err)
	}
	return syncDir(filepath.Dir(path))
}

func (f *folder) list(_ context.Context, dir string) ([]stored, error) {
	d, err := os.Open(f.path(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("listing a folder: %w", err)
	}
	defer func() { _ = d.Close() }()
	// Names alone, as looking at each file takes far longer.
	names, err := d.Readdirnames(-1)
	if err != nil {
		return nil, fmt.Errorf("listing a folder: %w", err)
	}
	files := make([]stored, len(names))
	for i, name := range names {
		files[i].name = name
	}
	return files, nil
}

// bind checks that the folder is for the Volume whose key this is, or makes
// it so if it's new.
func (w *writer) bind(ctx context.Context, server, volume, keyID string) error {
	if w.id != nil {
		if w.id.KeyID != keyID {
			return fmt.Errorf("%s is a Backup of another Volume that had the ID %q, as its key was a different one: use a new folder", w.where, volume)
		}
		return nil
	}
	// The identity comes first, so that whatever else is in the folder is
	// known to be a Backup's.
	id := &identity{Format: format, Server: server, Volume: volume, KeyID: keyID}
	b, err := encode(id)
	if err != nil {
		return err
	}
	if w.folder == nil {
		if err := w.writeBytes(ctx, b, identityFile); err != nil {
			return err
		}
		w.id = id
		return nil
	}
	f := w.folder
	file, err := os.OpenFile(f.path(newIdentityFile), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("writing a file: %w", err)
	}
	if err := putInPlace(file, b, f.path(identityFile)); err != nil {
		return err
	}
	w.id = id
	return f.layOut()
}

// encode encodes v as an indented JSON file.
func encode(v any) ([]byte, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encoding %T: %w", v, err)
	}
	return append(b, '\n'), nil
}

// putInPlace writes b to the file, and renames it to the path to once it's
// durable. It closes the file, and removes it if it fails.
func putInPlace(file *os.File, b []byte, to string) error {
	_, err := file.Write(b)
	return errors.Join(err, finishFile(file, to, err == nil))
}

// finishFile makes what was written to the file durable, and renames it to
// the path to, or removes it if it isn't ok.
func finishFile(file *os.File, to string, ok bool) (err error) {
	defer func() {
		if !ok || err != nil {
			_ = file.Close()
			_ = os.Remove(file.Name())
		}
	}()
	if !ok {
		return nil
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("writing a file: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("writing a file: %w", err)
	}
	if err := rename(file.Name(), to); err != nil {
		return fmt.Errorf("writing a file: %w", err)
	}
	return syncDir(filepath.Dir(to))
}

// keepKey keeps the wrapped key, unless the Backup has it. A bucket that won't
// replace what's there, whether that's damaged or the same key wrapped another
// time, gets it beside that, under a name that's the same each time.
func (w *writer) keepKey(ctx context.Context, k wrappedKey) error {
	name := path.Join(keysDir, k.MasterKeyID+keySuffix)
	if has, err := w.hasKey(ctx, name, k); has || err != nil {
		return err
	}
	err := w.writeJSON(ctx, k, name)
	if !errors.Is(err, errLocked) {
		return err
	}
	sum := sha256.Sum256(k.Wrapped)
	beside := path.Join(keysDir, k.MasterKeyID+"-"+hex.EncodeToString(sum[:])+keySuffix)
	if has, err := w.hasKey(ctx, beside, k); has || err != nil {
		return err
	}
	w.log.Warn("the bucket won't replace the Volume's wrapped key: keeping the server's beside it", slog.String("backup_file", name), slog.String("beside", beside))
	return w.writeJSON(ctx, k, beside)
}

// hasKey reports whether the file name holds just the wrapped key k.
func (w *writer) hasKey(ctx context.Context, name string, k wrappedKey) (bool, error) {
	b, err := readAll(ctx, w.store, name, maxSmallFile)
	if errors.Is(err, errStore) {
		return false, fmt.Errorf("reading the Volume's wrapped key: %w", err)
	}
	var have wrappedKey
	return err == nil && json.Unmarshal(b, &have) == nil &&
		have.KeyID == k.KeyID && have.MasterKeyID == k.MasterKeyID && bytes.Equal(have.Wrapped, k.Wrapped), nil
}

// write writes a file through fill, and puts it at elem once it's durable.
func (f *folder) write(fill func(io.Writer) error, elem ...string) error {
	tmp, err := os.CreateTemp(f.path(tmpDir), "")
	if err != nil {
		return fmt.Errorf("writing a file: %w", err)
	}
	err = fill(tmp)
	return errors.Join(err, finishFile(tmp, f.path(elem...), err == nil))
}

func (w *writer) writeJSON(ctx context.Context, v any, name string) error {
	b, err := encode(v)
	if err != nil {
		return err
	}
	return w.writeBytes(ctx, b, name)
}

func (w *writer) writeBytes(ctx context.Context, b []byte, name string) error {
	return w.store.put(ctx, name, bytes.NewReader(b), int64(len(b))) //nolint:wrapcheck // the store says what failed.
}

// tempFile returns a file for what a run keeps only while it lasts.
func (w *writer) tempFile() (tempFile, error) {
	if w.folder == nil {
		return newTempFile(w.temp)
	}
	return newTempFile(w.folder.path(tmpDir))
}

// addRecords writes the records of the snapshot m, and notes them in it. It
// reads back what it wrote, and returns the chunks they need.
func (w *writer) addRecords(ctx context.Context, m *manifest, records []recordRef) ([]chunkName, error) {
	name := path.Join(snapshotsDir, m.ID+recordsSuffix)
	if w.folder != nil {
		if err := w.folder.write(func(out io.Writer) (err error) {
			m.Records, err = writeRecords(ctx, out, records)
			return err
		}, name); err != nil {
			return nil, err
		}
		file, _, chunks, err := w.records(ctx, *m)
		if err != nil {
			return nil, err
		}
		_ = file.Close()
		return chunks, nil
	}
	file, err := w.tempFile()
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	if m.Records, err = writeRecords(ctx, file, records); err != nil {
		return nil, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("reading the records back: %w", err)
	}
	_, chunks, err := readRecords(ctx, file, m.Records)
	if err != nil {
		return nil, fmt.Errorf("reading the records back: %w", err)
	}
	return chunks, w.store.put(ctx, name, file, m.Records.Bytes) //nolint:wrapcheck // the store says what failed.
}

// snapshots returns the manifests of the finished snapshots, oldest first,
// and that of one whose chunks are still being copied, if there's one. A
// manifest that can't be read is logged and left out.
func (w *writer) snapshots(ctx context.Context) (finished []manifest, partial *manifest, err error) {
	var files fs.FS = storeFS{ctx: ctx, store: w.store}
	if w.folder != nil {
		files = os.DirFS(w.folder.dir)
	}
	found, err := readSnapshots(files)
	if err != nil {
		return nil, nil, err
	}
	found.logUnreadable(w.log)
	finished, partial = found.finished, found.partial
	if partial != nil && isFinished(finished, *partial) {
		// The run stopped just before it removed it.
		if err := w.remove(ctx, path.Join(snapshotsDir, partial.ID+partialSuffix)); err != nil {
			return nil, nil, err
		}
		partial = nil
	}
	return finished, partial, nil
}

// remove removes a file that's no longer needed. One that a bucket keeps does
// no harm.
func (w *writer) remove(ctx context.Context, name string) error {
	if err := w.store.delete(ctx, name); err != nil && !errors.Is(err, errLocked) {
		return err //nolint:wrapcheck // the store says what failed.
	}
	return nil
}

// isFinished reports whether finished has the snapshot m: a run writes the
// manifest of a finished snapshot before it removes the partial one.
func isFinished(finished []manifest, m manifest) bool {
	return slices.ContainsFunc(finished, func(f manifest) bool { return f.ID == m.ID })
}

// foundSnapshots is what a Backup's files have for snapshots.
type foundSnapshots struct {
	// finished is oldest first, and partial's snapshot may be among them.
	finished   []manifest
	partial    *manifest
	unreadable []unreadableManifest
}

// unreadableManifest is a manifest that can't be read, and why.
type unreadableManifest struct {
	name string
	err  error
}

func (s foundSnapshots) logUnreadable(log *slog.Logger) {
	for _, u := range s.unreadable {
		log.Error("a snapshot's manifest can't be read: leaving it out", slog.String("manifest", u.name), slog.Any("err", u.err))
	}
}

// readSnapshots reads the manifests in a Backup's files. It leaves out an
// unfinished snapshot older than one that's finished: a run that gave it up
// started that one, but a bucket may have kept its manifest.
func readSnapshots(files fs.FS) (found foundSnapshots, err error) {
	entries, err := fs.ReadDir(files, snapshotsDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return found, fmt.Errorf("listing the snapshots: %w", err)
	}
	newest := ""
	for _, e := range append(slices.DeleteFunc(slices.Clone(entries), isPartial), slices.DeleteFunc(entries, isNotPartial)...) {
		name, isPartial := strings.CutSuffix(e.Name(), partialSuffix)
		if !isPartial {
			var isManifest bool
			if name, isManifest = strings.CutSuffix(e.Name(), manifestSuffix); !isManifest {
				continue
			}
		} else if name < newest {
			continue
		}
		m, err := readManifest(files, e.Name())
		if errors.Is(err, errStore) {
			return found, err
		}
		if err == nil && m.ID != name {
			err = fmt.Errorf("it says it's the snapshot %q", m.ID)
		}
		if err == nil && m.ID != printable.Line(m.ID) {
			// IDs are times, and errors quote them as they are.
			err = fmt.Errorf("%q isn't a snapshot's ID", m.ID)
		}
		if err != nil {
			found.unreadable = append(found.unreadable, unreadableManifest{name: e.Name(), err: err})
			continue
		}
		if isPartial {
			if found.partial == nil || m.ID > found.partial.ID {
				found.partial = &m
			}
		} else {
			found.finished = append(found.finished, m)
			newest = max(newest, m.ID)
		}
	}
	slices.SortFunc(found.finished, func(a, b manifest) int { return strings.Compare(a.ID, b.ID) })
	return found, nil
}

func isPartial(e fs.DirEntry) bool    { return strings.HasSuffix(e.Name(), partialSuffix) }
func isNotPartial(e fs.DirEntry) bool { return !isPartial(e) }

func readManifest(files fs.FS, name string) (manifest, error) {
	b, err := fs.ReadFile(files, path.Join(snapshotsDir, name))
	if err != nil {
		return manifest{}, fmt.Errorf("reading it: %w", err)
	}
	var m manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return manifest{}, fmt.Errorf("decoding it: %w", err)
	}
	if m.Format != format {
		return manifest{}, fmt.Errorf("it has format %d", m.Format)
	}
	return m, nil
}

// records opens the records file of the snapshot m, and reads it. The
// caller closes the file. For a bucket, it's a temporary copy.
func (w *writer) records(ctx context.Context, m manifest) (io.Closer, []recordRef, []chunkName, error) {
	name := path.Join(snapshotsDir, m.ID+recordsSuffix)
	var file interface {
		recordsFile
		io.Closer
	}
	var err error
	if w.folder != nil {
		file, err = os.Open(w.folder.path(name))
	} else {
		file, err = copyToTemp(ctx, w.store, name, w.temp)
	}
	if err != nil {
		return nil, nil, nil, fmt.Errorf("opening the records of the snapshot %s: %w", m.ID, err)
	}
	refs, chunks, err := readRecords(ctx, file, m.Records)
	if err != nil {
		_ = file.Close()
		return nil, nil, nil, fmt.Errorf("reading the records of the snapshot %s: %w", m.ID, err)
	}
	return file, refs, chunks, nil
}

func chunkPath(name chunkName) (dir, file string) {
	s := name.String()
	return s[:2], s
}

// writeChunk writes a chunk with its checksum's sum. In a folder, it's durable
// only after writeSums.
func (w *writer) writeChunk(ctx context.Context, sum checksum, b []byte) error {
	if w.folder != nil {
		return w.folder.writeChunk(sum.name, b)
	}
	if w.stale[sum.name] {
		// The bucket keeps an old checksum of it, so if this run is killed
		// after it writes the chunk, the next wouldn't find that the new one
		// is missing.
		if err := w.addSums(ctx, w.run, []checksum{sum}); err != nil {
			return err
		}
	}
	dir, file := chunkPath(sum.name)
	if err := w.writeBytes(ctx, b, path.Join(chunksDir, dir, file)); err != nil {
		return fmt.Errorf("writing a chunk: %w", err)
	}
	return nil
}

// writeChunk writes a chunk. Other than where syncEach is set, it's durable
// only after syncAll.
func (f *folder) writeChunk(name chunkName, b []byte) (err error) {
	tmp, err := os.CreateTemp(f.path(tmpDir), "")
	if err != nil {
		return fmt.Errorf("writing a chunk: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
			err = fmt.Errorf("writing a chunk: %w", err)
		}
	}()
	if _, err := tmp.Write(b); err != nil {
		return err
	}
	if syncEach {
		if err := tmp.Sync(); err != nil {
			return err
		}
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	dir, file := chunkPath(name)
	to := f.path(chunksDir, dir, file)
	err = os.Rename(tmp.Name(), to)
	if errors.Is(err, fs.ErrNotExist) {
		if err := f.mkdir(chunksDir, dir); err != nil {
			return err
		}
		err = os.Rename(tmp.Name(), to)
	}
	return err
}

// lacking returns which of the chunks in names, which are in order, the
// Backup doesn't have. It lists the chunks rather than trust an earlier
// snapshot, so one removed by mistake is fetched again. It doesn't read them,
// so it doesn't notice one that was damaged since: flarefs backup verify does.
//
// A run that was killed may leave chunks without a checksum. In a folder, one
// may not all have reached the disk, so it's fetched again. A bucket has only
// whole objects, and may refuse to replace one, so there it's read, and its
// checksum recorded.
//
// It drops the checksum of a chunk that's gone. The server may have sealed
// it again since, as other bytes, which the old checksum would call
// damaged, or vouch for before they were all on the disk.
func (w *writer) lacking(ctx context.Context, names []chunkName) (_ []chunkName, err error) {
	ctx, span := tracing.Start(ctx, "backup find lacking chunks")
	defer tracing.End(span, &err)
	summed, err := w.summed(ctx)
	if err != nil {
		return nil, err
	}
	var groups [][]chunkName // By their folder.
	for len(names) > 0 {
		n, _ := slices.BinarySearchFunc(names, int(names[0][0])+1, func(name chunkName, b int) int { return int(name[0]) - b })
		groups, names = append(groups, names[:n]), names[n:]
	}
	found := make([]struct{ lacking, stale, unsummed []chunkName }, len(groups))
	if err := eachOf(ctx, len(groups), w.atOnce, func(ctx context.Context, i int) error {
		dir, _ := chunkPath(groups[i][0])
		files, err := w.store.list(ctx, path.Join(chunksDir, dir))
		if err != nil {
			return err //nolint:wrapcheck // the store says what failed.
		}
		have := make(map[string]struct{}, len(files))
		for _, f := range files {
			have[f.name] = struct{}{}
		}
		for _, name := range groups[i] {
			_, listed := have[name.String()]
			_, hasSum := slices.BinarySearchFunc(summed, name, compareNames)
			switch {
			case listed && !hasSum && w.folder == nil:
				found[i].unsummed = append(found[i].unsummed, name)
			case !listed || !hasSum:
				found[i].lacking = append(found[i].lacking, name)
			}
			if !listed && hasSum {
				found[i].stale = append(found[i].stale, name)
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	var lacking, stale, unsummed []chunkName
	for _, f := range found {
		lacking, stale, unsummed = append(lacking, f.lacking...), append(stale, f.stale...), append(unsummed, f.unsummed...)
	}
	if len(unsummed) > 0 {
		unusable, err := w.sumChunks(ctx, unsummed)
		if err != nil {
			return nil, err
		}
		lacking = append(lacking, unusable...)
		slices.SortFunc(lacking, compareNames)
	}
	if len(stale) == 0 {
		return lacking, nil
	}
	return lacking, w.dropSums(ctx, func(name chunkName) bool {
		_, drop := slices.BinarySearchFunc(stale, name, compareNames)
		return drop
	}, func(_ string, err error) error {
		if errors.Is(err, errEmptied) && !isDiskFault(err) {
			return nil
		}
		return err
	})
}

// sumChunks reads chunks that the bucket has, records their checksums, and
// returns those that can't be whole.
func (w *writer) sumChunks(ctx context.Context, names []chunkName) (unusable []chunkName, err error) {
	w.log.Info("reading back chunks that an interrupted run left without a checksum", slog.Int("chunks", len(names)))
	for some := range slices.Chunk(names, sumsEvery) {
		sums := make([]*checksum, len(some))
		if err := eachOf(ctx, len(some), w.atOnce, func(ctx context.Context, i int) error {
			dir, file := chunkPath(some[i])
			b, err := readAll(ctx, w.store, path.Join(chunksDir, dir, file), maxSealedChunk)
			if errors.Is(err, errStore) || (err != nil && ctx.Err() != nil) {
				return fmt.Errorf("reading a chunk back: %w", err)
			}
			if err == nil && len(b) > sealOverhead {
				sums[i] = &checksum{sum: sha256.Sum256(b), name: some[i]}
			}
			return nil
		}); err != nil {
			return nil, err
		}
		var good []checksum
		for i, sum := range sums {
			if sum == nil {
				unusable = append(unusable, some[i])
			} else {
				good = append(good, *sum)
			}
		}
		if len(good) > 0 {
			if err := w.writeSums(ctx, w.run, good); err != nil {
				return nil, err
			}
		}
	}
	return unusable, nil
}

// A checksum is a line as sha256sum writes it: the SHA-256, two spaces, and
// the chunk's path from the Backup's folder, with / between names.
type checksum struct {
	sum  [32]byte
	name chunkName
}

func (c checksum) line() string {
	dir, file := chunkPath(c.name)
	return hex.EncodeToString(c.sum[:]) + "  " + chunksDir + "/" + dir + "/" + file + "\n"
}

// parseChecksum reads a line that checksum.line wrote.
func parseChecksum(line string) (c checksum, ok bool) {
	sum, path, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "  ")
	name := path[strings.LastIndexByte(path, '/')+1:]
	if len(sum) != hex.EncodedLen(len(c.sum)) || len(name) != hex.EncodedLen(len(c.name)) {
		return c, false
	}
	_, sumErr := hex.Decode(c.sum[:], []byte(sum))
	_, nameErr := hex.Decode(c.name[:], []byte(name))
	return c, sumErr == nil && nameErr == nil && c.line() == line
}

// checksumFiles calls each with the checksums of each file of them. It
// leaves out damaged lines, whose chunks then count as having none.
func (w *writer) checksumFiles(ctx context.Context, each func(file string, sums []checksum) error) error {
	files, err := w.store.list(ctx, checksumsDir)
	if err != nil {
		return err //nolint:wrapcheck // the store says what failed.
	}
	for _, file := range files {
		if !strings.HasSuffix(file.name, checksumSuffix) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err //nolint:wrapcheck // the caller says what was interrupted.
		}
		b, err := readAll(ctx, w.store, path.Join(checksumsDir, file.name), maxSmallFile)
		if err != nil {
			return fmt.Errorf("reading the checksums: %w", err)
		}
		var sums []checksum
		for line := range strings.Lines(string(b)) {
			if c, ok := parseChecksum(line); ok {
				sums = append(sums, c)
			}
		}
		if err := each(file.name, sums); err != nil {
			return err
		}
	}
	return nil
}

// summed returns the names of the chunks the Backup has checksums for, in
// order.
func (w *writer) summed(ctx context.Context) ([]chunkName, error) {
	var names []chunkName
	err := w.checksumFiles(ctx, func(file string, sums []checksum) error {
		if len(sums) == 0 {
			// One that retire emptied, or that's all damage. It does no harm
			// if it stays.
			if err := w.remove(ctx, path.Join(checksumsDir, file)); err != nil && (w.folder == nil || isDiskFault(err)) {
				return err
			}
			return nil
		}
		for _, c := range sums {
			names = append(names, c.name)
		}
		return nil
	})
	slices.SortFunc(names, compareNames)
	return slices.Compact(names), err
}

// errEmptied is a file of checksums that was emptied, but can't be removed. It
// does no harm.
var errEmptied = errors.New("it's empty, but can't be removed")

// dropSums removes the checksums of the chunks that drop picks, and files
// that have none. refused is called with each file that can't be replaced or
// removed, which is left, and what it returns stops the rest unless it's nil.
// The error wraps errEmptied if what was to go from the file has gone. A
// bucket's refusal isn't passed to it, but noted in stale.
func (w *writer) dropSums(ctx context.Context, drop func(chunkName) bool, refused func(file string, err error) error) error {
	return w.checksumFiles(ctx, func(file string, sums []checksum) error {
		kept := slices.DeleteFunc(slices.Clone(sums), func(c checksum) bool { return drop(c.name) })
		if len(kept) == len(sums) && len(sums) > 0 {
			return nil
		}
		if w.folder == nil {
			return w.replaceSums(ctx, file, sums, kept)
		}
		// Opened first, so that one that can't be emptied isn't copied either.
		old, err := os.OpenFile(w.folder.path(checksumsDir, file), os.O_WRONLY, 0)
		if err != nil {
			return refused(file, fmt.Errorf("emptying a file: %w", err))
		}
		if len(kept) > 0 {
			if err := w.addSums(ctx, runOf(file), kept); err != nil {
				_ = old.Close()
				return refused(file, err)
			}
		}
		if err := w.folder.retire(ctx, old, path.Join(checksumsDir, file)); err != nil {
			return refused(file, err)
		}
		return nil
	})
}

// replaceSums replaces a file of checksums in a bucket with those kept.
func (w *writer) replaceSums(ctx context.Context, file string, sums, kept []checksum) error {
	if len(kept) > 0 {
		if err := w.addSums(ctx, runOf(file), kept); err != nil {
			return err
		}
	}
	err := w.store.delete(ctx, path.Join(checksumsDir, file))
	if !errors.Is(err, errLocked) {
		return err //nolint:wrapcheck // the store says what failed.
	}
	for _, c := range sums {
		if !slices.Contains(kept, c) {
			w.stale[c.name] = true
		}
	}
	return nil
}

// retire removes a file, which old has open, so that a power cut can't bring
// back what it held, even where a folder can't be synced: it empties the file
// first, and makes that durable. An old checksum that came back would call a chunk that was
// copied again since damaged.
func (f *folder) retire(ctx context.Context, old *os.File, name string) error {
	if err := errors.Join(old.Truncate(0), old.Sync(), old.Close()); err != nil {
		return fmt.Errorf("emptying a file: %w", err)
	}
	if err := f.delete(ctx, name); err != nil {
		return fmt.Errorf("%w: %w", errEmptied, err)
	}
	return nil
}

// runOf returns the run that a file of checksums is named by.
func runOf(file string) string {
	name := strings.TrimSuffix(file, checksumSuffix)
	if i := strings.LastIndexByte(name, '-'); i > 0 {
		return name[:i]
	}
	return name
}

func linesOf(sums []checksum) []byte {
	var b []byte
	for _, c := range sums {
		b = append(b, c.line()...)
	}
	return b
}

// writeSums makes the chunks durable, and then their checksums, in a new
// file named by the run.
func (w *writer) writeSums(ctx context.Context, run string, sums []checksum) error {
	if w.folder != nil {
		if err := syncAll(w.folder.dir); err != nil {
			return err
		}
	}
	return w.addSums(ctx, run, sums)
}

// addSums writes checksums to a new file named by the run.
func (w *writer) addSums(ctx context.Context, run string, sums []checksum) error {
	w.sumsMu.Lock()
	defer w.sumsMu.Unlock()
	// A run started in the same second as one that was stopped has its name.
	for n := w.sumFiles[run] + 1; ; n++ {
		name := path.Join(checksumsDir, fmt.Sprintf("%s-%06d%s", run, n, checksumSuffix))
		_, err := w.store.size(ctx, name)
		if errors.Is(err, fs.ErrNotExist) {
			if w.folder == nil {
				w.sumFiles[run] = n
			}
			return w.writeBytes(ctx, linesOf(sums), name)
		}
		if err != nil {
			return fmt.Errorf("writing the checksums: %w", err)
		}
	}
}
