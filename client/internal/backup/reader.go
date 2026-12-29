package backup

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"log/slog"
	"math"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/names"
	"github.com/andrewheberle/flarefs/client/internal/printable"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// listTries is how many times the snapshots are listed, if one goes as its
// manifest is read: a run renames them, and a prune removes them.
const listTries = 3

// Reader reads a Backup. It takes no lock and writes nothing, so it works
// on a read-only copy, and never stops a run. What it reads may go partway
// through, which it returns as an error wrapping fs.ErrNotExist.
type Reader struct {
	// files is the Backup's folder. Any store of files can be one, if those
	// it opens can be read at an offset.
	files fs.FS
	// dir is that folder. It's empty for a bucket.
	dir string
	// bucket is set if files is a bucket's, and temp is then the folder for
	// temporary files, or empty for the system's.
	bucket bool
	temp   string
	id     identity
	log    *slog.Logger
}

// Open opens the Backup in the folder at dir for reading.
func Open(ctx context.Context, dir string, log *slog.Logger) (*Reader, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("opening the folder: %w", err)
	}
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("the folder %s doesn't exist", dir)
	}
	r, err := newReader(os.DirFS(dir), "the folder "+dir, log)
	if err != nil {
		return nil, err
	}
	r.dir = dir
	return r, nil
}

// readersAtOnce is how many requests a Reader makes at once to list a bucket.
const readersAtOnce = 8

// OpenBucket opens the Backup in a bucket for reading. The Reader works until
// ctx ends.
func OpenBucket(ctx context.Context, b Bucket, log *slog.Logger) (*Reader, error) {
	s, err := newBucket(b, readersAtOnce, log)
	if err != nil {
		return nil, err
	}
	return newBucketReader(ctx, s, b, log)
}

func newBucketReader(ctx context.Context, s store, b Bucket, log *slog.Logger) (*Reader, error) {
	r, err := newReader(storeFS{ctx: ctx, store: s}, b.String(), log)
	if err != nil {
		return nil, err
	}
	r.bucket, r.temp = true, b.TempDir
	return r, nil
}

// newReader returns a Reader of files, which are at where.
func newReader(files fs.FS, where string, log *slog.Logger) (*Reader, error) {
	b, err := fs.ReadFile(files, identityFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s isn't a Backup: it has no %s", where, identityFile)
	}
	if err != nil {
		return nil, fmt.Errorf("opening the Backup: %w", err)
	}
	id, err := parseIdentity(b, where)
	if err != nil {
		return nil, err
	}
	return &Reader{files: files, id: *id, log: log}, nil
}

// Volume returns the ID of the Volume the Backup is of, and the server it
// was first taken from.
func (r *Reader) Volume() (volume, server string) { return r.id.Volume, r.id.Server }

// SnapshotInfo describes a snapshot, as far as it can be without the master
// key.
type SnapshotInfo struct {
	ID string
	// Unreadable is whether its manifest can't be read, which leaves only
	// its ID.
	Unreadable bool
	// Taken is when its export started.
	Taken time.Time
	// Finished is whether the run that takes it is done. Until then, or the
	// next run, its chunks may still be on the way.
	Finished bool
	// Complete is whether the Backup had every chunk it needs when it was
	// finished, and Missing how many it lacked.
	Complete bool
	Missing  int
	// Chunks is how many chunks it needs, and AddedBytes the size of those
	// its run copied.
	Chunks     int
	AddedBytes int64
	// RecordsBytes is the size of its records.
	RecordsBytes int64
}

func (m manifest) describe() SnapshotInfo {
	return SnapshotInfo{
		ID: m.ID, Taken: m.Started, Finished: m.Finished != nil, Complete: m.Complete, Missing: len(m.Missing),
		Chunks: m.Chunks.Count, AddedBytes: m.Chunks.AddedBytes, RecordsBytes: m.Records.Bytes,
	}
}

// Snapshots lists the snapshots, newest first, with any that's unfinished
// or whose manifest can't be read, which is logged too.
func (r *Reader) Snapshots(ctx context.Context) ([]SnapshotInfo, error) {
	found, err := r.find(ctx)
	if err != nil {
		return nil, err
	}
	var infos []SnapshotInfo
	for _, m := range found.all() {
		infos = append(infos, m.describe())
	}
	for _, u := range found.unreadable {
		if !slices.ContainsFunc(infos, func(s SnapshotInfo) bool { return s.ID == u.id() }) {
			infos = append(infos, SnapshotInfo{ID: u.id(), Unreadable: true})
		}
	}
	slices.SortFunc(infos, func(a, b SnapshotInfo) int { return strings.Compare(b.ID, a.ID) })
	return infos, nil
}

// find reads the manifests, and logs those it can't.
func (r *Reader) find(ctx context.Context) (found foundSnapshots, err error) {
	for range listTries {
		if err := ctx.Err(); err != nil {
			return found, fmt.Errorf("reading the snapshots: %w", err)
		}
		if found, err = readSnapshots(r.files); err != nil {
			return found, fmt.Errorf("reading the snapshots: %w", err)
		}
		if !slices.ContainsFunc(found.unreadable, func(u unreadableManifest) bool { return errors.Is(u.err, fs.ErrNotExist) }) {
			break
		}
	}
	found.logUnreadable(r.log)
	if found.partial != nil && isFinished(found.finished, *found.partial) {
		found.partial = nil
	}
	return found, nil
}

// all returns every manifest that was read.
func (s foundSnapshots) all() []manifest {
	all := slices.Clone(s.finished)
	if s.partial != nil {
		all = append(all, *s.partial)
	}
	return all
}

// id returns the ID of the manifest's snapshot, which its name starts with.
func (u unreadableManifest) id() string {
	id, _, _ := strings.Cut(u.name, ".")
	return id
}

// partial reports whether it's of a snapshot that isn't finished.
func (u unreadableManifest) partial() bool { return strings.HasSuffix(u.name, partialSuffix) }

// choose returns the manifest of the finished snapshot id, or of the newest
// complete one if id is empty. If a newer one can't be read, which is the
// newest complete one isn't known, so it has to be named.
func (r *Reader) choose(ctx context.Context, id string) (manifest, error) {
	found, err := r.find(ctx)
	if err != nil {
		return manifest{}, err
	}
	if id == "" {
		for _, m := range slices.Backward(found.finished) {
			if !m.Complete {
				continue
			}
			for _, u := range found.unreadable {
				if !u.partial() && u.id() > m.ID {
					return manifest{}, fmt.Errorf("the manifest of the snapshot %s can't be read, and the newest complete one that can is the older %s: name a snapshot to use", printable.Line(u.id()), m.ID)
				}
			}
			return m, nil
		}
		if len(found.finished) > 0 {
			return manifest{}, errors.New("the Backup has no complete snapshot: name an incomplete one to use it")
		}
		return manifest{}, errors.New("the Backup has no finished snapshot")
	}
	for _, m := range found.finished {
		if m.ID == id {
			return m, nil
		}
	}
	if found.partial != nil && found.partial.ID == id {
		return manifest{}, fmt.Errorf("the snapshot %s isn't finished: run the Backup again to finish it", id)
	}
	return manifest{}, fmt.Errorf("the Backup has no snapshot %s that can be read", id)
}

// unwrap returns the cipher for the Volume's key. Whichever master key
// wrapped it, it's the same key (ADR 0028), so any that the folder still
// has the wrapping of will do. An error names the newest's.
func (r *Reader) unwrap(ctx context.Context, master MasterKey) (*volumeCipher, error) {
	c, err := r.openKey(master.ID(), &master)
	if errors.Is(err, fs.ErrNotExist) {
		found, findErr := r.find(ctx)
		if findErr != nil {
			return nil, findErr
		}
		all := found.all()
		if len(all) == 0 {
			return nil, errors.New("the Backup has no snapshot that says which master key it needs")
		}
		newest := slices.MaxFunc(all, func(a, b manifest) int { return strings.Compare(a.ID, b.ID) })
		if newest.MasterKeyID != master.ID() {
			return nil, fmt.Errorf("the Backup needs the master key with the ID %s, and the one given has the ID %s", printable.Line(newest.MasterKeyID), master.ID())
		}
		// It's the right one. A run may have added the file since, after a
		// rotation, as it does so before it writes the manifest.
		if c, err = r.openKey(master.ID(), &master); errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("the master key is the right one, but the Backup lacks the Volume's key that it wraps: %w", err)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("opening the Volume's wrapped key: %w", err)
	}
	return c, nil
}

// openKey returns the cipher for the Volume's key from the first of the master
// key id's wrappings that master opens. Without master, it returns nil once one
// looks whole. One that's damaged is only logged if another opens. The error
// wraps fs.ErrNotExist if there's none.
func (r *Reader) openKey(id string, master *MasterKey) (*volumeCipher, error) {
	files, err := fs.ReadDir(r.files, keysDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("listing %s: %w", keysDir, err)
	}
	names := wrappings(files, id)
	if len(names) == 0 {
		return nil, fmt.Errorf("%s: %w", path.Join(keysDir, id+keySuffix), fs.ErrNotExist)
	}
	var damaged []error
	for _, name := range names {
		name = path.Join(keysDir, name)
		c, err := r.openWrapping(name, master)
		if errors.Is(err, errStore) {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if err == nil {
			for _, err := range damaged {
				r.log.Warn("a copy of the Volume's wrapped key can't be used: using another", slog.Any("err", err))
			}
			return c, nil
		}
		damaged = append(damaged, fmt.Errorf("%s: %w", name, err))
	}
	err = damaged[0]
	for _, more := range damaged[1:] {
		err = fmt.Errorf("%w; %w", err, more)
	}
	return nil, err
}

// openWrapping opens one file of keysDir, or only checks it without a master
// key.
func (r *Reader) openWrapping(name string, master *MasterKey) (*volumeCipher, error) {
	b, err := fs.ReadFile(r.files, name)
	if err != nil {
		return nil, err //nolint:wrapcheck // the caller says which file it is.
	}
	w, err := r.parseWrappedKey(b)
	if err != nil || master == nil {
		return nil, err
	}
	return master.unwrap(w)
}

// wrappings returns the names of the files that hold the Volume's key as the
// master key id wraps it, out of those in keysDir. The one that has only the
// ID in its name is first, as it's usually the only one.
func wrappings(files []fs.DirEntry, id string) []string {
	var names []string
	for _, file := range files {
		rest, ok := strings.CutPrefix(file.Name(), id)
		if ok {
			rest, ok = strings.CutSuffix(rest, keySuffix)
		}
		if !ok {
			continue
		}
		if rest == "" {
			names = slices.Insert(names, 0, file.Name())
			continue
		}
		sum, ok := strings.CutPrefix(rest, "-")
		if b, err := hex.DecodeString(sum); ok && err == nil && len(b) == sha256.Size {
			names = append(names, file.Name())
		}
	}
	return names
}

// parseWrappedKey reads a file of keysDir, and checks what it can without the
// master key: that it's this Backup's, and has a whole key in it.
func (r *Reader) parseWrappedKey(b []byte) (wrappedKey, error) {
	var w wrappedKey
	if err := json.Unmarshal(b, &w); err != nil {
		return w, fmt.Errorf("reading the Volume's wrapped key: %w", err)
	}
	if w.KeyID != r.id.KeyID {
		return w, fmt.Errorf("the wrapped key is %q, and the Backup's is %q: it belongs to another Backup", w.KeyID, r.id.KeyID)
	}
	if len(w.Wrapped) != wrappedLength {
		return w, fmt.Errorf("the Volume's wrapped key is damaged: it has %d bytes, not %d", len(w.Wrapped), wrappedLength)
	}
	return w, nil
}

// listChunks returns the names of the chunks the folder has, in order. sizes
// has their sizes if it's a bucket, whose listing says, and otherwise it's
// nil.
func (r *Reader) listChunks(ctx context.Context) (chunks []chunkName, sizes []int64, err error) {
	dirs, err := fs.ReadDir(r.files, chunksDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, fmt.Errorf("listing the chunks: %w", err)
	}
	dirs = slices.DeleteFunc(dirs, func(d fs.DirEntry) bool { return !d.IsDir() })
	atOnce := 1
	if r.bucket {
		atOnce = readersAtOnce
	}
	type listed struct {
		name chunkName
		size int64
	}
	found := make([][]listed, len(dirs))
	if err := eachOf(ctx, len(dirs), atOnce, func(_ context.Context, i int) error {
		dir := dirs[i].Name()
		files, err := fs.ReadDir(r.files, path.Join(chunksDir, dir))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err //nolint:wrapcheck // it's wrapped below.
		}
		for _, file := range files {
			b, err := hex.DecodeString(file.Name())
			if err != nil || len(b) != len(chunkName{}) || file.IsDir() {
				continue
			}
			chunk := listed{name: chunkName(b)}
			if in, as := chunkPath(chunk.name); in != dir || as != file.Name() {
				continue
			}
			if r.bucket {
				chunk.size = sizeOfEntry(file)
			}
			found[i] = append(found[i], chunk)
		}
		return nil
	}); err != nil {
		return nil, nil, fmt.Errorf("listing the chunks: %w", err)
	}
	all := slices.Concat(found...)
	slices.SortFunc(all, func(a, b listed) int { return compareNames(a.name, b.name) })
	chunks = make([]chunkName, len(all))
	if r.bucket {
		sizes = make([]int64, len(all))
	}
	for i, chunk := range all {
		chunks[i] = chunk.name
		if r.bucket {
			sizes[i] = chunk.size
		}
	}
	return chunks, sizes, nil
}

// openRecords opens the records file of the snapshot id. In a bucket, it's a
// temporary copy, as its records are read one by one.
func (r *Reader) openRecords(ctx context.Context, id string) (fs.File, error) {
	name := path.Join(snapshotsDir, id+recordsSuffix)
	if s, ok := r.files.(storeFS); ok {
		return copyToTemp(ctx, s.store, name, r.temp)
	}
	return r.files.Open(name) //nolint:wrapcheck // the caller says what it's of.
}

// Entry is a file or folder in a snapshot.
type Entry struct {
	ID uint64
	// parent is the folder holding it, or 0 for the root and for a file or
	// folder that had lost its name.
	parent     uint64
	Name       string
	Folder     bool
	Size       uint64
	Generation uint64
	// Attributes are Windows attributes, without FILE_ATTRIBUTE_DIRECTORY.
	Attributes uint32
	// CreatedNs and WrittenNs are in nanoseconds since the Unix epoch.
	CreatedNs, WrittenNs int64
}

// Snapshot is a snapshot opened with the master key. Its methods can be called
// at once, apart from Close.
type Snapshot struct {
	SnapshotInfo

	files   fs.FS
	dir     string
	file    fs.File
	cipher  *volumeCipher
	records []recordRef
	// entries is ordered by parent.
	entries []Entry
	root    Entry
}

// Snapshot opens the finished snapshot id, or the newest complete one if
// it's empty. It reads every record, so a snapshot that's damaged is
// refused rather than shown in part. The caller closes it.
func (r *Reader) Snapshot(ctx context.Context, id string, master MasterKey) (_ *Snapshot, err error) {
	ctx, span := tracing.Start(ctx, "backup open snapshot")
	defer tracing.End(span, &err)
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("opening the snapshot: %w", err)
	}
	// The key first, as reading the records takes a while.
	c, err := r.unwrap(ctx, master)
	if err != nil {
		return nil, err
	}
	m, err := r.choose(ctx, id)
	if err != nil {
		return nil, err
	}
	if m.KeyID != r.id.KeyID {
		return nil, fmt.Errorf("the snapshot %s is of another Volume, as its key is a different one", m.ID)
	}
	file, err := r.openRecords(ctx, m.ID)
	if err != nil {
		return nil, fmt.Errorf("opening the records of the snapshot %s: %w", m.ID, err)
	}
	defer func() {
		if err != nil {
			_ = file.Close()
		}
	}()
	records, ok := file.(recordsFile)
	if !ok {
		return nil, errors.New("the Backup's files can't be read at an offset")
	}
	s := &Snapshot{SnapshotInfo: m.describe(), files: r.files, dir: r.dir, file: file, cipher: c}
	if s.records, err = scanRecords(ctx, records, m.Records, s.addEntry); err != nil {
		return nil, fmt.Errorf("reading the records of the snapshot %s: %w", m.ID, err)
	}
	slices.SortFunc(s.entries, func(a, b Entry) int { return cmp.Compare(a.parent, b.parent) })
	// The root has no folder above it, but nor has a file or folder that was
	// deleted while something had it open.
	for _, e := range s.children(0) {
		if e.Folder && e.ID == vfs.RootID {
			s.root = e
			return s, nil
		}
	}
	return nil, fmt.Errorf("the snapshot %s has no root folder", m.ID)
}

// Close closes the snapshot's records.
func (s *Snapshot) Close() error {
	if err := s.file.Close(); err != nil {
		return fmt.Errorf("closing the snapshot: %w", err)
	}
	return nil
}

// addEntry keeps the file or folder that the record holds, if it's one.
// Only a root is.
func (s *Snapshot) addEntry(ref recordRef, r *flarefsv1.ExportRecord) error {
	if !ref.root {
		return nil
	}
	opened, err := s.cipher.openRecord(ref.key, r.GetSealed())
	if err != nil {
		return fmt.Errorf("opening a record: %w", err)
	}
	if e := opened.GetEntry(); e != nil {
		s.entries = append(s.entries, Entry{
			ID: e.GetId(), parent: e.GetParent(), Name: e.GetName(), Folder: e.GetKind() == flarefsv1.Kind_KIND_FOLDER,
			Size: e.GetSize(), Generation: e.GetGeneration(), Attributes: e.GetAttributes(), CreatedNs: e.GetCreatedNs(), WrittenNs: e.GetWrittenNs(),
		})
	}
	return nil
}

// children returns the entries in the folder with this ID.
func (s *Snapshot) children(id uint64) []Entry {
	byParent := func(e Entry, id uint64) int { return cmp.Compare(e.parent, id) }
	from, _ := slices.BinarySearchFunc(s.entries, id, byParent)
	n, _ := slices.BinarySearchFunc(s.entries[from:], id, func(e Entry, id uint64) int {
		if e.parent == id {
			return -1
		}
		return byParent(e, id)
	})
	return s.entries[from : from+n]
}

// Found is an entry, and its path from the Volume's root as the snapshot
// has it, which can differ in case from the one asked for.
type Found struct {
	Entry

	Path []string
}

// Find returns the file or folder at path, one name per level from the
// Volume's root, which is the empty path. Names match as the server
// compares them (ADR 0011).
func (s *Snapshot) Find(path []string) (Found, bool) {
	at := Found{Entry: s.root}
	for _, name := range path {
		key := names.Key(name)
		children := s.children(at.ID)
		i := slices.IndexFunc(children, func(e Entry) bool { return names.Key(e.Name) == key })
		if !at.Folder || i < 0 {
			return Found{}, false
		}
		at = Found{Entry: children[i], Path: append(at.Path, children[i].Name)}
	}
	return at, true
}

// Walk yields everything under the folder at, in order of name, each with
// its path from that folder. A folder comes before what's in it.
func (s *Snapshot) Walk(at Entry) iter.Seq2[[]string, Entry] {
	return func(yield func([]string, Entry) bool) { s.walk(nil, at, yield) }
}

func (s *Snapshot) walk(under []string, at Entry, yield func([]string, Entry) bool) bool {
	type named struct {
		key string
		Entry
	}
	children := s.children(at.ID)
	sorted := make([]named, len(children))
	for i, e := range children {
		sorted[i] = named{key: names.Key(e.Name), Entry: e}
	}
	slices.SortFunc(sorted, func(a, b named) int { return strings.Compare(a.key, b.key) })
	for _, e := range sorted {
		path := append(slices.Clip(under), e.Name)
		if !yield(path, e.Entry) || (e.Folder && !s.walk(path, e.Entry, yield)) {
			return false
		}
	}
	return true
}

// Extent is a part of a file's content: the SHA-256 of the chunk that holds
// it, and its length.
type Extent struct {
	SHA256 [sha256.Size]byte
	Length uint32
}

// How the server packs an extent, and a page in an extent list's index
// (export.proto).
const (
	packedExtent = 4 + sha256.Size
	packedPage   = sha256.Size + 4 + 8
)

// Extents returns the content of the file e, in order.
func (s *Snapshot) Extents(ctx context.Context, e Entry) ([]Extent, error) {
	if e.Folder || e.Size == 0 {
		return nil, nil
	}
	list, err := s.record(ctx, "extents "+strconv.FormatUint(e.ID, 10)+" "+strconv.FormatUint(e.Generation, 10))
	if err != nil {
		return nil, fmt.Errorf("reading an extent list: %w", err)
	}
	extents := list.GetExtents()
	if extents.GetFileId() != e.ID || extents.GetGeneration() != e.Generation {
		return nil, errors.New("reading an extent list: the record holds something else")
	}
	packed := extents.GetExtents()
	index := extents.GetIndex()
	if len(index)%packedPage != 0 {
		return nil, errors.New("reading an extent list: its index has the wrong length")
	}
	for page := range slices.Chunk(index, packedPage) {
		r, err := s.record(ctx, fmt.Sprintf("page %x", page[:sha256.Size]))
		if err != nil {
			return nil, fmt.Errorf("reading a page of an extent list: %w", err)
		}
		b := r.GetPage().GetExtents()
		if sha256.Sum256(b) != [sha256.Size]byte(page) {
			return nil, errors.New("reading a page of an extent list: its content isn't what its name says")
		}
		packed = append(packed, b...)
	}
	if len(packed)%packedExtent != 0 {
		return nil, errors.New("reading an extent list: it has the wrong length")
	}
	parsed := make([]Extent, 0, len(packed)/packedExtent)
	var size uint64
	for b := range slices.Chunk(packed, packedExtent) {
		x := Extent{Length: binary.LittleEndian.Uint32(b), SHA256: [sha256.Size]byte(b[4:])}
		size += uint64(x.Length)
		parsed = append(parsed, x)
	}
	if size != e.Size {
		return nil, fmt.Errorf("reading an extent list: it covers %d bytes, and the file has %d", size, e.Size)
	}
	return parsed, nil
}

// record reads and opens the record with this label.
func (s *Snapshot) record(ctx context.Context, label string) (*flarefsv1.ExportedRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err //nolint:wrapcheck // the caller says what was interrupted.
	}
	key := s.cipher.recordKey(label)
	at, found := slices.BinarySearchFunc(s.records, key, func(r recordRef, k recordKey) int { return compareKeys(r.key, k) })
	if !found {
		return nil, errBroken
	}
	r, _, err := s.records[at].read(nil)
	if err != nil {
		return nil, err
	}
	return s.cipher.openRecord(key, r.GetSealed())
}

// Chunk reads the content of x from the Backup, and checks it. The error
// wraps fs.ErrNotExist if the Backup lacks the chunk.
func (s *Snapshot) Chunk(ctx context.Context, x Extent) (_ []byte, err error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("reading a chunk: %w", err)
	}
	dir, name := chunkPath(s.cipher.chunkName(x.SHA256))
	file, err := within(ctx, s.files).Open(path.Join(chunksDir, dir, name))
	if err != nil {
		return nil, fmt.Errorf("opening a chunk: %w", err)
	}
	defer func() { _ = file.Close() }()
	// One byte more than it should have shows one that's too long.
	sealed, err := io.ReadAll(io.LimitReader(file, min(int64(x.Length), math.MaxInt32)+sealOverhead+1))
	if err != nil {
		return nil, fmt.Errorf("reading a chunk: %w", err)
	}
	content, err := s.cipher.openChunk(x.SHA256, sealed)
	if err != nil {
		return nil, fmt.Errorf("opening the chunk %s: %w", name, err)
	}
	if len(content) != int(x.Length) {
		return nil, fmt.Errorf("the chunk %s has %d bytes, not %d", name, len(content), x.Length)
	}
	return content, nil
}

// hasChunk checks that the Backup has the chunk for x, at its full size,
// without reading it.
func (s *Snapshot) hasChunk(ctx context.Context, x Extent) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("looking for a chunk: %w", err)
	}
	dir, name := chunkPath(s.cipher.chunkName(x.SHA256))
	info, err := fs.Stat(within(ctx, s.files), path.Join(chunksDir, dir, name))
	if err != nil {
		return fmt.Errorf("looking for a chunk: %w", err)
	}
	if info.Size() != int64(x.Length)+sealOverhead {
		return fmt.Errorf("the chunk %s is damaged: it has the wrong size", name)
	}
	return nil
}
