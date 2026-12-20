package backup

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"log/slog"
	"maps"
	"math/bits"
	"math/rand/v2"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"go.opentelemetry.io/otel/attribute"
)

// ErrProblems is a check that found something wrong with the Backup.
var ErrProblems = errors.New("the Backup has problems")

const (
	// verifyReaders is how many chunks a check reads at once.
	verifyReaders = 4
	// sampledChunks is how many chunks a check opens with the master key.
	sampledChunks = 100
)

// VerifyConfig says what to check, and how far.
type VerifyConfig struct {
	// Snapshot is the finished snapshot to check, or empty for all of them.
	Snapshot string
	// Read is whether to read every chunk and check its checksum.
	Read bool
	// Master also opens the records and a sample of chunks, unless it's nil.
	Master *MasterKey
	// Report is called with each problem as it's found. An error from it
	// stops the check.
	Report func(Problem) error
}

// Problem is something wrong with a Backup.
type Problem struct {
	// Snapshot is the ID of the snapshot it's in, or empty if it's in what
	// all of them need.
	Snapshot string
	Text     string
}

// Verified counts what a check did.
type Verified struct {
	Snapshots, Problems int
	// Chunks is how many chunks the snapshots need that the Backup has, each
	// once.
	Chunks int
	// Read is how many of them were read whole, and Bytes their size.
	Read  int
	Bytes int64
	// Records is how many records were opened, and Opened how many chunks.
	Records, Opened int
}

// Verify checks that the Backup is whole, without a server. Its error wraps
// ErrProblems if it isn't, once every problem has been reported. With any
// error, it returns the counts as far as it got.
func (r *Reader) Verify(ctx context.Context, cfg VerifyConfig) (_ Verified, err error) {
	ctx, span := tracing.Start(ctx, "backup verify")
	defer tracing.End(span, &err)
	v := &verification{reader: r, cfg: cfg, gone: map[string]bool{}}
	err = v.run(ctx)
	span.SetAttributes(attribute.Int("flarefs.chunks", v.done.Chunks), attribute.Int("flarefs.problems", v.done.Problems))
	if err == nil && v.done.Problems > 0 {
		err = ErrProblems
	}
	return v.done, err
}

// verification is a check in progress. Chunks are known by their index in
// chunks, so that what's known of each stays small: a Backup can have
// millions, and many snapshots that need most of them.
type verification struct {
	reader *Reader
	cfg    VerifyConfig
	// cipher is nil without the master key.
	cipher *volumeCipher

	// chunks are those the folder has, in order.
	chunks []chunkName
	// summed is which of them have a checksum.
	summed bitset
	// sums are their checksums, if they're to be read. moreSums has the rest
	// of any with several, as one has for a while when a run copies it again.
	sums     [][sha256.Size]byte
	moreSums map[int][][sha256.Size]byte
	// lengths are their content's, from the extent lists, or 0 if unknown.
	lengths []uint32
	sample  []sampled

	checked []checkedSnapshot
	// gone are the snapshots reported as removed meanwhile.
	gone map[string]bool
	done Verified
}

// checkedSnapshot is a snapshot whose records are whole, and the chunks in
// the folder that it needs.
type checkedSnapshot struct {
	id    string
	needs bitset
}

// sampled is a chunk to open, and the SHA-256 of its content.
type sampled struct {
	// rank is random. Those with the lowest are the sample.
	rank  uint64
	chunk int
	sum   [sha256.Size]byte
}

func (v *verification) run(ctx context.Context) error {
	// The manifests first: by the time a finished snapshot has one, its
	// chunks and the key are there.
	found, err := v.reader.find(ctx)
	if err != nil {
		return err
	}
	snapshots, err := v.choose(ctx, found)
	if err != nil {
		return err
	}
	if err := v.key(found); err != nil {
		return err
	}
	if len(snapshots) == 0 {
		return nil
	}
	if err := v.list(ctx); err != nil {
		return err
	}
	if v.cipher != nil {
		v.lengths = make([]uint32, len(v.chunks))
	}
	for _, m := range snapshots {
		if err := v.snapshot(ctx, m); err != nil {
			return err
		}
	}
	return v.content(ctx)
}

// choose returns the manifests of the snapshots to check, and reports those
// that can't be read.
func (v *verification) choose(ctx context.Context, found foundSnapshots) ([]manifest, error) {
	snapshots := found.finished
	unreadable := slices.DeleteFunc(slices.Clone(found.unreadable), func(u unreadableManifest) bool {
		return u.partial() || (v.cfg.Snapshot != "" && u.id() != v.cfg.Snapshot)
	})
	switch {
	case v.cfg.Snapshot != "" && len(unreadable) == 0:
		m, err := v.reader.choose(ctx, v.cfg.Snapshot)
		if err != nil {
			return nil, err
		}
		snapshots = []manifest{m}
	case v.cfg.Snapshot != "":
		snapshots = nil
	case len(snapshots)+len(unreadable) == 0:
		return nil, errors.New("the Backup has no finished snapshot")
	}
	v.done.Snapshots = len(snapshots) + len(unreadable)
	for _, u := range unreadable {
		if err := v.report(u.id(), fmt.Sprintf("its manifest can't be read: %v", u.err)); err != nil {
			return nil, err
		}
	}
	return snapshots, nil
}

// key checks the Volume's key as the newest master key wraps it, which is
// the one that opens every snapshot (ADR 0028), and unwraps it if there's a
// master key. Another master key than that is an error.
func (v *verification) key(found foundSnapshots) error {
	all := found.all()
	if len(all) == 0 {
		return nil // No manifest can be read, which is reported already.
	}
	newest := slices.MaxFunc(all, func(a, b manifest) int { return strings.Compare(a.ID, b.ID) })
	if v.cfg.Master != nil && v.cfg.Master.ID() != newest.MasterKeyID {
		return fmt.Errorf("the Backup needs the master key with the ID %s, and the one given has the ID %s", newest.MasterKeyID, v.cfg.Master.ID())
	}
	name := path.Join(keysDir, newest.MasterKeyID+".json")
	b, err := fs.ReadFile(v.reader.files, name)
	if err != nil {
		return v.report("", fmt.Sprintf("no snapshot can be restored, as the Volume's wrapped key can't be read: %v", err))
	}
	w, err := v.reader.parseWrappedKey(b)
	if err == nil && v.cfg.Master != nil {
		v.cipher, err = v.cfg.Master.unwrap(w)
	}
	if err != nil {
		return v.report("", fmt.Sprintf("no snapshot can be restored with %s: %v", name, err))
	}
	return nil
}

// list finds the chunks the folder has, and their checksums.
func (v *verification) list(ctx context.Context) error {
	dirs, err := fs.ReadDir(v.reader.files, chunksDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("listing the chunks: %w", err)
	}
	for _, dir := range dirs {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("listing the chunks: %w", err)
		}
		if !dir.IsDir() {
			continue
		}
		files, err := fs.ReadDir(v.reader.files, path.Join(chunksDir, dir.Name()))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("listing the chunks: %w", err)
		}
		for _, file := range files {
			b, err := hex.DecodeString(file.Name())
			if err != nil || len(b) != len(chunkName{}) || file.IsDir() {
				continue
			}
			name := chunkName(b)
			if in, as := chunkPath(name); in == dir.Name() && as == file.Name() {
				v.chunks = append(v.chunks, name)
			}
		}
	}
	slices.SortFunc(v.chunks, compareNames)
	v.summed = newBitset(len(v.chunks))
	if v.cfg.Read {
		v.sums = make([][sha256.Size]byte, len(v.chunks))
		v.moreSums = map[int][][sha256.Size]byte{}
	}
	return v.reader.eachChecksum(ctx, func(c checksum) {
		i, found := v.index(c.name)
		if !found {
			return
		}
		if v.cfg.Read {
			if !v.summed.has(i) {
				v.sums[i] = c.sum
			} else if c.sum != v.sums[i] {
				v.moreSums[i] = append(v.moreSums[i], c.sum)
			}
		}
		v.summed.add(i)
	})
}

func (v *verification) index(name chunkName) (int, bool) {
	return slices.BinarySearchFunc(v.chunks, name, compareNames)
}

// snapshot checks the snapshot's records against its manifest, and that the
// folder has what they need.
func (v *verification) snapshot(ctx context.Context, m manifest) error {
	if m.KeyID != v.reader.id.KeyID {
		return v.report(m.ID, "it's of another Volume, as its key is a different one")
	}
	c := &recordsCheck{verification: v, needs: newBitset(len(v.chunks))}
	records, err := c.scan(ctx, m)
	if ctx.Err() != nil {
		return fmt.Errorf("checking the snapshot %s: %w", m.ID, ctx.Err())
	}
	if err != nil {
		return v.report(m.ID, fmt.Sprintf("its records can't be read: %v", err))
	}
	v.checked = append(v.checked, checkedSnapshot{id: m.ID, needs: c.needs})

	problems := c.problems
	slices.SortFunc(c.records, compareKeys)
	for _, key := range slices.Compact(c.records) {
		if _, found := slices.BinarySearchFunc(records, key, func(r recordRef, k recordKey) int { return compareKeys(r.key, k) }); !found {
			problems = append(problems, fmt.Sprintf("it needs the record %x, and doesn't have it", key))
		}
	}
	if v.cipher != nil && !c.root {
		problems = append(problems, "it has no root folder")
	}
	slices.SortFunc(c.missing, compareNames)
	missing := slices.Compact(c.missing)
	if n := c.needs.count() + len(missing); n != m.Chunks.Count {
		problems = append(problems, fmt.Sprintf("its records need %d chunks, and its manifest says %d", n, m.Chunks.Count))
	}
	if m.Complete != (len(m.Missing) == 0) {
		problems = append(problems, fmt.Sprintf("its manifest says complete is %t, and names %d missing chunks", m.Complete, len(m.Missing)))
	}
	known := make(map[string]bool, len(m.Missing))
	for _, name := range m.Missing {
		known[name] = true
	}
	for _, name := range missing {
		text := fmt.Sprintf("the chunk %s is missing", name)
		if known[name.String()] {
			text += ", as it was when the snapshot was taken"
		}
		problems = append(problems, text)
	}
	for i := range c.needs.all() {
		if !v.summed.has(i) {
			problems = append(problems, fmt.Sprintf("the chunk %s has no checksum", v.chunks[i]))
		}
	}
	return v.report(m.ID, problems...)
}

// recordsCheck is what a snapshot's records need, and what's wrong with them.
type recordsCheck struct {
	*verification

	// needs are the chunks they need that the folder has, and missing those
	// it doesn't.
	needs   bitset
	missing []chunkName
	records []recordKey
	// root is whether the Volume's root folder is among them.
	root     bool
	problems []string
}

func (c *recordsCheck) scan(ctx context.Context, m manifest) ([]recordRef, error) {
	file, err := c.reader.files.Open(path.Join(snapshotsDir, m.ID+recordsSuffix))
	if err != nil {
		return nil, err //nolint:wrapcheck // the caller says what it's of.
	}
	defer func() { _ = file.Close() }()
	f, ok := file.(recordsFile)
	if !ok {
		return nil, errors.New("the Backup's files can't be read at an offset")
	}
	return scanRecords(ctx, f, m.Records, c.record)
}

// record notes what a record needs, and opens it if there's a key.
func (c *recordsCheck) record(ref recordRef, r *flarefsv1.ExportRecord) error {
	for key := range slices.Chunk(r.GetRecords(), len(recordKey{})) {
		c.records = append(c.records, recordKey(key))
	}
	for name := range slices.Chunk(r.GetChunks(), len(chunkName{})) {
		c.chunk(chunkName(name))
	}
	if c.cipher == nil {
		return nil
	}
	opened, err := c.cipher.openRecord(ref.key, r.GetSealed())
	if err != nil {
		c.problems = append(c.problems, fmt.Sprintf("the record %x can't be opened: %v", ref.key, err))
		return nil
	}
	c.done.Records++
	if e := opened.GetEntry(); ref.root && e.GetId() == vfs.RootID && e.GetParent() == 0 && e.GetKind() == flarefsv1.Kind_KIND_FOLDER {
		c.root = true
	}
	packed := slices.Concat(opened.GetExtents().GetExtents(), opened.GetPage().GetExtents())
	if len(packed)%packedExtent != 0 {
		c.problems = append(c.problems, fmt.Sprintf("the record %x holds an extent list with the wrong length", ref.key))
		return nil
	}
	for x := range slices.Chunk(packed, packedExtent) {
		c.extent([sha256.Size]byte(x[4:]), binary.LittleEndian.Uint32(x))
	}
	return nil
}

// chunk notes a chunk that's needed, and returns its index if the folder
// has it.
func (c *recordsCheck) chunk(name chunkName) (int, bool) {
	i, found := c.index(name)
	if found {
		c.needs.add(i)
	} else {
		c.missing = append(c.missing, name)
	}
	return i, found
}

// extent notes a chunk as an extent list names it: by the SHA-256 of its
// content, with the content's length.
func (c *recordsCheck) extent(sum [sha256.Size]byte, length uint32) {
	i, found := c.chunk(c.cipher.chunkName(sum))
	if !found || c.lengths[i] != 0 {
		return // Missing, or seen before.
	}
	c.lengths[i] = length
	s := sampled{rank: rand.Uint64(), chunk: i, sum: sum} //nolint:gosec // it only has to be spread evenly.
	at, _ := slices.BinarySearchFunc(c.sample, s.rank, func(s sampled, rank uint64) int {
		if s.rank < rank {
			return -1
		}
		return 1
	})
	if at < sampledChunks {
		c.sample = slices.Insert(c.sample, at, s)
		c.sample = c.sample[:min(len(c.sample), sampledChunks)]
	}
}

// content checks the chunks themselves, each once however many snapshots
// need it, and reports what's wrong in each of those.
func (v *verification) content(ctx context.Context) error {
	needed := newBitset(len(v.chunks))
	for _, s := range v.checked {
		needed.union(s.needs)
	}
	v.done.Chunks = needed.count()
	if !v.cfg.Read && v.cipher == nil {
		return nil
	}
	damaged, err := v.checkChunks(ctx, needed)
	if err != nil {
		return err
	}
	for _, s := range v.checked {
		var problems []string
		for _, i := range slices.Sorted(maps.Keys(damaged)) {
			if s.needs.has(i) {
				problems = append(problems, fmt.Sprintf("the chunk %s %s", v.chunks[i], damaged[i]))
			}
		}
		if err := v.report(s.id, problems...); err != nil {
			return err
		}
	}
	return nil
}

// checkChunks checks the needed chunks, several at once, and returns what's
// wrong with each that isn't whole.
func (v *verification) checkChunks(ctx context.Context, needed bitset) (damaged map[int]string, err error) {
	ctx, span := tracing.Start(ctx, "backup verify chunks")
	defer tracing.End(span, &err)
	toOpen := make(map[int][sha256.Size]byte, len(v.sample))
	for _, s := range v.sample {
		toOpen[s.chunk] = s.sum
	}
	if v.cfg.Read {
		v.reader.log.Info("reading the chunks", slog.Int("chunks", v.done.Chunks))
	}
	damaged = map[int]string{}
	next := make(chan int)
	var mu sync.Mutex
	var workers sync.WaitGroup
	finished, reported := 0, time.Now()
	for range verifyReaders {
		workers.Go(func() {
			for i := range next {
				var open *[sha256.Size]byte
				if sum, ok := toOpen[i]; ok {
					open = &sum
				}
				size, problem := v.checkChunk(ctx, i, open)
				mu.Lock()
				finished++
				if problem != "" {
					damaged[i] = problem
				} else if open != nil {
					v.done.Opened++
				}
				if v.cfg.Read && size > 0 {
					v.done.Read++
					v.done.Bytes += size
				}
				if now := time.Now(); now.Sub(reported) >= progressEvery {
					reported = now
					v.reader.log.Info("checking chunks", slog.Int("done", finished), slog.Int("of", v.done.Chunks),
						slog.Int64("bytes_read", v.done.Bytes), slog.Int("damaged", len(damaged)))
				}
				mu.Unlock()
			}
		})
	}
feeding:
	for i := range needed.all() {
		select {
		case next <- i:
		case <-ctx.Done():
			break feeding
		}
	}
	close(next)
	workers.Wait()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("checking the chunks: %w", ctx.Err())
	}
	return damaged, nil
}

// checkChunk checks a chunk as far as was asked: its checksum, its size, and
// with open, its content, which has that SHA-256. It returns how much it
// read, and what's wrong, if anything is.
func (v *verification) checkChunk(ctx context.Context, i int, open *[sha256.Size]byte) (read int64, problem string) {
	name := v.chunks[i]
	unread := func(err error) string {
		if errors.Is(err, fs.ErrNotExist) {
			return "went while the Backup was being checked"
		}
		return fmt.Sprintf("can't be read: %v", err)
	}
	var size int64
	var sealed []byte
	if v.cfg.Read || open != nil {
		var err error
		if sealed, err = v.reader.readChunk(ctx, name); err != nil {
			return 0, unread(err)
		}
		size, read = int64(len(sealed)), int64(len(sealed))
		if v.cfg.Read && v.summed.has(i) {
			if sum := sha256.Sum256(sealed); sum != v.sums[i] && !slices.Contains(v.moreSums[i], sum) {
				return read, "is damaged: it doesn't match its checksum"
			}
		}
	} else {
		dir, file := chunkPath(name)
		info, err := fs.Stat(v.reader.files, path.Join(chunksDir, dir, file))
		if err != nil {
			return 0, unread(err)
		}
		size = info.Size()
	}
	if v.cipher != nil && v.lengths[i] != 0 && size != int64(v.lengths[i])+sealOverhead {
		return read, "is damaged: it has the wrong size"
	}
	if open != nil {
		if _, err := v.cipher.openChunk(*open, sealed); err != nil {
			return read, fmt.Sprintf("can't be opened: %v", err)
		}
	}
	return read, ""
}

// report reports problems with a snapshot, or if id is empty, with what all
// of them need. If the snapshot has gone, as after a prune, what it lacks
// says nothing, so it reports only that, once.
func (v *verification) report(id string, problems ...string) error {
	if len(problems) == 0 || v.gone[id] {
		return nil
	}
	if id != "" {
		if _, err := fs.Stat(v.reader.files, path.Join(snapshotsDir, id+manifestSuffix)); errors.Is(err, fs.ErrNotExist) {
			v.gone[id] = true
			problems = []string{"it was removed while the Backup was being checked, as a prune does: check again"}
		}
	}
	for _, text := range problems {
		v.done.Problems++
		if err := v.cfg.Report(Problem{Snapshot: id, Text: text}); err != nil {
			return err
		}
	}
	return nil
}

// bitset is a set of small numbers.
type bitset []uint64

func newBitset(n int) bitset { return make(bitset, (n+63)/64) }

func (b bitset) add(i int)      { b[i/64] |= 1 << (i % 64) }
func (b bitset) has(i int) bool { return b[i/64]&(1<<(i%64)) != 0 }

// union adds what's in other, which has the same size.
func (b bitset) union(other bitset) {
	for i, word := range other {
		b[i] |= word
	}
}

func (b bitset) count() int {
	n := 0
	for _, word := range b {
		n += bits.OnesCount64(word)
	}
	return n
}

// all yields the numbers in the set, in order.
func (b bitset) all() iter.Seq[int] {
	return func(yield func(int) bool) {
		for i, word := range b {
			for ; word != 0; word &= word - 1 {
				if !yield(i*64 + bits.TrailingZeros64(word)) {
					return
				}
			}
		}
	}
}
