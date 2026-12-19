package backup

import (
	"bufio"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// format is the version of the folder's layout that this client reads and
// writes.
const format = 1

// What a Backup's folder holds. Nothing in it is changed once it's
// written, except identityFile and the keys, so that a store that has no
// rename or append, or that locks its objects, can hold the same (#224).
const (
	// identityFile says which Volume the folder is for.
	identityFile = "backup.json"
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
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("the folder %s doesn't exist: make it first, or mount the disk it's on", dir)
	}
	if err != nil {
		return nil, fmt.Errorf("opening the folder: %w", err)
	}
	f := &folder{dir: dir, log: log}
	b, err := os.ReadFile(f.path(identityFile))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// An interrupted first run leaves these before there's an identity.
		ours := func(e fs.DirEntry) bool { return e.Name() != lockFile && e.Name() != tmpDir }
		if slices.ContainsFunc(entries, ours) {
			return nil, fmt.Errorf("the folder %s isn't empty, and isn't a Backup: use a new one", dir)
		}
	case err != nil:
		return nil, fmt.Errorf("opening the folder: %w", err)
	default:
		f.id = &identity{}
		if err := json.Unmarshal(b, f.id); err != nil {
			return nil, fmt.Errorf("reading %s: %w", f.path(identityFile), err)
		}
		if f.id.Format != format {
			return nil, fmt.Errorf("the folder %s has format %d, and this client knows only format %d: use a newer client", dir, f.id.Format, format)
		}
		if f.id.Volume != volume {
			return nil, fmt.Errorf("the folder %s is a Backup of the Volume %q: use a folder for each Volume", dir, f.id.Volume)
		}
	}

	if f.lock, err = os.OpenFile(f.path(lockFile), os.O_RDWR|os.O_CREATE, 0o600); err != nil {
		return nil, fmt.Errorf("opening the folder's lock: %w", err)
	}
	defer func() {
		if err != nil {
			f.close()
		}
	}()
	if err := tryLock(f.lock); err != nil {
		return nil, err
	}
	// What a run that was stopped was writing is of no use.
	if err := os.RemoveAll(f.path(tmpDir)); err != nil {
		return nil, fmt.Errorf("clearing unfinished files: %w", err)
	}
	for _, d := range []string{tmpDir, keysDir, snapshotsDir, chunksDir, checksumsDir} {
		if f.id == nil && d != tmpDir {
			continue // Until the server has answered, so a refused first run leaves none.
		}
		if err := f.mkdir(d); err != nil {
			return nil, err
		}
	}
	return f, nil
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
	for _, d := range []string{keysDir, snapshotsDir, chunksDir, checksumsDir} {
		if err := f.mkdir(d); err != nil {
			return err
		}
	}
	id := &identity{Format: format, Server: server, Volume: volume, KeyID: keyID}
	if err := f.writeJSON(id, identityFile); err != nil {
		return err
	}
	f.id = id
	return nil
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
func (f *folder) write(fill func(io.Writer) error, elem ...string) (err error) {
	tmp, err := os.CreateTemp(f.path(tmpDir), "")
	if err != nil {
		return fmt.Errorf("writing a file: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if err := fill(tmp); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("writing a file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("writing a file: %w", err)
	}
	to := f.path(elem...)
	if err := os.Rename(tmp.Name(), to); err != nil {
		return fmt.Errorf("writing a file: %w", err)
	}
	return syncDir(filepath.Dir(to))
}

func (f *folder) writeJSON(v any, elem ...string) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding %s: %w", elem[len(elem)-1], err)
	}
	return f.write(func(w io.Writer) error {
		if _, err := w.Write(append(b, '\n')); err != nil {
			return fmt.Errorf("writing a file: %w", err)
		}
		return nil
	}, elem...)
}

// snapshots returns the manifests of the finished snapshots, oldest first,
// and that of one whose chunks are still being copied, if there's one. A
// manifest that can't be read is logged and left out.
func (f *folder) snapshots() (finished []manifest, partial *manifest, err error) {
	entries, err := os.ReadDir(f.path(snapshotsDir))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, fmt.Errorf("listing the snapshots: %w", err)
	}
	for _, e := range entries {
		name, isPartial := strings.CutSuffix(e.Name(), partialSuffix)
		if !isPartial {
			var isManifest bool
			if name, isManifest = strings.CutSuffix(e.Name(), manifestSuffix); !isManifest {
				continue
			}
		}
		m, err := f.readManifest(e.Name())
		if err == nil && m.ID != name {
			err = fmt.Errorf("it says it's the snapshot %q", m.ID)
		}
		if err != nil {
			f.log.Error("a snapshot's manifest can't be read: leaving it out", slog.String("manifest", e.Name()), slog.Any("err", err))
			continue
		}
		if isPartial {
			partial = &m
		} else {
			finished = append(finished, m)
		}
	}
	slices.SortFunc(finished, func(a, b manifest) int { return strings.Compare(a.ID, b.ID) })
	if partial != nil && slices.ContainsFunc(finished, func(m manifest) bool { return m.ID == partial.ID }) {
		// The run stopped just before it removed it.
		if err := f.remove(snapshotsDir, partial.ID+partialSuffix); err != nil {
			return nil, nil, err
		}
		partial = nil
	}
	return finished, partial, nil
}

func (f *folder) readManifest(name string) (manifest, error) {
	b, err := os.ReadFile(f.path(snapshotsDir, name))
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

// remove removes a file, if it's there.
func (f *folder) remove(elem ...string) error {
	if err := os.Remove(f.path(elem...)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing a file: %w", err)
	}
	return nil
}

// records opens the records file of the snapshot m, and reads it. The
// caller closes the file.
func (f *folder) records(m manifest) (*os.File, []recordRef, []chunkName, error) {
	file, err := os.Open(f.path(snapshotsDir, m.ID+recordsSuffix))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("opening the records of the snapshot %s: %w", m.ID, err)
	}
	refs, chunks, err := readRecords(file, m.Records)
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
// reached the disk.
func (f *folder) lacking(names []chunkName) ([]chunkName, error) {
	summed, err := f.summed()
	if err != nil {
		return nil, err
	}
	var lacking []chunkName
	for len(names) > 0 {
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
			if listed {
				_, listed = slices.BinarySearchFunc(summed, name, compareNames)
			}
			if !listed {
				lacking = append(lacking, name)
			}
		}
		names = names[n:]
	}
	return lacking, nil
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

// nameIn returns the name of the chunk a checksum line is for.
func nameIn(line string) (name chunkName, ok bool) {
	i := strings.LastIndexByte(line, '/')
	if i < 0 || len(line) != len(checksum{}.line())-1 {
		return name, false
	}
	_, err := hex.Decode(name[:], []byte(line[i+1:]))
	return name, err == nil
}

// summed returns the names of the chunks the folder has checksums for, in
// order.
func (f *folder) summed() ([]chunkName, error) {
	files, err := readNames(f.path(checksumsDir))
	if err != nil {
		return nil, err
	}
	var names []chunkName
	for _, file := range files {
		if !strings.HasSuffix(file, checksumSuffix) {
			continue
		}
		if names, err = f.readSums(names, file); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(names, compareNames)
	return slices.Compact(names), nil
}

func (f *folder) readSums(names []chunkName, file string) ([]chunkName, error) {
	in, err := os.Open(f.path(checksumsDir, file))
	if err != nil {
		return nil, fmt.Errorf("reading the checksums: %w", err)
	}
	defer func() { _ = in.Close() }()
	lines := bufio.NewScanner(in)
	for lines.Scan() {
		// A damaged line only has its chunk fetched again.
		if name, ok := nameIn(lines.Text()); ok {
			names = append(names, name)
		}
	}
	if err := lines.Err(); err != nil {
		return nil, fmt.Errorf("reading the checksums: %w", err)
	}
	return names, nil
}

// writeSums makes the chunks durable, and then their checksums, in a file
// named by the run and n.
func (f *folder) writeSums(run string, n int, sums []checksum) error {
	if err := syncAll(f.dir); err != nil {
		return err
	}
	return f.write(func(w io.Writer) error {
		out := bufio.NewWriter(w)
		for _, c := range sums {
			if _, err := out.WriteString(c.line()); err != nil {
				return fmt.Errorf("writing the checksums: %w", err)
			}
		}
		if err := out.Flush(); err != nil {
			return fmt.Errorf("writing the checksums: %w", err)
		}
		return nil
	}, checksumsDir, fmt.Sprintf("%s-%06d%s", run, n, checksumSuffix))
}
