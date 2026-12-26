package data

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
)

// chunkDesk is a Fetcher whose downloads end when the test says. Until hold
// is called, it answers each at once.
type chunkDesk struct {
	mu      sync.Mutex
	chunks  map[[32]byte][]byte
	holding bool
	// running holds the downloads under way.
	running []*deskFetch
}

// deskFetch is one download under way.
type deskFetch struct {
	hash [32]byte
	end  chan error
}

func (d *chunkDesk) Fetch(ctx context.Context, hash [32]byte) ([]byte, error) {
	d.mu.Lock()
	b, holding := d.chunks[hash], d.holding
	if !holding {
		d.mu.Unlock()
		return slices.Clone(b), nil
	}
	f := &deskFetch{hash: hash, end: make(chan error, 1)}
	d.running = append(d.running, f)
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.running = slices.DeleteFunc(d.running, func(r *deskFetch) bool { return r == f })
	}()
	select {
	case err := <-f.end:
		return slices.Clone(b), err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (d *chunkDesk) hold() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.holding = true
}

// of returns which of c's chunks are downloading, in the file's order: those
// that start together reach the Fetcher in any order.
func (d *chunkDesk) of(c Content) []int {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []int
	for _, f := range d.running {
		if i := slices.IndexFunc(c.Extents, func(e Extent) bool { return e.Hash == f.hash }); i >= 0 {
			out = append(out, i)
		}
	}
	slices.Sort(out)
	return out
}

// finish ends the download of c's chunk i, with err, and returns once
// whatever that lets start has started.
func (d *chunkDesk) finish(t *testing.T, c Content, i int, err error) {
	t.Helper()
	d.mu.Lock()
	at := slices.IndexFunc(d.running, func(f *deskFetch) bool { return f.hash == c.Extents[i].Hash })
	if at < 0 {
		d.mu.Unlock()
		t.Fatalf("chunk %d isn't downloading", i)
	}
	d.running[at].end <- err
	d.mu.Unlock()
	synctest.Wait()
}

// finishFirst ends the first n downloads of c, in the file's order, one at a
// time.
func (d *chunkDesk) finishFirst(t *testing.T, c Content, n int) {
	t.Helper()
	for range n {
		running := d.of(c)
		if len(running) == 0 {
			t.Fatal("nothing is downloading")
		}
		d.finish(t, c, running[0], nil)
	}
}

// add makes a file of count chunks, 256 KiB each, unlike any other file's.
func (d *chunkDesk) add(id uint64, count int) Content {
	const size = 256 << 10
	d.mu.Lock()
	defer d.mu.Unlock()
	c := Content{ID: id}
	for i := range count {
		b := make([]byte, size)
		binary.BigEndian.PutUint32(b, uint32(id)<<16+uint32(i))
		hash := sha256.Sum256(b)
		d.chunks[hash] = b
		c.place(hash, size)
	}
	return c
}

func openDesk(t *testing.T) (*Store, *chunkDesk) {
	t.Helper()
	d := &chunkDesk{chunks: map[[32]byte][]byte{}}
	s := openStore(t, t.TempDir(), 1<<30, d)
	t.Cleanup(s.Close)
	return s, d
}

// readChunks reads the file's chunks from first to last whole, in order.
func readChunks(t *testing.T, f *File, first, last int) {
	t.Helper()
	for i := first; i <= last; i++ {
		e := f.content.Extents[i]
		if _, err := f.ReadAt(t.Context(), make([]byte, e.Length), e.Offset); err != nil {
			t.Fatal(err)
		}
	}
}

// startRead reads the first byte of c's chunk i through a File of its own,
// and returns once the read is waiting or done.
func startRead(ctx context.Context, s *Store, c Content, i int) (done <-chan error) {
	ch := make(chan error, 1)
	f := NewExactFile(s, c)
	go func() {
		_, err := f.ReadAt(ctx, make([]byte, 1), c.Extents[i].Offset)
		ch <- err
	}()
	synctest.Wait()
	return ch
}

// startLarge opens a file of 40 MiB with the given ID, reads its first 8 MiB,
// and then, with downloads held, reads on through what readahead fetched. It
// leaves readahead with 16 chunks downloading and 16 more waiting.
func startLarge(t *testing.T, s *Store, d *chunkDesk, id uint64) *File {
	t.Helper()
	large := NewFile(s, d.add(id, 160))
	readChunks(t, large, 0, 31)
	s.background.Wait()
	d.hold()
	readChunks(t, large, 32, 63)
	synctest.Wait()
	if got := d.of(large.content); len(got) != 16 {
		t.Fatalf("readahead has %d chunks downloading, want 16", len(got))
	}
	return large
}

// wantRunning checks how many of c's chunks are downloading.
func wantRunning(t *testing.T, d *chunkDesk, c Content, want int, when string) {
	t.Helper()
	synctest.Wait()
	if got := len(d.of(c)); got != want {
		t.Errorf("%s: %d of the file's chunks are downloading, want %d", when, got, want)
	}
}

// TestReadaheadGivesWay checks that a large file's readahead drops from 16
// downloads at once to 6 while a read of another file waits on a download,
// without stopping any, and goes back to 16 by itself 1 second after (#671).
func TestReadaheadGivesWay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, d := openDesk(t)
		large := startLarge(t, s, d, 1).content
		small := d.add(2, 1)
		read := startRead(t.Context(), s, small, 0)
		wantRunning(t, d, large, 16, "as the small read starts")
		for left := 15; left >= 6; left-- {
			d.finishFirst(t, large, 1)
			wantRunning(t, d, large, left, "while the small read waits")
		}
		d.finishFirst(t, large, 2)
		wantRunning(t, d, large, 6, "once fewer than 6 were left")

		d.finish(t, small, 0, nil)
		if err := <-read; err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second - time.Nanosecond)
		wantRunning(t, d, large, 6, "just under 1 second after the read")
		time.Sleep(time.Nanosecond)
		wantRunning(t, d, large, 16, "1 second after the read")
	})
}

// TestReadaheadGivesWayOnlyToOtherFiles checks which reads hold a large file's
// readahead to 6 downloads.
func TestReadaheadGivesWayOnlyToOtherFiles(t *testing.T) {
	tests := []struct {
		name string
		// id is the large file's.
		id uint64
		// start begins the reads.
		start func(t *testing.T, s *Store, d *chunkDesk, large *File)
		// want is how many of the large file's chunks are downloading once
		// 11 of the first 16 have finished.
		want int
	}{
		{"no read", 1, func(*testing.T, *Store, *chunkDesk, *File) {}, 16},
		{"a read of another file", 1, func(t *testing.T, s *Store, d *chunkDesk, _ *File) {
			startRead(t.Context(), s, d.add(2, 1), 0)
		}, 6},
		{"a read of a file, with neither's ID known", 0, func(t *testing.T, s *Store, d *chunkDesk, _ *File) {
			c := d.add(2, 1)
			c.ID = 0
			startRead(t.Context(), s, c, 0)
		}, 6},
		{"a read that names no file", 1, func(t *testing.T, s *Store, d *chunkDesk, _ *File) {
			e := d.add(2, 1).Extents[0]
			go func() { _, _ = s.ReadAt(t.Context(), e, make([]byte, 1), 0) }()
		}, 6},
		{"a chunk wanted, that no read waits for yet", 1, func(t *testing.T, s *Store, d *chunkDesk, _ *File) {
			s.Want(t.Context(), d.add(2, 1).Extents[0])
		}, 16},
		// Reads of a chunk readahead is downloading, one it has queued, and
		// one past its window. The last two download beside readahead's 16.
		{"reads of the large file through other opens", 1, func(t *testing.T, s *Store, _ *chunkDesk, large *File) {
			for _, i := range []int{79, 95, 159} {
				startRead(t.Context(), s, large.content, i)
			}
		}, 18},
		{"reads of the large file at once, its ID not known", 0, func(t *testing.T, _ *Store, _ *chunkDesk, large *File) {
			for _, i := range []int{79, 95} {
				go func() { _, _ = large.ReadAt(t.Context(), make([]byte, 1), large.content.Extents[i].Offset) }()
			}
		}, 17},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, d := openDesk(t)
				large := startLarge(t, s, d, tt.id)
				tt.start(t, s, d, large)
				synctest.Wait()
				d.finishFirst(t, large.content, 11)
				wantRunning(t, d, large.content, tt.want, "after 11 finished")
			})
		})
	}
}

// TestReadaheadGivesWayToNoCachedRead checks that a read of a chunk on disk
// doesn't hold readahead back, even one the Store has yet to check.
func TestReadaheadGivesWayToNoCachedRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &chunkDesk{chunks: map[[32]byte][]byte{}}
		dir := t.TempDir()
		small := d.add(2, 1)
		before := openStore(t, dir, 1<<30, d)
		readChunks(t, NewFile(before, small), 0, 0)
		before.Close()

		s := openStore(t, dir, 1<<30, d)
		t.Cleanup(s.Close)
		large := startLarge(t, s, d, 1).content
		// The first read checks the chunk, and the second finds it checked.
		for range 2 {
			if err := <-startRead(t.Context(), s, small, 0); err != nil {
				t.Fatal(err)
			}
		}
		d.finishFirst(t, large, 11)
		wantRunning(t, d, large, 16, "after reads from the cache")
	})
}

// TestReadaheadGivesWayUntilTheLastReadEnds checks that two reads waiting on
// one chunk are counted apart, and that a read which gives up or fails holds
// readahead back no longer than one that ends well.
func TestReadaheadGivesWayUntilTheLastReadEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, d := openDesk(t)
		large := startLarge(t, s, d, 1).content
		small := d.add(2, 1)
		ctx, giveUp := context.WithCancel(t.Context())
		first, second := startRead(ctx, s, small, 0), startRead(t.Context(), s, small, 0)
		d.finishFirst(t, large, 11)
		wantRunning(t, d, large, 6, "while two reads wait")

		giveUp()
		if err := <-first; !errors.Is(err, context.Canceled) {
			t.Fatalf("the read given up on: %v", err)
		}
		time.Sleep(time.Hour)
		wantRunning(t, d, large, 6, "while the second still waits")

		failed := errors.New("no network")
		d.finish(t, small, 0, failed)
		if err := <-second; !errors.Is(err, failed) {
			t.Fatalf("the read that fails: %v", err)
		}
		time.Sleep(time.Second - time.Nanosecond)
		wantRunning(t, d, large, 6, "just under 1 second after the last")
		time.Sleep(time.Nanosecond)
		wantRunning(t, d, large, 16, "1 second after the last")
	})
}

// TestReadaheadGivesWayToNoReadAlreadyCancelled checks that a read whose
// context has ended doesn't hold readahead back, though its chunk is
// downloading. It takes many such reads, as Go picks at random between a
// download under way and a context that has ended.
func TestReadaheadGivesWayToNoReadAlreadyCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, d := openDesk(t)
		large := startLarge(t, s, d, 1).content
		small := d.add(2, 1)
		s.Want(t.Context(), small.Extents[0])
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		for range 50 {
			if err := <-startRead(ctx, s, small, 0); !errors.Is(err, context.Canceled) {
				t.Fatalf("a cancelled read: %v", err)
			}
		}
		d.finishFirst(t, large, 11)
		wantRunning(t, d, large, 16, "after cancelled reads")
	})
}

// TestLargeFileGivesWayAfter8MiBInARow checks when a file's readahead begins
// to give way: once 8 MiB of it has been read in a row.
func TestLargeFileGivesWayAfter8MiBInARow(t *testing.T) {
	tests := []struct {
		name string
		// reads are chunks of 256 KiB, read whole in order.
		reads []int
		large bool
	}{
		{"a chunk short of 8 MiB", chunksFrom(0, 30), false},
		{"8 MiB", chunksFrom(0, 31), true},
		{"8 MiB, out of order", slices.Concat([]int{1, 0, 3, 2}, chunksFrom(4, 31)), true},
		{"the same 2 MiB, 5 times", slices.Repeat(chunksFrom(0, 7), 5), false},
		{"a skip past most of 8 MiB, within the window", append(chunksFrom(0, 5), 36), false},
		{"a skip made up for by reading bytes again", slices.Concat(chunksFrom(0, 15), []int{31}, chunksFrom(0, 14)), false},
		{"a skip read later, but for a chunk", slices.Concat(chunksFrom(0, 15), []int{31}, chunksFrom(16, 29)), false},
		{"a skip read later", slices.Concat(chunksFrom(0, 15), []int{31}, chunksFrom(20, 30), chunksFrom(16, 19)), true},
		{"a jump after 8 MiB", slices.Concat(chunksFrom(0, 31), chunksFrom(200, 229)), false},
		{"8 MiB after a jump", slices.Concat(chunksFrom(0, 31), chunksFrom(200, 232)), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, d := openDesk(t)
			f := NewFile(s, d.add(1, 400))
			for _, i := range tt.reads {
				readChunks(t, f, i, i)
			}
			if got := f.large.Load(); got != tt.large {
				t.Errorf("the file is large: %v, want %v", got, tt.large)
			}
		})
	}
}

// TestSmallerFileGivesNoWay checks that a file with less than 8 MiB read in a
// row keeps readahead's 16 downloads while a read of another file waits.
func TestSmallerFileGivesNoWay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, d := openDesk(t)
		c := d.add(1, 160)
		f := NewFile(s, c)
		readChunks(t, f, 0, 7)
		s.background.Wait()
		d.hold()
		// Through chunks already here, to 7.75 MiB.
		readChunks(t, f, 8, 30)
		startRead(t.Context(), s, d.add(2, 1), 0)
		wantRunning(t, d, c, 16, "beside another file's read")
		d.finishFirst(t, c, 5)
		wantRunning(t, d, c, 16, "after 5 finished")
	})
}

// TestReadaheadGivesWayAsTheFileGrowsLarge checks that the chunks a file has
// queued give way from when it becomes large, and stop when it's no longer
// read in a row.
func TestReadaheadGivesWayAsTheFileGrowsLarge(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, d := openDesk(t)
		c := d.add(1, 160)
		f := NewFile(s, c)
		readChunks(t, f, 0, 7)
		s.background.Wait()
		d.hold()
		readChunks(t, f, 8, 30)
		startRead(t.Context(), s, d.add(2, 1), 0)
		wantRunning(t, d, c, 16, "before 8 MiB")

		readChunks(t, f, 31, 31)
		d.finishFirst(t, c, 11)
		wantRunning(t, d, c, 6, "at 8 MiB")

		// A read far ahead, which waits on its own chunk beside readahead's.
		go func() { _, _ = f.ReadAt(t.Context(), make([]byte, 1), c.Extents[159].Offset) }()
		synctest.Wait()
		if got := d.of(c); len(got) <= 7 {
			t.Errorf("%d chunks are downloading after a jump, want every one queued", len(got))
		}
	})
}

// TestReadaheadGateOrder checks that chunks start in the order they were asked
// for, but that one held to the lower limit doesn't hold up one that isn't,
// and that a prefetch for no file gives way.
func TestReadaheadGateOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, d := openDesk(t)
		large := startLarge(t, s, d, 1).content
		if got, want := d.of(large), chunksFrom(64, 79); !slices.Equal(got, want) {
			t.Fatalf("readahead started chunks %v, want %v", got, want)
		}
		// Behind the large file's 16 in the queue: a push's prefetch, then a
		// small file's readahead.
		pushed, other := d.add(3, 1), d.add(4, 8)
		s.Prefetch(t.Context(), pushed.Extents[0])
		f := NewFile(s, other)
		f.readahead(t.Context(), spans(other, 0, 1))
		startRead(t.Context(), s, d.add(2, 1), 0)

		d.finishFirst(t, large, 1)
		wantRunning(t, d, large, 15, "with a place free")
		wantRunning(t, d, other, 1, "with a place free")
		if got := d.of(other); !slices.Equal(got, []int{1}) {
			t.Errorf("the small file's chunks %v started, want the first asked for, 1", got)
		}
		wantRunning(t, d, pushed, 0, "with a place free")
		d.finishFirst(t, large, 1)
		wantRunning(t, d, other, 2, "with another place free")

		// The large file's next chunk was asked for before the prefetch.
		d.finishFirst(t, large, 9)
		wantRunning(t, d, large, 5, "at 7 running")
		d.finish(t, other, 1, nil)
		d.finish(t, other, 2, nil)
		if got := d.of(large); !slices.Equal(got, chunksFrom(75, 80)) {
			t.Errorf("the large file's chunks %v are downloading, want 75 to 80", got)
		}
		wantRunning(t, d, pushed, 0, "behind the large file's")
	})
}

// TestCloseWithReadaheadWaiting checks that Close returns at once with chunks
// queued at both limits. synctest fails the test if a goroutine is left.
func TestCloseWithReadaheadWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, d := openDesk(t)
		large := startLarge(t, s, d, 1).content
		small := d.add(2, 1)
		read := startRead(t.Context(), s, small, 0)
		d.finishFirst(t, large, 11)
		d.finish(t, small, 0, nil)
		if err := <-read; err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		s.Close()
		if took := time.Since(start); took != 0 {
			t.Errorf("Close took %v", took)
		}
		if s.ahead.recheck != nil || s.ahead.taken != 0 || len(s.ahead.queue) != 0 {
			t.Errorf("after Close: %d places taken, %d queued, and a timer set: %v", s.ahead.taken, len(s.ahead.queue), s.ahead.recheck != nil)
		}
	})
}

// TestExtentCacheNamesTheFile checks that the Content a file's opens share
// carries its ID, whether it came from the server or from a Commit here.
func TestExtentCacheNamesTheFile(t *testing.T) {
	x := NewExtentCache(&fakeCaller{results: map[uint64]*flarefsv1.GetExtentsResult{7: {Generation: 1}}}, nil)
	got, err := x.Get(t.Context(), 7)
	if err != nil {
		t.Fatal(err)
	}
	x.Put(8, Content{Generation: 1})
	put, _ := x.Peek(8)
	if got.ID != 7 || put.ID != 8 {
		t.Errorf("the IDs are %d and %d, want 7 and 8", got.ID, put.ID)
	}
}
