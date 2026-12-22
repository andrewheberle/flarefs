package backup

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/filelock"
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
	// each named by the master key's ID.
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

// folder is a Backup's folder, locked.
type folder struct {
	dir  string
	lock *os.File
	log  *slog.Logger
	// id is nil until the folder is first written to.
	id *identity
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
func openFolder(dir, volume string, log *slog.Logger) (_ *folder, err error) {
	f := &folder{dir: dir, log: log}
	// Once before the lock, so it puts nothing in a folder that isn't a
	// Backup's, and again under it, as another run may have made it one.
	if err := f.identify(volume); err != nil {
		return nil, err
	}
	if f.lock, err = os.OpenFile(f.path(lockFile), os.O_RDWR|os.O_CREATE, 0o600); err != nil {
		return nil, fmt.Errorf("opening the folder's lock: %w", err)
	}
	defer func() {
		if err != nil {
			f.close()
		}
	}()
	if err := filelock.TryLock(f.lock); errors.Is(err, filelock.ErrLocked) {
		return nil, errInUse
	} else if err != nil {
		return nil, fmt.Errorf("locking the folder: %w", err)
	}
	if err := f.identify(volume); err != nil {
		return nil, err
	}
	if f.id == nil {
		return f, nil // bind lays it out, once the server has answered.
	}
	// What a run that was stopped was writing is of no use.
	if err := os.RemoveAll(f.path(tmpDir)); err != nil {
		return nil, fmt.Errorf("clearing unfinished files: %w", err)
	}
	return f, f.layOut()
}

// identify reads which Volume the folder is for, and checks that it's this
// one, or that the folder is new.
func (f *folder) identify(volume string) error {
	b, err := os.ReadFile(f.path(identityFile))
	if errors.Is(err, fs.ErrNotExist) {
		entries, err := os.ReadDir(f.dir)
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("the folder %s doesn't exist: make it first, or mount the disk it's on", f.dir)
		}
		if err != nil {
			return fmt.Errorf("opening the folder: %w", err)
		}
		// A first run that was stopped leaves these before there's an identity.
		ours := []string{lockFile, newIdentityFile}
		if slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return !slices.Contains(ours, e.Name()) }) {
			return fmt.Errorf("the folder %s isn't empty, and isn't a Backup: use a new one", f.dir)
		}
		f.id = nil
		return nil
	}
	if err != nil {
		return fmt.Errorf("opening the folder: %w", err)
	}
	id, err := parseIdentity(b, f.dir)
	if err != nil {
		return err
	}
	if id.Volume != volume {
		return fmt.Errorf("the folder %s is a Backup of the Volume %q: use a folder for each Volume", f.dir, id.Volume)
	}
	f.id = id
	return nil
}

// parseIdentity reads the content of the identityFile in the folder dir.
func parseIdentity(b []byte, dir string) (*identity, error) {
	id := &identity{}
	if err := json.Unmarshal(b, id); err != nil {
		return nil, fmt.Errorf("reading %s: %w", filepath.Join(dir, identityFile), err)
	}
	if id.Format != format {
		return nil, fmt.Errorf("the folder %s has format %d, and this client knows only format %d: use a newer client", dir, id.Format, format)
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

// close releases the lock.
func (f *folder) close() { _ = f.lock.Close() }

func (f *folder) path(elem ...string) string {
	return filepath.Join(append([]string{f.dir}, elem...)...)
}

func (f *folder) mkdir(elem ...string) error {
	if err := os.MkdirAll(f.path(elem...), 0o700); err != nil {
		return fmt.Errorf("making a folder: %w", err)
	}
	return nil
}

// bind checks that the folder is for the Volume whose key this is, or makes
// it so if it's new.
func (f *folder) bind(server, volume, keyID string) error {
	if f.id != nil {
		if f.id.KeyID != keyID {
			return fmt.Errorf("the folder %s is a Backup of another Volume that had the ID %q, as its key was a different one: use a new folder", f.dir, volume)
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
	file, err := os.OpenFile(f.path(newIdentityFile), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("writing a file: %w", err)
	}
	if err := putInPlace(file, b, f.path(identityFile)); err != nil {
		return err
	}
	f.id = id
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

// keepKey keeps the wrapped key, unless the folder has it.
func (f *folder) keepKey(k wrappedKey) error {
	name := k.MasterKeyID + ".json"
	var have wrappedKey
	if b, err := os.ReadFile(f.path(keysDir, name)); err == nil && json.Unmarshal(b, &have) == nil &&
		have.KeyID == k.KeyID && slices.Equal(have.Wrapped, k.Wrapped) {
		return nil
	}
	return f.writeJSON(k, keysDir, name)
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

func (f *folder) writeJSON(v any, elem ...string) error {
	b, err := encode(v)
	if err != nil {
		return err
	}
	return f.writeBytes(b, elem...)
}

func (f *folder) writeBytes(b []byte, elem ...string) error {
	tmp, err := os.CreateTemp(f.path(tmpDir), "")
	if err != nil {
		return fmt.Errorf("writing a file: %w", err)
	}
	return putInPlace(tmp, b, f.path(elem...))
}

// snapshots returns the manifests of the finished snapshots, oldest first,
// and that of one whose chunks are still being copied, if there's one. A
// manifest that can't be read is logged and left out.
func (f *folder) snapshots() (finished []manifest, partial *manifest, err error) {
	found, err := readSnapshots(os.DirFS(f.dir))
	if err != nil {
		return nil, nil, err
	}
	found.logUnreadable(f.log)
	finished, partial = found.finished, found.partial
	if partial != nil && isFinished(finished, *partial) {
		// The run stopped just before it removed it.
		if err := f.remove(snapshotsDir, partial.ID+partialSuffix); err != nil {
			return nil, nil, err
		}
		partial = nil
	}
	return finished, partial, nil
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

// readSnapshots reads the manifests in a Backup's files.
func readSnapshots(files fs.FS) (found foundSnapshots, err error) {
	entries, err := fs.ReadDir(files, snapshotsDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return found, fmt.Errorf("listing the snapshots: %w", err)
	}
	for _, e := range entries {
		name, isPartial := strings.CutSuffix(e.Name(), partialSuffix)
		if !isPartial {
			var isManifest bool
			if name, isManifest = strings.CutSuffix(e.Name(), manifestSuffix); !isManifest {
				continue
			}
		}
		m, err := readManifest(files, e.Name())
		if err == nil && m.ID != name {
			err = fmt.Errorf("it says it's the snapshot %q", m.ID)
		}
		if err != nil {
			found.unreadable = append(found.unreadable, unreadableManifest{name: e.Name(), err: err})
			continue
		}
		if isPartial {
			found.partial = &m
		} else {
			found.finished = append(found.finished, m)
		}
	}
	slices.SortFunc(found.finished, func(a, b manifest) int { return strings.Compare(a.ID, b.ID) })
	return found, nil
}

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

// remove removes a file, if it's there. Where a folder can't be synced, as
// on Windows, a power cut may bring it back.
func (f *folder) remove(elem ...string) error {
	path := f.path(elem...)
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing a file: %w", err)
	}
	return syncDir(filepath.Dir(path))
}

// records opens the records file of the snapshot m, and reads it. The
// caller closes the file.
func (f *folder) records(ctx context.Context, m manifest) (*os.File, []recordRef, []chunkName, error) {
	file, err := os.Open(f.path(snapshotsDir, m.ID+recordsSuffix))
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
// folder doesn't have. It lists the folder rather than trust an earlier
// snapshot, so one removed by mistake is fetched again. So is one without a
// checksum, which a run that was killed may leave, as it may not all have
// reached the disk. It doesn't read the chunks, so it doesn't notice one
// that was damaged since: flarefs backup verify does.
//
// It drops the checksum of a chunk that's gone. The server may have sealed
// it again since, as other bytes, which the old checksum would call
// damaged, or vouch for before they were all on the disk.
func (f *folder) lacking(ctx context.Context, names []chunkName) (_ []chunkName, err error) {
	ctx, span := tracing.Start(ctx, "backup find lacking chunks")
	defer tracing.End(span, &err)
	summed, err := f.summed(ctx)
	if err != nil {
		return nil, err
	}
	var lacking, stale []chunkName
	for len(names) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err //nolint:wrapcheck // the caller says what was interrupted.
		}
		first := names[0][0]
		n, _ := slices.BinarySearchFunc(names, int(first)+1, func(name chunkName, b int) int { return int(name[0]) - b })
		have := make(map[string]struct{})
		dir, _ := chunkPath(names[0])
		entries, err := readNames(f.path(chunksDir, dir))
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			have[e] = struct{}{}
		}
		for _, name := range names[:n] {
			_, listed := have[name.String()]
			_, hasSum := slices.BinarySearchFunc(summed, name, compareNames)
			if !listed || !hasSum {
				lacking = append(lacking, name)
			}
			if !listed && hasSum {
				stale = append(stale, name)
			}
		}
		names = names[n:]
	}
	if len(stale) == 0 {
		return lacking, nil
	}
	return lacking, f.dropSums(ctx, func(name chunkName) bool {
		_, drop := slices.BinarySearchFunc(stale, name, compareNames)
		return drop
	}, func(_ string, err error) error {
		if errors.Is(err, errEmptied) && !isDiskFault(err) {
			return nil
		}
		return err
	})
}

// readNames lists the names in a folder, which may not be there.
func readNames(dir string) ([]string, error) {
	d, err := os.Open(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("listing a folder: %w", err)
	}
	defer func() { _ = d.Close() }()
	names, err := d.Readdirnames(-1)
	if err != nil {
		return nil, fmt.Errorf("listing a folder: %w", err)
	}
	return names, nil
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
// leaves out damaged lines, whose chunks are then fetched again.
func (f *folder) checksumFiles(ctx context.Context, each func(file string, sums []checksum) error) error {
	files, err := readNames(f.path(checksumsDir))
	if err != nil {
		return err
	}
	for _, file := range files {
		if !strings.HasSuffix(file, checksumSuffix) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err //nolint:wrapcheck // the caller says what was interrupted.
		}
		b, err := os.ReadFile(f.path(checksumsDir, file))
		if err != nil {
			return fmt.Errorf("reading the checksums: %w", err)
		}
		var sums []checksum
		for line := range strings.Lines(string(b)) {
			if c, ok := parseChecksum(line); ok {
				sums = append(sums, c)
			}
		}
		if err := each(file, sums); err != nil {
			return err
		}
	}
	return nil
}

// summed returns the names of the chunks the folder has checksums for, in
// order.
func (f *folder) summed(ctx context.Context) ([]chunkName, error) {
	var names []chunkName
	err := f.checksumFiles(ctx, func(file string, sums []checksum) error {
		if len(sums) == 0 {
			// One that retire emptied, or that's all damage. It does no harm
			// if it stays.
			if err := f.remove(checksumsDir, file); err != nil && isDiskFault(err) {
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
// The error wraps errEmptied if what was to go from the file has gone.
func (f *folder) dropSums(ctx context.Context, drop func(chunkName) bool, refused func(file string, err error) error) error {
	return f.checksumFiles(ctx, func(file string, sums []checksum) error {
		kept := slices.DeleteFunc(slices.Clone(sums), func(c checksum) bool { return drop(c.name) })
		if len(kept) == len(sums) && len(sums) > 0 {
			return nil
		}
		// Opened first, so that one that can't be emptied isn't copied either.
		old, err := os.OpenFile(f.path(checksumsDir, file), os.O_WRONLY, 0)
		if err != nil {
			return refused(file, fmt.Errorf("emptying a file: %w", err))
		}
		if len(kept) > 0 {
			if err := f.addSums(runOf(file), kept); err != nil {
				_ = old.Close()
				return refused(file, err)
			}
		}
		if err := f.retire(old, checksumsDir, file); err != nil {
			return refused(file, err)
		}
		return nil
	})
}

// retire removes a file, which old has open, so that a power cut can't bring
// back what it held, even where a folder can't be synced: it empties the file
// first, and makes that durable. An old checksum that came back would call a chunk that was
// copied again since damaged.
func (f *folder) retire(old *os.File, elem ...string) error {
	if err := errors.Join(old.Truncate(0), old.Sync(), old.Close()); err != nil {
		return fmt.Errorf("emptying a file: %w", err)
	}
	if err := f.remove(elem...); err != nil {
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
func (f *folder) writeSums(run string, sums []checksum) error {
	if err := syncAll(f.dir); err != nil {
		return err
	}
	return f.addSums(run, sums)
}

// addSums writes checksums to a new file named by the run.
func (f *folder) addSums(run string, sums []checksum) error {
	// A run started in the same second as one that was stopped has its name.
	for n := 1; ; n++ {
		file := fmt.Sprintf("%s-%06d%s", run, n, checksumSuffix)
		_, err := os.Lstat(f.path(checksumsDir, file))
		if errors.Is(err, fs.ErrNotExist) {
			return f.writeBytes(linesOf(sums), checksumsDir, file)
		}
		if err != nil {
			return fmt.Errorf("writing the checksums: %w", err)
		}
	}
}
