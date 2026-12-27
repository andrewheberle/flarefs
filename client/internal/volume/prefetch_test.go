package volume

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/work"
)

// The times and sizes of the simulation in #645: what a call and a download
// take, and the files' chunks.
const (
	slowCall     = 51 * time.Millisecond
	slowDownload = 180 * time.Millisecond
	slowChunk    = 256 << 10
	slowChunks   = 32 // 8 MiB, prefetchLimit
)

// unrelated is the ID of the slowServer's file that nobody saves. The saved
// ones' IDs count up from the next.
const unrelated = 2

// slowServer is a Volume of files whose calls and downloads take time, for
// tests under synctest's clock.
type slowServer struct {
	mu sync.Mutex
	// files holds each file's chunks, as it is now, and gens its Generation.
	files map[uint64][]slowName
	gens  map[uint64]uint64
	names map[[32]byte]slowName
	// calls counts the GetExtents, and fetched the downloads begun, in order.
	calls   int
	fetched []slowName
	// running and most count the downloads under way of files but the
	// unrelated one, and obsolete the downloads begun of a version that had
	// been replaced.
	running, most, obsolete int
	// refuse has GetExtents fail.
	refuse bool
}

// slowName is a chunk by the file and Generation that first had it.
type slowName struct {
	id, gen uint64
	index   int
}

func (n slowName) bytes() []byte {
	b := make([]byte, slowChunk)
	binary.BigEndian.PutUint64(b, n.id)
	binary.BigEndian.PutUint64(b[8:], n.gen)
	binary.BigEndian.PutUint64(b[16:], uint64(n.index))
	return b
}

func (s *slowServer) entry(id uint64) *flarefsv1.Entry {
	return &flarefsv1.Entry{
		Id: id, Parent: 1, Name: fmt.Sprintf("%d.bin", id), Kind: flarefsv1.Kind_KIND_FILE,
		Size: uint64(len(s.files[id])) * slowChunk, Generation: s.gens[id],
	}
}

// save gives the file a new version and returns the push of it, for Apply.
// It replaces the first changed of its chunks.
func (s *slowServer) save(id uint64, changed int) []*flarefsv1.Change {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gens[id]++
	chunks := slices.Clone(s.files[id])
	if chunks == nil {
		chunks = make([]slowName, slowChunks)
	}
	for i := range chunks[:changed] {
		chunks[i] = slowName{id, s.gens[id], i}
		s.names[sha256.Sum256(chunks[i].bytes())] = chunks[i]
	}
	s.files[id] = chunks
	return []*flarefsv1.Change{{Id: id, Parent: 1, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT, Entry: s.entry(id)}}
}

func (s *slowServer) Call(_ context.Context, m *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	// Half the time each way, so a push can overtake an answer.
	time.Sleep(slowCall / 2)
	defer time.Sleep(slowCall / 2)
	s.mu.Lock()
	defer s.mu.Unlock()
	switch call := m.GetCall().(type) {
	case *flarefsv1.ClientMessage_ReadDir:
		r := &flarefsv1.ReadDirResult{}
		for id := range s.files {
			r.Entries = append(r.Entries, s.entry(id))
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_ReadDir{ReadDir: r}}, nil
	case *flarefsv1.ClientMessage_Lookup:
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_Lookup{Lookup: &flarefsv1.LookupResult{Entry: &flarefsv1.Entry{Id: 1, Kind: flarefsv1.Kind_KIND_FOLDER}}}}, nil
	case *flarefsv1.ClientMessage_GetExtents:
		s.calls++
		if s.refuse {
			return nil, errors.New("refused")
		}
		id := call.GetExtents.GetId()
		r := &flarefsv1.GetExtentsResult{Generation: s.gens[id], Size: s.entry(id).GetSize()}
		for _, n := range s.files[id] {
			h := sha256.Sum256(n.bytes())
			r.Extents = append(r.Extents, &flarefsv1.Extent{Sha256: h[:], Length: slowChunk})
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_GetExtents{GetExtents: r}}, nil
	case *flarefsv1.ClientMessage_Open:
		id := uint64(unrelated + 1)
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_Open{Open: &flarefsv1.OpenResult{Entry: s.entry(id), Handle: 1}}}, nil
	}
	return nil, errors.New("unexpected call")
}

func (s *slowServer) Send(ctx context.Context, m *flarefsv1.ClientMessage) (func(context.Context) (*flarefsv1.Reply, error), error) {
	return sendByCall(ctx, s, m)
}

func (s *slowServer) Fetch(ctx context.Context, hash [32]byte) ([]byte, error) {
	s.mu.Lock()
	n, ok := s.names[hash]
	if !ok {
		s.mu.Unlock()
		return nil, data.ErrNoChunk
	}
	s.fetched = append(s.fetched, n)
	if !slices.Contains(s.files[n.id], n) {
		s.obsolete++
	}
	if n.id != unrelated {
		s.running++
		s.most = max(s.most, s.running)
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if n.id != unrelated {
			s.running--
		}
	}()
	select {
	case <-time.After(slowDownload):
		return n.bytes(), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// count returns the GetExtents made, and the downloads begun, so far.
func (s *slowServer) count() (calls, fetches int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls, len(s.fetched)
}

// of returns how many chunks first in the file's Generation gen were
// downloaded.
func (s *slowServer) of(id, gen uint64) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out int
	for _, n := range s.fetched {
		if n.id == id && n.gen == gen {
			out++
		}
	}
	return out
}

// newSlow returns an FS on a slowServer holding the unrelated file and files
// more, each of which is open here with its list of extents cached.
func newSlow(t *testing.T, files int) (*FS, *slowServer) {
	t.Helper()
	s := &slowServer{files: map[uint64][]slowName{}, gens: map[uint64]uint64{}, names: map[[32]byte]slowName{}}
	for id := range uint64(files + 1) {
		s.save(unrelated+id, slowChunks)
	}
	store, err := data.OpenStore(t.Context(), t.TempDir(), 1<<30, s, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err := store.SetKey(make([]byte, data.KeyLength)); err != nil {
		t.Fatal(err)
	}
	wd, err := work.OpenDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := wd.SetKey(make([]byte, work.KeyLength)); err != nil {
		t.Fatal(err)
	}
	f := New(s, Options{Chunks: store, Work: wd})
	if _, err := f.Lookup(t.Context(), vfs.RootID, "2.bin"); err != nil {
		t.Fatal(err)
	}
	for id := range uint64(files) {
		openSlow(t, f, unrelated+1+id)
	}
	s.mu.Lock()
	s.calls = 0
	s.mu.Unlock()
	return f, s
}

func openSlow(t *testing.T, f *FS, id uint64) vfs.File {
	t.Helper()
	h, err := f.OpenRead(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// readSlow opens the file and reads all of it, 128 KiB at a time as a kernel
// does, and returns how long that took. It checks that the content is of the
// server's version.
func readSlow(t *testing.T, f *FS, s *slowServer, id uint64) time.Duration {
	t.Helper()
	start := time.Now()
	h := openSlow(t, f, id)
	defer func() {
		if err := h.Close(); err != nil {
			t.Error(err)
		}
	}()
	s.mu.Lock()
	want := slices.Clone(s.files[id])
	s.mu.Unlock()
	p := make([]byte, slowChunk/2)
	for i, n := range want {
		for half := range 2 {
			if _, err := h.ReadAt(t.Context(), p, int64(2*i+half)*slowChunk/2); err != nil && !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
			if half == 0 && !slices.Equal(p, n.bytes()[:len(p)]) {
				t.Fatalf("chunk %d of %d isn't the server's %+v", i, id, n)
			}
		}
	}
	return time.Since(start)
}

// saveElsewhere saves the file on another machine, and pushes that here.
func saveElsewhere(f *FS, s *slowServer, id uint64, changed int) { f.Apply(s.save(id, changed)) }

// TestPrefetchesLeaveRoomForReads checks that bursts of saves elsewhere, of
// files open here, hardly hold up a read of another file just after (#645).
func TestPrefetchesLeaveRoomForReads(t *testing.T) {
	tests := []struct {
		name         string
		files, saves int
		every        time.Duration
	}{
		{"no saves", 0, 0, 0},
		{"1 file", 1, 1, 0},
		{"4 files", 4, 1, 0},
		{"8 files", 8, 1, 0},
		{"20 files", 20, 1, 0},
		{"1 file 10 times, 20 ms apart", 1, 10, 20 * time.Millisecond},
		{"1 file 10 times, 100 ms apart", 1, 10, 100 * time.Millisecond},
		{"1 file 10 times, 1 s apart", 1, 10, time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, s := newSlow(t, tt.files)
				for range tt.saves {
					for id := range uint64(tt.files) {
						saveElsewhere(f, s, unrelated+1+id, slowChunks)
					}
					time.Sleep(tt.every)
				}
				if tt.every == 0 {
					// The prefetches start once their calls are answered.
					time.Sleep(slowCall + time.Millisecond)
				}
				took := readSlow(t, f, s, unrelated)
				time.Sleep(time.Minute) // for the prefetches to end
				calls, fetches := s.count()
				t.Logf("the read took %v; %d GetExtents, %d prefetched, at most %d at once", took, calls-1, fetches-slowChunks, s.most)
				// One save costs a read up to about 750 ms, by how far
				// through a download it finds the prefetch.
				if limit := 760 * time.Millisecond; took > limit {
					t.Errorf("the read took %v, want at most %v", took, limit)
				}
			})
		})
	}
}

// TestPrefetchGoesOnToTheNewestVersion checks that a file saved again while
// its prefetch is under way drops what's waiting of the version replaced, and
// goes on to the newest, within prefetchLimit in all (#645).
func TestPrefetchGoesOnToTheNewestVersion(t *testing.T) {
	const saved = unrelated + 1
	for _, every := range []time.Duration{0, 20 * time.Millisecond, 100 * time.Millisecond} {
		t.Run(every.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, s := newSlow(t, 1)
				for range 10 {
					saveElsewhere(f, s, saved, slowChunks)
					time.Sleep(every)
				}
				f.refreshes.Wait()
				calls, fetches := s.count()
				if s.obsolete != 0 {
					t.Errorf("%d chunks of a replaced version were downloaded after it was replaced", s.obsolete)
				}
				if fetches != slowChunks {
					t.Errorf("%d chunks were downloaded in all, want the %d that prefetchLimit allows", fetches, slowChunks)
				}
				if newest := s.of(saved, 11); newest < slowChunks/4 {
					t.Errorf("%d chunks of the newest version were prefetched", newest)
				}
				if calls > 10 {
					t.Errorf("%d GetExtents for 10 saves", calls)
				}
				readSlow(t, f, s, saved)
			})
		})
	}

	t.Run("with chunks of a version in between", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f, s := newSlow(t, 1)
			saveElsewhere(f, s, saved, slowChunks)
			// Its first 4 chunks are downloading, and the rest wait.
			time.Sleep(slowCall + slowDownload/2)
			saveElsewhere(f, s, saved, 4)
			f.refreshes.Wait()
			// 4 of its chunks, then of the newest version's 4 new ones and
			// 28 from the version in between, as many as prefetchLimit
			// still allows.
			if between, newest := s.of(saved, 2), s.of(saved, 3); between != 4+24 || newest != 4 {
				t.Errorf("%d chunks of the version in between and %d of the newest were prefetched, want 28 and 4", between, newest)
			}
		})
	})
}

// TestPrefetchOnceUntilReopened checks that a file is prefetched at one save
// by another Session, and then not until a program here has opened it again,
// whichever way (#645).
func TestPrefetchOnceUntilReopened(t *testing.T) {
	const saved = unrelated + 1
	path := []string{"3.bin"}
	classic := func(a vfs.Access) func(*testing.T, *FS) {
		return func(t *testing.T, f *FS) {
			if _, _, err := f.Open(t.Context(), vfs.OpenRequest{Path: path, Disposition: vfs.DispositionOpen, Access: a, Share: vfs.ShareAll}); err != nil {
				t.Fatal(err)
			}
		}
	}
	tests := []struct {
		name string
		// between runs between two saves, once the first's prefetch is done.
		between func(*testing.T, *FS)
		again   bool
	}{
		{"not opened", func(*testing.T, *FS) {}, false},
		{"another file opened", func(t *testing.T, f *FS) { openSlow(t, f, unrelated) }, false},
		{"opened to read", func(t *testing.T, f *FS) { openSlow(t, f, saved) }, true},
		{"opened to write", func(t *testing.T, f *FS) {
			if _, err := f.OpenWrite(t.Context(), saved, true); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"opened by path to read", classic(vfs.Access{Read: true}), true},
		{"opened by path to write", classic(vfs.Access{Write: true}), true},
		{"opened by path for its attributes", classic(vfs.Access{}), true},
		{"opened again for a write after its close", func(t *testing.T, f *FS) {
			f.hmu.Lock()
			h := f.handles[saved][0]
			f.hmu.Unlock()
			if err := h.openToSave(t.Context()); err != nil {
				t.Fatal(err)
			}
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, s := newSlow(t, 1)
				saveElsewhere(f, s, saved, 5)
				f.refreshes.Wait()
				if calls, fetches := s.count(); calls != 1 || fetches != 5 {
					t.Fatalf("the first save made %d calls and %d downloads, want 1 and 5", calls, fetches)
				}
				tt.between(t, f)
				calls, fetches := s.count()
				saveElsewhere(f, s, saved, 5)
				f.refreshes.Wait()
				nowCalls, nowFetches := s.count()
				var want [2]int
				if tt.again {
					want = [2]int{1, 5}
				}
				if got := [2]int{nowCalls - calls, nowFetches - fetches}; got != want {
					t.Errorf("the next save made %d calls and downloads, want %d", got, want)
				}
				// Whatever was prefetched, an open reads what's there now.
				saveElsewhere(f, s, saved, 7)
				readSlow(t, f, s, saved)
			})
		})
	}
}

// TestPrefetchOutlivesTheClose checks that closing a file doesn't stop its
// prefetch, which still goes on to a version saved meanwhile.
func TestPrefetchOutlivesTheClose(t *testing.T) {
	const saved = unrelated + 1
	synctest.Test(t, func(t *testing.T) {
		f, s := newSlow(t, 1)
		saveElsewhere(f, s, saved, 5)
		f.hmu.Lock()
		h := f.handles[saved][0]
		f.hmu.Unlock()
		if err := h.Close(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(slowCall + slowDownload/2)
		saveElsewhere(f, s, saved, 6)
		f.refreshes.Wait()
		if got := s.of(saved, 3); got != 6 {
			t.Errorf("%d chunks of the newest version were prefetched, want 6", got)
		}
		_, before := s.count()
		saveElsewhere(f, s, saved, 5)
		f.refreshes.Wait()
		if _, after := s.count(); after != before {
			t.Errorf("a save of the closed file made %d downloads", after-before)
		}
	})
}

// TestPrefetchCarriesOnAfterStoppingShort checks that a prefetch that ends
// with its call failing, or with the file emptied, as Windows does before it
// overwrites one, carries on at the next save, from the content it started
// from and within the same prefetchLimit.
func TestPrefetchCarriesOnAfterStoppingShort(t *testing.T) {
	const saved = unrelated + 1
	// empty empties the file on another machine, whose push has its entry or
	// not, and then has the server hold its chunks again for the next save.
	empty := func(f *FS, s *slowServer, entry bool) {
		s.mu.Lock()
		s.gens[saved]++
		kept := s.files[saved]
		s.files[saved] = []slowName{}
		e := s.entry(saved)
		s.mu.Unlock()
		f.Apply([]*flarefsv1.Change{{Id: saved, Parent: 1, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT, Entry: e}})
		f.refreshes.Wait()
		s.mu.Lock()
		s.files[saved] = kept
		s.mu.Unlock()
	}
	tests := []struct {
		name string
		// short has the prefetch under way, of a version of 32 new chunks,
		// stop. The last 28 come back with the next save.
		short func(f *FS, s *slowServer)
	}{
		{"its call fails", func(f *FS, s *slowServer) {
			s.mu.Lock()
			s.refuse = true
			s.mu.Unlock()
			saveElsewhere(f, s, saved, 0)
		}},
		{"the file is emptied", func(f *FS, s *slowServer) { empty(f, s, true) }},
		{"the file is emptied, and the push doesn't say", func(f *FS, s *slowServer) { empty(f, s, false) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, s := newSlow(t, 1)
				saveElsewhere(f, s, saved, slowChunks)
				time.Sleep(slowCall + slowDownload/2) // 4 are downloading
				tt.short(f, s)
				f.refreshes.Wait()
				if got := s.of(saved, 2); got != 4 {
					t.Fatalf("%d chunks were prefetched before it stopped, want 4", got)
				}
				s.mu.Lock()
				s.refuse = false
				s.mu.Unlock()
				saveElsewhere(f, s, saved, 4)
				f.refreshes.Wait()
				if first, next := s.of(saved, 2), s.of(saved, 4); first != 4+24 || next != 4 {
					t.Errorf("%d chunks of the first version and %d of the next were prefetched, want 28 and 4", first, next)
				}
				_, before := s.count()
				saveElsewhere(f, s, saved, 4)
				f.refreshes.Wait()
				if _, after := s.count(); after != before {
					t.Errorf("a save after that made %d downloads", after-before)
				}
			})
		})
	}
}

// TestPrefetchAfterAnOpenDuringOne checks that opening a file while its
// prefetch is under way counts as opening it again, so the next save is
// prefetched too.
func TestPrefetchAfterAnOpenDuringOne(t *testing.T) {
	const saved = unrelated + 1
	synctest.Test(t, func(t *testing.T) {
		f, s := newSlow(t, 1)
		saveElsewhere(f, s, saved, slowChunks)
		time.Sleep(slowCall + slowDownload/2)
		openSlow(t, f, saved)
		f.refreshes.Wait()
		saveElsewhere(f, s, saved, 5)
		f.refreshes.Wait()
		if got := s.of(saved, 3); got != 5 {
			t.Errorf("%d chunks of the next save were prefetched, want 5", got)
		}
	})
}

// TestPrefetchAfterALatePush checks that a push of a version that a program
// here has opened already, as its own call overtook the push, doesn't stop the
// next save from being prefetched.
func TestPrefetchAfterALatePush(t *testing.T) {
	const saved = unrelated // not open yet
	// byPath opens the file as Windows does, which gets its content only at
	// the first read.
	byPath := func(t *testing.T, f *FS) vfs.Handle {
		t.Helper()
		_, h, err := f.Open(t.Context(), vfs.OpenRequest{Path: []string{"2.bin"}, Disposition: vfs.DispositionOpen, Access: vfs.Access{Read: true}, Share: vfs.ShareAll})
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	read := func(t *testing.T, h vfs.Handle) {
		t.Helper()
		if _, err := h.ReadAt(t.Context(), make([]byte, 1), 0); err != nil {
			t.Error(err)
		}
	}
	tests := []struct {
		name string
		// open opens and reads the version that late is the push of.
		open func(t *testing.T, f *FS, late func())
	}{
		{"after an open", func(t *testing.T, f *FS, late func()) {
			openSlow(t, f, saved)
			late()
		}},
		{"after an open by path was read", func(t *testing.T, f *FS, late func()) {
			read(t, byPath(t, f))
			late()
		}},
		{"during the first read of an open by path", func(t *testing.T, f *FS, late func()) {
			h := byPath(t, f)
			done := make(chan struct{})
			go func() {
				defer close(done)
				read(t, h)
			}()
			time.Sleep(slowCall * 3 / 4) // the answer is on its way
			late()
			<-done
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, s := newSlow(t, 0)
				// Has the root cached, so that opens by path make no call.
				if _, err := f.Resolve(t.Context(), []string{"2.bin"}); err != nil {
					t.Fatal(err)
				}
				late := s.save(saved, slowChunks)
				tt.open(t, f, func() { f.Apply(late) })
				f.refreshes.Wait()
				saveElsewhere(f, s, saved, 5)
				f.refreshes.Wait()
				if got := s.of(saved, 3); got != 5 {
					t.Errorf("%d chunks of the next save were prefetched, want 5", got)
				}
			})
		})
	}
}

// TestPrefetchOnceForConcurrentFirstReads checks that a first read of an open
// by path that loses to another, and so brings the open no newer version,
// doesn't have a second save prefetched.
func TestPrefetchOnceForConcurrentFirstReads(t *testing.T) {
	const saved = unrelated // not open yet
	synctest.Test(t, func(t *testing.T) {
		f, s := newSlow(t, 0)
		_, h, err := f.Open(t.Context(), vfs.OpenRequest{Path: []string{"2.bin"}, Disposition: vfs.DispositionOpen, Access: vfs.Access{Read: true}, Share: vfs.ShareAll})
		if err != nil {
			t.Fatal(err)
		}
		var reads sync.WaitGroup
		read := func() {
			reads.Go(func() {
				if _, err := h.ReadAt(t.Context(), make([]byte, 1), 0); err != nil {
					t.Error(err)
				}
			})
		}
		late := s.save(saved, slowChunks)
		read() // answered at 51 ms, with the version saved
		time.Sleep(30 * time.Millisecond)
		// The push has the second read ask again, answered at 81 ms.
		f.Apply(late)
		read()
		time.Sleep(30 * time.Millisecond)
		// Between the two answers: the first read has settled the version.
		saveElsewhere(f, s, saved, 5)
		reads.Wait()
		f.refreshes.Wait()
		calls, fetches := s.count()
		saveElsewhere(f, s, saved, 5)
		f.refreshes.Wait()
		if nowCalls, nowFetches := s.count(); nowCalls != calls || nowFetches != fetches {
			t.Errorf("a second save made %d calls and %d downloads", nowCalls-calls, nowFetches-fetches)
		}
	})
}
