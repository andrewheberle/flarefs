package data

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
)

// fakeFetcher serves chunks from memory and counts fetches.
type fakeFetcher struct {
	mu      sync.Mutex
	chunks  map[[32]byte][]byte
	fetches map[[32]byte]int
	// gate, if set, holds every fetch until it's closed.
	gate     chan struct{}
	inFlight atomic.Int32
	maxSeen  atomic.Int32
}

func newFakeFetcher(chunks ...[]byte) *fakeFetcher {
	f := &fakeFetcher{chunks: map[[32]byte][]byte{}, fetches: map[[32]byte]int{}}
	for _, c := range chunks {
		f.chunks[sha256.Sum256(c)] = c
	}
	return f
}

func (f *fakeFetcher) Fetch(ctx context.Context, hash [32]byte) ([]byte, error) {
	n := f.inFlight.Add(1)
	defer f.inFlight.Add(-1)
	for {
		m := f.maxSeen.Load()
		if n <= m || f.maxSeen.CompareAndSwap(m, n) {
			break
		}
	}
	if f.gate != nil {
		select {
		case <-f.gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fetches[hash]++
	b, ok := f.chunks[hash]
	if !ok {
		return nil, ErrNoChunk
	}
	return slices.Clone(b), nil
}

func (f *fakeFetcher) count(hash [32]byte) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fetches[hash]
}

func (f *fakeFetcher) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.fetches {
		n += c
	}
	return n
}

// contentOf splits b into chunks of the given lengths.
func contentOf(b []byte, lengths ...int) (Content, [][]byte) {
	var c Content
	var chunks [][]byte
	for _, n := range lengths {
		chunk := b[c.Size : c.Size+int64(n)]
		chunks = append(chunks, chunk)
		c.Extents = append(c.Extents, Extent{Hash: sha256.Sum256(chunk), Offset: c.Size, Length: uint32(n)})
		c.Size += int64(n)
	}
	return c, chunks
}

func pattern(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*7 + i/251)
	}
	return b
}

func TestSpans(t *testing.T) {
	three, _ := contentOf(pattern(30), 10, 10, 10)
	tests := []struct {
		name    string
		content Content
		off     int64
		n       int
		want    []span
	}{
		{"zero-length file", Content{}, 0, 4096, nil},
		{"read at EOF", three, 30, 10, nil},
		{"read past EOF", three, 99, 10, nil},
		{"empty read", three, 5, 0, nil},
		{"negative offset", three, -1, 10, nil},
		{"within one chunk", three, 2, 5, []span{{0, 2, 7}}},
		{"a whole chunk", three, 10, 10, []span{{1, 0, 10}}},
		{"spanning two chunks", three, 8, 4, []span{{0, 8, 10}, {1, 0, 2}}},
		{"spanning all chunks", three, 5, 20, []span{{0, 5, 10}, {1, 0, 10}, {2, 0, 5}}},
		{"cut at EOF", three, 25, 100, []span{{2, 5, 10}}},
		{"last byte", three, 29, 1, []span{{2, 9, 10}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := spans(tt.content, tt.off, tt.n); !slices.Equal(got, tt.want) {
				t.Errorf("spans(%d, %d) = %v, want %v", tt.off, tt.n, got, tt.want)
			}
		})
	}
}

func TestNewContent(t *testing.T) {
	h := sha256.Sum256([]byte("x"))
	ext := func(hash []byte, n uint32) *flarefsv1.Extent { return &flarefsv1.Extent{Sha256: hash, Length: n} }
	tests := []struct {
		name    string
		result  *flarefsv1.GetExtentsResult
		wantErr string
		want    []int64
	}{
		{"empty file", &flarefsv1.GetExtentsResult{Generation: 1}, "", nil},
		{"offsets", &flarefsv1.GetExtentsResult{Size: 7, Extents: []*flarefsv1.Extent{ext(h[:], 3), ext(h[:], 4)}}, "", []int64{0, 3}},
		{"short hash", &flarefsv1.GetExtentsResult{Size: 3, Extents: []*flarefsv1.Extent{ext(h[:31], 3)}}, "31-byte hash", nil},
		{"empty extent", &flarefsv1.GetExtentsResult{Extents: []*flarefsv1.Extent{ext(h[:], 0)}}, "0 bytes long", nil},
		{"huge extent", &flarefsv1.GetExtentsResult{Size: MaxChunkLength + 1, Extents: []*flarefsv1.Extent{ext(h[:], MaxChunkLength+1)}}, "bytes long", nil},
		{"size mismatch", &flarefsv1.GetExtentsResult{Size: 4, Extents: []*flarefsv1.Extent{ext(h[:], 3)}}, "not the size 4", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := newContent(tt.result)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var offs []int64
			for _, e := range c.Extents {
				offs = append(offs, e.Offset)
			}
			if !slices.Equal(offs, tt.want) || c.Size != int64(tt.result.GetSize()) {
				t.Errorf("got offsets %v size %d", offs, c.Size)
			}
		})
	}
}

// fakeCaller answers GetExtents from a map, counting calls.
type fakeCaller struct {
	mu      sync.Mutex
	results map[uint64]*flarefsv1.GetExtentsResult
	// deltas answer a call since a Generation, in place of results.
	deltas map[uint64]*flarefsv1.GetExtentsResult
	calls  int
	// since lists the Generation each call asked for changes since.
	since []uint64
	// during, if set, runs while a call since a Generation waits.
	during func()
}

func (f *fakeCaller) Call(_ context.Context, msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	since := msg.GetGetExtents().GetSinceGeneration()
	f.since = append(f.since, since)
	if since != 0 && f.during != nil {
		f.during()
	}
	r, ok := f.results[msg.GetGetExtents().GetId()]
	if d := f.deltas[msg.GetGetExtents().GetId()]; since != 0 && d != nil {
		r, ok = d, true
	}
	if !ok {
		return nil, errors.New("no such file")
	}
	return &flarefsv1.Reply{Result: &flarefsv1.Reply_GetExtents{GetExtents: r}}, nil
}

func TestExtentCache(t *testing.T) {
	h := sha256.Sum256([]byte("abc"))
	result := func(gen uint64) *flarefsv1.GetExtentsResult {
		return &flarefsv1.GetExtentsResult{Generation: gen, Size: 3, Extents: []*flarefsv1.Extent{{Sha256: h[:], Length: 3}}}
	}
	change := func(id uint64, kind flarefsv1.ChangeKind) []*flarefsv1.Change {
		return []*flarefsv1.Change{{Id: id, Kind: kind}}
	}
	contentAt := func(id, gen uint64) []*flarefsv1.Change {
		return []*flarefsv1.Change{{Id: id, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT, Entry: &flarefsv1.Entry{Id: id, Generation: gen}}}
	}
	tests := []struct {
		name      string
		between   func(x *ExtentCache)
		wantCalls int
	}{
		{"cached", func(*ExtentCache) {}, 1},
		{"content changed", func(x *ExtentCache) { x.Apply(change(7, flarefsv1.ChangeKind_CHANGE_KIND_CONTENT)) }, 2},
		{"content changed to a newer Generation", func(x *ExtentCache) { x.Apply(contentAt(7, 2)) }, 2},
		{"content changed to the Generation held", func(x *ExtentCache) { x.Apply(contentAt(7, 1)) }, 1},
		{"unlinked", func(x *ExtentCache) { x.Apply(change(7, flarefsv1.ChangeKind_CHANGE_KIND_UNLINKED)) }, 2},
		{"another file changed", func(x *ExtentCache) { x.Apply(change(8, flarefsv1.ChangeKind_CHANGE_KIND_CONTENT)) }, 1},
		{"renamed", func(x *ExtentCache) { x.Apply(change(7, flarefsv1.ChangeKind_CHANGE_KIND_RENAMED_TO)) }, 1},
		{"info changed", func(x *ExtentCache) { x.Apply(change(7, flarefsv1.ChangeKind_CHANGE_KIND_INFO)) }, 1},
		{"reconnected", func(x *ExtentCache) { x.Reset() }, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeCaller{results: map[uint64]*flarefsv1.GetExtentsResult{7: result(1)}}
			x := NewExtentCache(f, nil)
			if _, ok := x.Peek(7); ok {
				t.Error("Peek found extents before any Get")
			}
			if _, err := x.Get(t.Context(), 7); err != nil {
				t.Fatal(err)
			}
			tt.between(x)
			// Peek makes no call, and sees what Get would answer from the
			// cache.
			if _, ok := x.Peek(7); ok != (tt.wantCalls == 1) {
				t.Errorf("Peek found extents %v, want %v", ok, tt.wantCalls == 1)
			}
			f.results[7] = result(2)
			c, err := x.Get(t.Context(), 7)
			if err != nil {
				t.Fatal(err)
			}
			if f.calls != tt.wantCalls {
				t.Errorf("%d calls, want %d", f.calls, tt.wantCalls)
			}
			if want := uint64(tt.wantCalls); c.Generation != want {
				t.Errorf("generation %d, want %d", c.Generation, want)
			}
		})
	}
}

// TestExtentCacheAsksForWhatChanged checks that, once a push says a file
// changed, the cache asks only for what did, and makes the content of that
// and what it holds.
func TestExtentCacheAsksForWhatChanged(t *testing.T) {
	ext := func(name byte, length uint32) *flarefsv1.Extent {
		return &flarefsv1.Extent{Sha256: bytes.Repeat([]byte{name}, 32), Length: length}
	}
	const id = 7
	first := &flarefsv1.GetExtentsResult{Generation: 1, Size: 10, Extents: []*flarefsv1.Extent{ext('a', 1), ext('b', 2), ext('c', 3), ext('d', 4)}}
	// What the server holds whole, which differs from what the deltas make,
	// to tell which was used.
	whole := &flarefsv1.GetExtentsResult{Generation: 2, Size: 9, Extents: []*flarefsv1.Extent{ext('w', 9)}}
	delta := func(size uint64, extents uint32, splices ...*flarefsv1.Splice) *flarefsv1.GetExtentsResult {
		return &flarefsv1.GetExtentsResult{Generation: 2, Size: size, Delta: &flarefsv1.Delta{Splices: splices, Extents: extents}}
	}
	splice := func(at, remove uint32, insert ...*flarefsv1.Extent) *flarefsv1.Splice {
		return &flarefsv1.Splice{At: at, Remove: remove, Insert: insert}
	}
	tests := []struct {
		name  string
		delta *flarefsv1.GetExtentsResult
		// want names the extents, and calls says since what each call asked.
		want  string
		calls []uint64
	}{
		{"one replaced", delta(13, 4, splice(1, 1, ext('x', 5))), "axcd", []uint64{0, 1}},
		{"two changes", delta(14, 5, splice(0, 1), splice(2, 1, ext('x', 3), ext('y', 4)), splice(4, 0, ext('z', 1))), "bxydz", []uint64{0, 1}},
		{"nothing changed", delta(10, 4), "abcd", []uint64{0, 1}},
		{"an older server's whole list", nil, "w", []uint64{0, 1}},
		{"a splice past the end", delta(10, 4, splice(4, 1, ext('x', 1))), "w", []uint64{0, 1, 0}},
		{"a splice whose end overflows", delta(10, 4, splice(1, 0xffffffff)), "w", []uint64{0, 1, 0}},
		{"splices that overlap", delta(9, 3, splice(1, 2, ext('x', 4)), splice(2, 1, ext('y', 1))), "w", []uint64{0, 1, 0}},
		{"another extent count", delta(13, 5, splice(1, 1, ext('x', 5))), "w", []uint64{0, 1, 0}},
		{"another size", delta(12, 4, splice(1, 1, ext('x', 5))), "w", []uint64{0, 1, 0}},
		{"a bad extent", delta(8, 4, splice(1, 1, ext('x', 0))), "w", []uint64{0, 1, 0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeCaller{results: map[uint64]*flarefsv1.GetExtentsResult{id: first}, deltas: map[uint64]*flarefsv1.GetExtentsResult{id: tt.delta}}
			x := NewExtentCache(f, nil)
			held, err := x.Get(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			before := slices.Clone(held.Extents)
			x.Apply([]*flarefsv1.Change{{Id: id, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT}})
			f.results[id] = whole
			c, err := x.Get(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			var got string
			var off int64
			for _, e := range c.Extents {
				got += string(e.Hash[:1])
				if e.Offset != off {
					t.Errorf("extent %q starts at %d, want %d", e.Hash[:1], e.Offset, off)
				}
				off += int64(e.Length)
			}
			if got != tt.want || c.Generation != 2 || c.Size != off {
				t.Errorf("extents %q at Generation %d, %d bytes, want %q at 2, %d bytes", got, c.Generation, c.Size, tt.want, off)
			}
			if !slices.Equal(f.since, tt.calls) {
				t.Errorf("calls since %v, want %v", f.since, tt.calls)
			}
			if !slices.Equal(held.Extents, before) {
				t.Error("the content held before, which an open file reads, was changed")
			}
			// It's cached now, as current.
			if p, ok := x.Peek(id); !ok || p.Generation != 2 {
				t.Errorf("Peek found Generation %d (%v), want 2", p.Generation, ok)
			}
		})
	}
}

// TestExtentCacheCountSizesNoMemory checks that how many extents a server says
// a change makes isn't enough to take memory for them.
func TestExtentCacheCountSizesNoMemory(t *testing.T) {
	const id = 7
	list := &flarefsv1.GetExtentsResult{Generation: 1, Size: 1, Extents: []*flarefsv1.Extent{{Sha256: make([]byte, 32), Length: 1}}}
	f := &fakeCaller{
		results: map[uint64]*flarefsv1.GetExtentsResult{id: list},
		// 200 MB of extents, in a message of a few bytes.
		deltas: map[uint64]*flarefsv1.GetExtentsResult{id: {Generation: 2, Size: 1, Delta: &flarefsv1.Delta{Extents: 4 << 20}}},
	}
	x := NewExtentCache(f, nil)
	if _, err := x.Get(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	x.Apply([]*flarefsv1.Change{{Id: id, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT}})
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	c, err := x.Get(t.Context(), id)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Extents) != 1 || !slices.Equal(f.since, []uint64{0, 1, 0}) {
		t.Errorf("got %d extents after calls since %v, want the whole list asked for again", len(c.Extents), f.since)
	}
	if took := after.TotalAlloc - before.TotalAlloc; took > 1<<20 {
		t.Errorf("it took %d bytes", took)
	}
}

// TestExtentCacheOpened checks what becomes of the extents that come with a
// file's Open (#512): they save the call for them, whole or as what changed
// since those held, unless they're changes to something else.
func TestExtentCacheOpened(t *testing.T) {
	const id, other = 7, 8
	ext := func(name byte, length uint32) *flarefsv1.Extent {
		return &flarefsv1.Extent{Sha256: bytes.Repeat([]byte{name}, 32), Length: length}
	}
	first := &flarefsv1.GetExtentsResult{Generation: 1, Size: 3, Extents: []*flarefsv1.Extent{ext('a', 1), ext('b', 2)}}
	// What GetExtents gives by the time of the Open.
	asked := &flarefsv1.GetExtentsResult{Generation: 2, Size: 9, Extents: []*flarefsv1.Extent{ext('w', 9)}}
	whole := &flarefsv1.GetExtentsResult{Generation: 2, Size: 7, Extents: []*flarefsv1.Extent{ext('p', 7)}}
	delta := &flarefsv1.GetExtentsResult{Generation: 2, Size: 6, Delta: &flarefsv1.Delta{Extents: 2, Splices: []*flarefsv1.Splice{{At: 1, Remove: 1, Insert: []*flarefsv1.Extent{ext('x', 5)}}}}}
	misfit := &flarefsv1.GetExtentsResult{Generation: 2, Size: 6, Delta: &flarefsv1.Delta{Extents: 9}}
	stale := func(x *ExtentCache) {
		x.Apply([]*flarefsv1.Change{{Id: id, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT}})
	}
	tests := []struct {
		name string
		// held is whether the cache has first as the file is opened.
		held bool
		// before runs before the Open is sent, and during before its reply.
		before, during func(*ExtentCache)
		// opened is the file the Open finds.
		opened uint64
		reply  *flarefsv1.GetExtentsResult
		// since is what the Open asks for changes since, want the extents a
		// read then gets, and calls how many calls that makes.
		since uint64
		want  string
		calls int
	}{
		{name: "the whole list, with none held", opened: id, reply: whole, want: "p"},
		{name: "what changed since a stale list", held: true, before: stale, opened: id, reply: delta, since: 1, want: "ax"},
		{name: "what changed, the push of it still to come", held: true, opened: id, reply: delta, since: 1, want: "ax"},
		{name: "the whole list, as the changes are no smaller", held: true, before: stale, opened: id, reply: whole, since: 1, want: "p"},
		{name: "changes to another file, which has the path now", held: true, opened: other, reply: delta, since: 1, want: "w", calls: 1},
		{name: "the whole list of another file", held: true, opened: other, reply: whole, since: 1, want: "p"},
		{name: "changes after a Reset", held: true, during: (*ExtentCache).Reset, opened: id, reply: delta, since: 1, want: "w", calls: 1},
		{name: "changes that don't fit", held: true, before: stale, opened: id, reply: misfit, since: 1, want: "w", calls: 1},
		{name: "changes nobody asked for", opened: id, reply: delta, want: "w", calls: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeCaller{results: map[uint64]*flarefsv1.GetExtentsResult{id: first}}
			x := NewExtentCache(f, nil)
			if tt.held {
				if _, err := x.Get(t.Context(), id); err != nil {
					t.Fatal(err)
				}
			}
			f.results = map[uint64]*flarefsv1.GetExtentsResult{id: asked, other: asked}
			f.calls = 0
			if tt.before != nil {
				tt.before(x)
			}
			from := x.Opening(id)
			if from.Since() != tt.since {
				t.Errorf("the Open asks for changes since %d, want %d", from.Since(), tt.since)
			}
			if tt.during != nil {
				tt.during(x)
			}
			x.Opened(tt.opened, from, tt.reply)
			c, err := x.Get(t.Context(), tt.opened)
			if err != nil {
				t.Fatal(err)
			}
			var got string
			for _, e := range c.Extents {
				got += string(e.Hash[:1])
			}
			if got != tt.want || c.Generation != 2 || c.ID != tt.opened {
				t.Errorf("read extents %q of file %d at Generation %d, want %q of %d at 2", got, c.ID, c.Generation, tt.want, tt.opened)
			}
			if f.calls != tt.calls {
				t.Errorf("the read made %d calls, want %d", f.calls, tt.calls)
			}
		})
	}
}

// TestExtentCacheOpenedDuringAnothersGet checks that an Open doesn't keep the
// answer to a Get of another file, asked before it, out of the cache.
func TestExtentCacheOpenedDuringAnothersGet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := &gatedCaller{gate: make(chan struct{}), result: func() *flarefsv1.GetExtentsResult {
			return &flarefsv1.GetExtentsResult{Generation: 1, Size: 3, Extents: []*flarefsv1.Extent{{Sha256: make([]byte, 32), Length: 3}}}
		}}
		x := NewExtentCache(g, nil)
		var wg sync.WaitGroup
		wg.Go(func() {
			if _, err := x.Get(t.Context(), 8); err != nil {
				t.Error(err)
			}
		})
		synctest.Wait()
		x.Opened(7, x.Opening(7), g.result())
		close(g.gate)
		wg.Wait()
		for _, id := range []uint64{7, 8} {
			if _, ok := x.Peek(id); !ok {
				t.Errorf("file %d's extents aren't cached", id)
			}
		}
	})
}

// TestExtentCacheChangesDuringCall checks what becomes of changes the server
// gives when something happens while they're asked for. After a reconnect they
// may be to other content that has the same Generation, so they aren't used
// even though they fit.
func TestExtentCacheChangesDuringCall(t *testing.T) {
	const id = 7
	result := func(gen uint64, name byte) *flarefsv1.GetExtentsResult {
		return &flarefsv1.GetExtentsResult{Generation: gen, Size: 3, Extents: []*flarefsv1.Extent{{Sha256: bytes.Repeat([]byte{name}, 32), Length: 3}}}
	}
	content := []*flarefsv1.Change{{Id: id, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT}}
	tests := []struct {
		name   string
		during func(x *ExtentCache)
		want   byte
		calls  []uint64
	}{
		{"a reconnect", func(x *ExtentCache) { x.Reset() }, 'r', []uint64{0, 2, 0}},
		{"another push", func(x *ExtentCache) { x.Apply(content) }, 'h', []uint64{0, 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeCaller{
				results: map[uint64]*flarefsv1.GetExtentsResult{id: result(2, 'h')},
				deltas:  map[uint64]*flarefsv1.GetExtentsResult{id: {Generation: 2, Size: 3, Delta: &flarefsv1.Delta{Extents: 1}}},
			}
			x := NewExtentCache(f, nil)
			if _, err := x.Get(t.Context(), id); err != nil {
				t.Fatal(err)
			}
			x.Apply(content)
			f.results[id] = result(2, 'r')
			f.during = func() { tt.during(x) }
			c, err := x.Get(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			if got := c.Extents[0].Hash[0]; got != tt.want {
				t.Errorf("got extent %q, want %q", got, tt.want)
			}
			if !slices.Equal(f.since, tt.calls) {
				t.Errorf("calls since %v, want %v", f.since, tt.calls)
			}
			if _, ok := x.Peek(id); ok {
				t.Error("the content was cached as current, though something happened during the call")
			}
		})
	}
}

// TestExtentCacheRefresh checks that a refresh after a push brings the
// file's extents up to date, by asking only for what changed, and gives the
// extents whose chunks the content held before the push didn't have, once
// each, so they can be fetched before they're read: even if a read brought
// the new content first.
func TestExtentCacheRefresh(t *testing.T) {
	ext := func(name byte, length uint32) *flarefsv1.Extent {
		return &flarefsv1.Extent{Sha256: bytes.Repeat([]byte{name}, 32), Length: length}
	}
	const id = 7
	first := &flarefsv1.GetExtentsResult{Generation: 1, Size: 6, Extents: []*flarefsv1.Extent{ext('a', 1), ext('b', 2), ext('c', 3)}}
	content := []*flarefsv1.Change{{Id: id, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT}}
	tests := []struct {
		name string
		// held says whether the cache held the first content before the push.
		held  bool
		delta *flarefsv1.GetExtentsResult
		whole *flarefsv1.GetExtentsResult
		push  bool
		// readFirst has a read bring the new content before the refresh.
		readFirst bool
		// want names the new extents, and calls says since what each call
		// asked, after the first.
		want  string
		calls []uint64
	}{
		{
			name: "one chunk replaced", held: true, push: true,
			delta: &flarefsv1.GetExtentsResult{Generation: 2, Size: 9, Delta: &flarefsv1.Delta{Extents: 3, Splices: []*flarefsv1.Splice{{At: 1, Remove: 1, Insert: []*flarefsv1.Extent{ext('x', 5)}}}}},
			want:  "x", calls: []uint64{1},
		},
		{
			name: "a chunk moved and one added twice", held: true, push: true,
			delta: &flarefsv1.GetExtentsResult{Generation: 2, Size: 8, Delta: &flarefsv1.Delta{Extents: 5, Splices: []*flarefsv1.Splice{{At: 0, Remove: 1}, {At: 3, Insert: []*flarefsv1.Extent{ext('y', 1), ext('a', 1), ext('y', 1)}}}}},
			want:  "y", calls: []uint64{1},
		},
		{
			name: "a read first", held: true, push: true, readFirst: true,
			delta: &flarefsv1.GetExtentsResult{Generation: 2, Size: 9, Delta: &flarefsv1.Delta{Extents: 3, Splices: []*flarefsv1.Splice{{At: 1, Remove: 1, Insert: []*flarefsv1.Extent{ext('x', 5)}}}}},
			want:  "x", calls: nil,
		},
		{
			name: "no push since", held: true,
			want: "", calls: nil,
		},
		{
			name: "nothing held", push: true,
			whole: &flarefsv1.GetExtentsResult{Generation: 2, Size: 3, Extents: []*flarefsv1.Extent{ext('p', 1), ext('q', 2)}},
			want:  "pq", calls: []uint64{0},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeCaller{results: map[uint64]*flarefsv1.GetExtentsResult{id: first}, deltas: map[uint64]*flarefsv1.GetExtentsResult{id: tt.delta}}
			x := NewExtentCache(f, nil)
			if tt.held {
				if _, err := x.Get(t.Context(), id); err != nil {
					t.Fatal(err)
				}
			}
			if tt.whole != nil {
				f.results[id] = tt.whole
			}
			before := x.Held(id)
			if tt.push {
				x.Apply(content)
			}
			if tt.readFirst {
				if _, err := x.Get(t.Context(), id); err != nil {
					t.Fatal(err)
				}
			}
			f.since = nil
			c, fresh, err := x.Refresh(t.Context(), id, before)
			if err != nil {
				t.Fatal(err)
			}
			var got string
			for _, e := range fresh {
				got += string(e.Hash[:1])
				if i := c.locate(e.Offset); i == len(c.Extents) || c.Extents[i] != e {
					t.Errorf("extent %q at %d isn't the content's", e.Hash[:1], e.Offset)
				}
			}
			if got != tt.want {
				t.Errorf("new extents %q, want %q", got, tt.want)
			}
			if !slices.Equal(f.since, tt.calls) {
				t.Errorf("calls since %v, want %v", f.since, tt.calls)
			}
			if p, ok := x.Peek(id); !ok || p.Generation != c.Generation {
				t.Errorf("Peek found Generation %d (%v), want %d, as current", p.Generation, ok, c.Generation)
			}
		})
	}
}

// gatedCaller answers GetExtents with result, once gate is closed, and
// counts the calls.
type gatedCaller struct {
	gate   chan struct{}
	calls  atomic.Int32
	result func() *flarefsv1.GetExtentsResult
}

func (g *gatedCaller) Call(ctx context.Context, _ *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	g.calls.Add(1)
	select {
	case <-g.gate:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return &flarefsv1.Reply{Result: &flarefsv1.Reply_GetExtents{GetExtents: g.result()}}, nil
}

// TestExtentCacheSharesCalls checks that a Get while another asks for the
// same file's changes, such as a reread during the refresh a push started,
// waits for that call rather than making its own, unless a push or a
// reconnect came since that call was made, or its caller gave up.
func TestExtentCacheSharesCalls(t *testing.T) {
	const id = 7
	content := []*flarefsv1.Change{{Id: id, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT}}
	tests := []struct {
		name string
		// between runs once the first call is under way, before the Get.
		between   func(x *ExtentCache, cancel context.CancelFunc)
		wantCalls int32
	}{
		{"nothing", func(*ExtentCache, context.CancelFunc) {}, 2},
		{"another push", func(x *ExtentCache, _ context.CancelFunc) { x.Apply(content) }, 3},
		{"a reconnect", func(x *ExtentCache, _ context.CancelFunc) { x.Reset() }, 3},
		{"the first caller gave up", func(_ *ExtentCache, cancel context.CancelFunc) { cancel() }, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var gen atomic.Uint64
				g := &gatedCaller{gate: make(chan struct{}), result: func() *flarefsv1.GetExtentsResult {
					return &flarefsv1.GetExtentsResult{Generation: gen.Add(1), Size: 3, Extents: []*flarefsv1.Extent{{Sha256: make([]byte, 32), Length: 3}}}
				}}
				x := NewExtentCache(g, nil)
				close(g.gate)
				if _, err := x.Get(t.Context(), id); err != nil {
					t.Fatal(err)
				}
				g.gate = make(chan struct{})
				x.Apply(content)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				go func() { _, _, _ = x.Refresh(ctx, id, x.Held(id)) }()
				synctest.Wait()
				tt.between(x, cancel)
				got := make(chan Content)
				go func() {
					c, err := x.Get(t.Context(), id)
					if err != nil {
						t.Error(err)
					}
					got <- c
				}()
				synctest.Wait()
				close(g.gate)
				<-got
				if n := g.calls.Load(); n != tt.wantCalls {
					t.Errorf("%d calls, want %d", n, tt.wantCalls)
				}
			})
		})
	}
}

// TestExtentCacheForgets checks when the cache asks for the whole list: a
// reconnect or a delete leaves nothing to ask for changes since, and nor
// does an empty file.
func TestExtentCacheForgets(t *testing.T) {
	const id = 7
	one := &flarefsv1.GetExtentsResult{Generation: 1, Size: 3, Extents: []*flarefsv1.Extent{{Sha256: make([]byte, 32), Length: 3}}}
	content := []*flarefsv1.Change{{Id: id, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT}}
	tests := []struct {
		name   string
		result *flarefsv1.GetExtentsResult
		forget func(x *ExtentCache)
	}{
		{"a reconnect", one, func(x *ExtentCache) { x.Reset() }},
		{"a push, then a reconnect", one, func(x *ExtentCache) { x.Apply(content); x.Reset() }},
		{"a delete", one, func(x *ExtentCache) {
			x.Apply([]*flarefsv1.Change{{Id: id, Kind: flarefsv1.ChangeKind_CHANGE_KIND_UNLINKED}})
		}},
		{"an empty file changed", &flarefsv1.GetExtentsResult{Generation: 1}, func(x *ExtentCache) { x.Apply(content) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeCaller{results: map[uint64]*flarefsv1.GetExtentsResult{id: tt.result}}
			x := NewExtentCache(f, nil)
			for range 2 {
				if _, err := x.Get(t.Context(), id); err != nil {
					t.Fatal(err)
				}
				tt.forget(x)
			}
			if !slices.Equal(f.since, []uint64{0, 0}) {
				t.Errorf("calls since %v, want the whole list each time", f.since)
			}
		})
	}
}

// testKey is the cache key the tests' Stores are given.
var testKey = bytes.Repeat([]byte{7}, KeyLength)

func openStore(t *testing.T, dir string, limit int64, f Fetcher) *Store {
	t.Helper()
	return openStoreWithKey(t, dir, limit, f, testKey)
}

func openStoreWithKey(t *testing.T, dir string, limit int64, f Fetcher, key []byte) *Store {
	t.Helper()
	s, err := OpenStore(t.Context(), dir, limit, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetKey(key); err != nil {
		t.Fatal(err)
	}
	// A chunk counts as fetched once the Fetcher returns it, before the
	// Store writes it to disk, so a test can end while a prefetch is still
	// writing into dir, which Windows then can't remove. This cleanup runs
	// before dir's, which was registered first.
	t.Cleanup(s.background.Wait)
	return s
}

func readAll(t *testing.T, f *File) []byte {
	t.Helper()
	var out []byte
	buf := make([]byte, 7) // odd-sized, so reads straddle chunks
	for off := int64(0); ; {
		n, err := f.ReadAt(t.Context(), buf, off)
		out = append(out, buf[:n]...)
		off += int64(n)
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestFileReads(t *testing.T) {
	data := pattern(100)
	c, chunks := contentOf(data, 30, 30, 30, 10)
	f := newFakeFetcher(chunks...)
	file := NewFile(openStore(t, t.TempDir(), 1<<20, f), c)

	tests := []struct {
		name    string
		off     int64
		n       int
		want    []byte
		wantEOF bool
	}{
		{"start", 0, 10, data[:10], false},
		{"across a boundary", 25, 10, data[25:35], false},
		{"across three chunks", 20, 75, data[20:95], false},
		{"to the end exactly", 90, 10, data[90:], false},
		{"past the end", 95, 10, data[95:], true},
		{"at EOF", 100, 10, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := make([]byte, tt.n)
			n, err := file.ReadAt(t.Context(), p, tt.off)
			if got := p[:n]; !bytes.Equal(got, tt.want) {
				t.Errorf("read %v, want %v", got, tt.want)
			}
			if errors.Is(err, io.EOF) != tt.wantEOF || (err != nil && !errors.Is(err, io.EOF)) {
				t.Errorf("err = %v, want EOF %v", err, tt.wantEOF)
			}
		})
	}
	t.Run("zero-length file", func(t *testing.T) {
		empty := NewFile(openStore(t, t.TempDir(), 1<<20, f), Content{})
		n, err := empty.ReadAt(t.Context(), make([]byte, 10), 0)
		if n != 0 || !errors.Is(err, io.EOF) {
			t.Errorf("got %d, %v", n, err)
		}
	})
	t.Run("each chunk fetched once", func(t *testing.T) {
		for _, ch := range chunks {
			if n := f.count(sha256.Sum256(ch)); n != 1 {
				t.Errorf("chunk fetched %d times", n)
			}
		}
	})
}

func TestStoreSurvivesRestart(t *testing.T) {
	data := pattern(50)
	c, chunks := contentOf(data, 20, 30)
	dir := t.TempDir()
	f := newFakeFetcher(chunks...)
	if got := readAll(t, NewFile(openStore(t, dir, 1<<20, f), c)); !bytes.Equal(got, data) {
		t.Fatal("first read differs")
	}
	before := f.total()
	// A download a crash interrupted leaves a temporary file.
	if err := os.WriteFile(filepath.Join(dir, "sealed", "tmp", "partial"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	again := openStore(t, dir, 1<<20, f)
	if got := readAll(t, NewFile(again, c)); !bytes.Equal(got, data) {
		t.Fatal("second read differs")
	}
	if f.total() != before {
		t.Errorf("%d more fetches after the restart, want none", f.total()-before)
	}
	if _, err := os.Stat(filepath.Join(dir, "sealed", "tmp", "partial")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the temporary file is still there: %v", err)
	}
}

// TestStoreHas checks that Has reports the chunks a Store holds: read
// through it, or put after an upload, and still there after a restart.
func TestStoreHas(t *testing.T) {
	data := pattern(60)
	c, chunks := contentOf(data, 20, 20, 20)
	read, put, other := sha256.Sum256(chunks[0]), sha256.Sum256(chunks[1]), sha256.Sum256(chunks[2])
	dir := t.TempDir()
	s := openStore(t, dir, 1<<20, newFakeFetcher(chunks...))
	if _, err := NewFile(s, Content{Size: 20, Extents: c.Extents[:1]}).ReadAt(t.Context(), make([]byte, 20), 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(put, chunks[1]); err != nil {
		t.Fatal(err)
	}
	again := openStore(t, dir, 1<<20, nil)
	tests := []struct {
		name string
		s    *Store
		hash [32]byte
		want bool
	}{
		{"a chunk read", s, read, true},
		{"a chunk put", s, put, true},
		{"a chunk neither read nor put", s, other, false},
		{"a chunk read, after a restart", again, read, true},
		{"a chunk put, after a restart", again, put, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.s.Has(tt.hash); got != tt.want {
				t.Errorf("Has = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestStoreDropsDamagedChunk(t *testing.T) {
	data := pattern(40)
	c, chunks := contentOf(data, 40)
	dir := t.TempDir()
	f := newFakeFetcher(chunks...)
	readAll(t, NewFile(openStore(t, dir, 1<<20, f), c))

	s := openStore(t, dir, 1<<20, f)
	if err := os.WriteFile(s.fileOf(c.Extents[0].Hash), bytes.Repeat([]byte{0}, 40), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, NewFile(s, c)); !bytes.Equal(got, data) {
		t.Errorf("read the damaged copy")
	}
	if n := f.count(c.Extents[0].Hash); n != 2 {
		t.Errorf("fetched %d times, want 2", n)
	}
}

// TestStoreBadCachedFile checks that a cached chunk whose file was removed
// or damaged behind the Store's back is dropped and counted once, by its
// reason, whichever way it's found.
func TestStoreBadCachedFile(t *testing.T) {
	remove := func(t *testing.T, path string) {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	damage := func(t *testing.T, path string) {
		if err := os.WriteFile(path, make([]byte, 40), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	clearAll := func(t *testing.T, path string) {
		if err := os.RemoveAll(filepath.Dir(filepath.Dir(path))); err != nil {
			t.Fatal(err)
		}
	}
	const damagedLog, missingLog = "dropping a damaged cached chunk", "dropping a cached chunk whose file is missing"
	tests := []struct {
		name string
		harm func(t *testing.T, path string)
		// restart opens the cache again before the harm, so the chunk isn't
		// checked yet.
		restart bool
		// cached asks for the chunk through Cached before it's read.
		cached  bool
		want    StoreStats
		wantLog string
	}{
		{"missing", remove, false, false, StoreStats{Misses: 1, Hits: 1, Missing: 1}, missingLog},
		{"damaged", damage, false, false, StoreStats{Misses: 1, Hits: 1, Damaged: 1}, damagedLog},
		{"the whole cache removed", clearAll, false, false, StoreStats{Misses: 1, Hits: 1, Missing: 1}, missingLog},
		{"missing, after a restart", remove, true, false, StoreStats{Misses: 1, Hits: 1, Missing: 1}, missingLog},
		{"damaged, after a restart", damage, true, false, StoreStats{Misses: 1, Hits: 1, Damaged: 1}, damagedLog},
		{"missing, found by Cached", remove, false, true, StoreStats{Misses: 1, Hits: 1, Missing: 1}, missingLog},
		{"damaged, found by Cached", damage, false, true, StoreStats{Misses: 1, Hits: 1, Damaged: 1}, damagedLog},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := pattern(40)
			c, chunks := contentOf(data, 40)
			e := c.Extents[0]
			dir := t.TempDir()
			f := newFakeFetcher(chunks...)
			s := openStore(t, dir, 1<<20, f)
			// Put, unlike a read, doesn't keep the chunk in memory, so the
			// reads below need its file.
			if err := s.Put(e.Hash, data); err != nil {
				t.Fatal(err)
			}
			if tt.restart {
				s = openStore(t, dir, 1<<20, f)
			}
			var logged bytes.Buffer
			s.log = slog.New(slog.NewTextHandler(&logged, nil))
			tt.harm(t, s.fileOf(e.Hash))

			if tt.cached {
				if _, err := s.Cached(t.Context(), e.Hash); !errors.Is(err, ErrNotCached) {
					t.Errorf("Cached: err = %v, want ErrNotCached", err)
				}
			}
			for i := range 2 {
				got := make([]byte, 40)
				if _, err := s.ReadAt(t.Context(), e, got, 0); err != nil {
					t.Fatalf("read %d: %v", i, err)
				}
				if !bytes.Equal(got, data) {
					t.Errorf("read %d returned the wrong bytes", i)
				}
			}
			if n := f.count(e.Hash); n != 1 {
				t.Errorf("fetched %d times, want 1", n)
			}
			if _, err := os.Stat(s.fileOf(e.Hash)); err != nil {
				t.Errorf("the chunk wasn't cached again: %v", err)
			}
			want := tt.want
			want.Used, want.Limit = 40+sealOverhead, 1<<20
			if got := s.Stats(); got != want {
				t.Errorf("Stats() = %+v, want %+v", got, want)
			}
			if n := strings.Count(logged.String(), "level=WARN"); n != 1 || !strings.Contains(logged.String(), tt.wantLog) {
				t.Errorf("logged %q, want one warning, %q", logged.String(), tt.wantLog)
			}
		})
	}
}

// TestStoreEvictedBeforeOpen checks that a chunk evicted once a read has
// found it cached, but before the read opens its file, is fetched again,
// and isn't taken for one whose file went missing.
func TestStoreEvictedBeforeOpen(t *testing.T) {
	data := pattern(40)
	c, chunks := contentOf(data, 40)
	e := c.Extents[0]
	f := newFakeFetcher(chunks...)
	s := openStore(t, t.TempDir(), 1<<20, f)
	if err := s.Put(e.Hash, data); err != nil {
		t.Fatal(err)
	}
	var logged bytes.Buffer
	s.log = slog.New(slog.NewTextHandler(&logged, nil))
	var once sync.Once
	readFile = func(path string) ([]byte, error) {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			limit := s.limit
			s.limit = 0
			s.evict()
			s.limit = limit
		})
		return readSealed(path)
	}
	t.Cleanup(func() { readFile = readSealed })

	got := make([]byte, 40)
	if _, err := s.ReadAt(t.Context(), e, got, 0); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Error("read the wrong bytes")
	}
	if n := f.count(e.Hash); n != 1 {
		t.Errorf("fetched %d times, want 1", n)
	}
	want := StoreStats{Misses: 1, Evictions: 1, Used: 40 + sealOverhead, Limit: 1 << 20}
	if got := s.Stats(); got != want {
		t.Errorf("Stats() = %+v, want %+v", got, want)
	}
	if logged.Len() != 0 {
		t.Errorf("logged %q, want nothing", logged.String())
	}
}

// TestStoreMissingFileKeepsPeersCopy checks that a read finding a chunk's
// file missing leaves the copy another mount sharing the cache folder puts
// there meanwhile, as two mounts of a Volume on one machine do by default.
func TestStoreMissingFileKeepsPeersCopy(t *testing.T) {
	data := pattern(40)
	c, chunks := contentOf(data, 40)
	e := c.Extents[0]
	dir := t.TempDir()
	// The server can't give this mount the chunk, so its read fails after
	// the drop, and what's left on disk is the peer's.
	s := openStore(t, dir, 1<<20, newFakeFetcher())
	if err := s.Put(e.Hash, data); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(s.fileOf(e.Hash)); err != nil {
		t.Fatal(err)
	}
	peer := openStore(t, dir, 1<<20, newFakeFetcher(chunks...))
	var once sync.Once
	readFile = func(path string) ([]byte, error) {
		b, err := readSealed(path)
		// The peer caches the chunk after this mount finds it missing, but
		// before it drops the entry.
		once.Do(func() {
			if err := peer.Put(e.Hash, data); err != nil {
				t.Error(err)
			}
		})
		return b, err
	}
	t.Cleanup(func() { readFile = readSealed })

	if _, err := s.ReadAt(t.Context(), e, make([]byte, 40), 0); err == nil {
		t.Error("the read succeeded, though the server doesn't have the chunk")
	}
	if got := s.Stats().Missing; got != 1 {
		t.Errorf("counted %d missing, want 1", got)
	}
	if _, err := os.Stat(peer.fileOf(e.Hash)); err != nil {
		t.Errorf("the peer's copy was removed: %v", err)
	}
	if got, err := peer.Cached(t.Context(), e.Hash); err != nil || !bytes.Equal(got, data) {
		t.Errorf("the peer's Cached: err = %v, want the chunk", err)
	}
}

func TestStoreRejectsWrongChunk(t *testing.T) {
	c, _ := contentOf(pattern(10), 10)
	f := newFakeFetcher()
	f.chunks[c.Extents[0].Hash] = []byte("not the chunk")
	_, err := NewFile(openStore(t, t.TempDir(), 1<<20, f), c).ReadAt(t.Context(), make([]byte, 10), 0)
	if err == nil || !strings.Contains(err.Error(), "don't match") {
		t.Errorf("err = %v", err)
	}
}

func TestStoreMissingChunk(t *testing.T) {
	c, _ := contentOf(pattern(10), 10)
	_, err := NewFile(openStore(t, t.TempDir(), 1<<20, newFakeFetcher()), c).ReadAt(t.Context(), make([]byte, 10), 0)
	if !errors.Is(err, ErrNoChunk) {
		t.Errorf("err = %v", err)
	}
}

func TestStoreEvicts(t *testing.T) {
	data := pattern(100)
	c, chunks := contentOf(data, 25, 25, 25, 25)
	dir := t.TempDir()
	f := newFakeFetcher(chunks...)
	// Room for two sealed chunks, not three.
	limit := int64(2*(25+sealOverhead) + 10)
	s := openStore(t, dir, limit, f)
	for _, e := range c.Extents {
		// Through the store, not a File, so no readahead runs behind the
		// test: a prefetch landing late fetched an evicted chunk again.
		if _, err := s.ReadAt(t.Context(), e, make([]byte, 1), 1); err != nil {
			t.Fatal(err)
		}
	}
	s.mu.Lock()
	used, count := s.used, s.lru.Len()
	s.mu.Unlock()
	if used > limit || count != 2 {
		t.Errorf("%d bytes in %d chunks, want at most %d in 2", used, count, limit)
	}
	s.mu.Lock()
	for name := range s.openedByName {
		if _, ok := s.byName[name]; !ok {
			t.Error("an evicted chunk is still held in memory")
		}
	}
	s.mu.Unlock()
	for i, e := range c.Extents {
		_, err := os.Stat(s.fileOf(e.Hash))
		if kept := err == nil; kept != (i >= 2) {
			t.Errorf("chunk %d kept %v", i, kept)
		}
	}
	// A restart with a smaller limit trims the cache, keeping the chunk
	// read last by its file's time. Reads a moment apart can share a time
	// on Windows, whose file times move in steps of about 15 ms, so the
	// times are set as reads spread over minutes would leave them.
	base := time.Now().Add(-time.Hour)
	for i, e := range c.Extents[2:] {
		at := base.Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(s.fileOf(e.Hash), at, at); err != nil {
			t.Fatal(err)
		}
	}
	small := openStore(t, dir, 25+sealOverhead+5, f)
	if small.lru.Len() != 1 || small.used != 25+sealOverhead {
		t.Errorf("after restart %d chunks, %d bytes", small.lru.Len(), small.used)
	}
	if _, ok := small.byName[small.keys.Load().name(c.Extents[3].Hash)]; !ok {
		t.Error("kept the wrong chunk: want the most recently read")
	}
}

func TestStoreStats(t *testing.T) {
	_, chunks := contentOf(pattern(100), 25, 25, 25, 25)
	f := newFakeFetcher(chunks...)
	s := openStore(t, t.TempDir(), 2*(25+sealOverhead)+10, f)
	read := func(i int) {
		t.Helper()
		e := Extent{Hash: sha256.Sum256(chunks[i]), Length: 25}
		if _, err := s.ReadAt(t.Context(), e, make([]byte, 1), 0); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 4 {
		read(i) // each a miss; the first two are evicted
	}
	read(3) // a hit
	read(0) // evicted, so a miss, and evicts chunk 2
	got := s.Stats()
	want := StoreStats{Hits: 1, Misses: 5, Evictions: 3, Used: 2 * (25 + sealOverhead), Limit: 2*(25+sealOverhead) + 10}
	if got != want {
		t.Errorf("Stats() = %+v, want %+v", got, want)
	}
}

func TestStoreSharesFetches(t *testing.T) {
	c, chunks := contentOf(pattern(10), 10)
	f := newFakeFetcher(chunks...)
	f.gate = make(chan struct{})
	s := openStore(t, t.TempDir(), 1<<20, f)
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			if _, err := s.ReadAt(t.Context(), c.Extents[0], make([]byte, 10), 0); err != nil {
				t.Error(err)
			}
		})
	}
	time.Sleep(20 * time.Millisecond)
	close(f.gate)
	wg.Wait()
	if n := f.count(c.Extents[0].Hash); n != 1 {
		t.Errorf("fetched %d times, want 1", n)
	}
}

func TestStoreLimitsTransfers(t *testing.T) {
	var lengths []int
	for range 3 * MaxTransfers {
		lengths = append(lengths, 4)
	}
	c, chunks := contentOf(pattern(4*len(lengths)), lengths...)
	f := newFakeFetcher(chunks...)
	f.gate = make(chan struct{})
	s := openStore(t, t.TempDir(), 1<<20, f)
	var wg sync.WaitGroup
	for _, e := range c.Extents {
		wg.Go(func() {
			if _, err := s.ReadAt(t.Context(), e, make([]byte, 4), 0); err != nil {
				t.Error(err)
			}
		})
	}
	time.Sleep(50 * time.Millisecond)
	close(f.gate)
	wg.Wait()
	if m := f.maxSeen.Load(); m != MaxTransfers {
		t.Errorf("%d transfers at once, want %d", m, MaxTransfers)
	}
}

func TestStoreCancelledReaderLeavesFetch(t *testing.T) {
	c, chunks := contentOf(pattern(10), 10)
	f := newFakeFetcher(chunks...)
	f.gate = make(chan struct{})
	s := openStore(t, t.TempDir(), 1<<20, f)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.ReadAt(ctx, c.Extents[0], make([]byte, 10), 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	close(f.gate)
	if _, err := s.ReadAt(t.Context(), c.Extents[0], make([]byte, 10), 0); err != nil {
		t.Fatal(err)
	}
	if n := f.count(c.Extents[0].Hash); n != 1 {
		t.Errorf("fetched %d times, want 1: the abandoned fetch should finish", n)
	}
}

// chunksFrom returns the chunk indexes first to last, both included.
func chunksFrom(first, last int) []int {
	var out []int
	for i := first; i <= last; i++ {
		out = append(out, i)
	}
	return out
}

// TestScatteredReadsFetchOnlyTheirChunks replays read-scattered-cold's
// reads, a few small ones far apart in a 32 MiB file, and checks they
// fetch only the chunks they read, as its budget of 4 downloads needs
// (#127, #505).
func TestScatteredReadsFetchOnlyTheirChunks(t *testing.T) {
	const avg = 256 << 10
	lengths := slices.Repeat([]int{avg}, 128)
	c, chunks := contentOf(pattern(avg*len(lengths)), lengths...)
	f := newFakeFetcher(chunks...)
	s := openStore(t, t.TempDir(), 64<<20, f)
	file := NewFile(s, c)
	for _, off := range []int64{3158073, 11563008, 19923943, 28508160} {
		if _, err := file.ReadAt(t.Context(), make([]byte, 4096), off); err != nil {
			t.Fatal(err)
		}
	}
	// Every prefetch is registered before ReadAt returns, so this waits
	// for any stray one too.
	s.background.Wait()
	if got := f.total(); got != 4 {
		t.Errorf("fetched %d chunks, want only the 4 read", got)
	}
}

func TestReadahead(t *testing.T) {
	// Chunks average 256 KiB (ADR 0016). The window starts at 512 KiB,
	// doubles with each sequential read, and stops at 8 MiB (#505).
	const avg = 256 << 10
	tests := []struct {
		name string
		// chunk is the length of each of count chunks.
		chunk, count int
		// reads are the extents read in order, by a 1-byte read at each's
		// start.
		reads []int
		want  []int // chunks fetched
	}{
		{"the first read fetches 512 KiB ahead", avg, 48, []int{0}, chunksFrom(0, 2)},
		{"sequential reads double the window", avg, 48, []int{0, 1}, chunksFrom(0, 5)},
		{"the window stops at 8 MiB", avg, 48, chunksFrom(0, 5), chunksFrom(0, 37)},
		{"the window is bytes, so small chunks fetch more of them", 64 << 10, 48, []int{0}, chunksFrom(0, 8)},
		{"the window is bytes, so large chunks fetch fewer of them", 1 << 20, 16, chunksFrom(0, 5), chunksFrom(0, 13)},
		{"a read inside the window is sequential", avg, 48, []int{0, 2}, chunksFrom(0, 6)},
		{"reads out of order are sequential", avg, 48, []int{1, 0, 2}, chunksFrom(0, 10)},
		{"a jump fetches nothing ahead and starts again at 512 KiB", avg, 48, []int{0, 15, 16}, []int{0, 1, 2, 15, 16, 17, 18}},
		{"a first read further in fetches nothing ahead", avg, 48, []int{17}, []int{17}},
		{"nothing past the end", avg, 48, chunksFrom(42, 47), chunksFrom(42, 47)},
		{"the window holds at most 128 chunks, however small", 4, 300, []int{0}, chunksFrom(0, 128)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lengths := slices.Repeat([]int{tt.chunk}, tt.count)
			// Each chunk starts with its index, so no two share a hash.
			b := pattern(tt.chunk * tt.count)
			for i := range tt.count {
				binary.BigEndian.PutUint32(b[i*tt.chunk:], uint32(i))
			}
			c, chunks := contentOf(b, lengths...)
			f := newFakeFetcher(chunks...)
			file := NewFile(openStore(t, t.TempDir(), 64<<20, f), c)
			for _, i := range tt.reads {
				if _, err := file.ReadAt(t.Context(), make([]byte, 1), c.Extents[i].Offset); err != nil {
					t.Fatal(err)
				}
			}
			fetched := func() []int {
				var got []int
				for i, e := range c.Extents {
					if f.count(e.Hash) > 0 {
						got = append(got, i)
					}
				}
				return got
			}
			deadline := time.Now().Add(5 * time.Second)
			for !slices.Equal(fetched(), tt.want) && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
			// Let any stray prefetch land before checking there wasn't one.
			time.Sleep(20 * time.Millisecond)
			if got := fetched(); !slices.Equal(got, tt.want) {
				t.Errorf("fetched chunks %v, want %v", got, tt.want)
			}
		})
	}
}

// TestExactFile checks an exact File fetches only what's read or
// prefetched, however its reads run.
func TestExactFile(t *testing.T) {
	tests := []struct {
		name     string
		reads    []int // extents read in order, a byte at each's start
		prefetch [2]int64
		want     []int // chunks fetched
	}{
		{"sequential reads fetch nothing ahead", []int{0, 1, 2, 3}, [2]int64{}, []int{0, 1, 2, 3}},
		{"a prefetch fetches the chunks of its bytes", nil, [2]int64{6, 9}, []int{1, 2, 3}},
		{"a prefetch past the end fetches what's there", nil, [2]int64{78, 10}, []int{19}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lengths := slices.Repeat([]int{4}, 20)
			c, chunks := contentOf(pattern(80), lengths...)
			f := newFakeFetcher(chunks...)
			store := openStore(t, t.TempDir(), 1<<20, f)
			file := NewExactFile(store, c)
			for _, i := range tt.reads {
				if _, err := file.ReadAt(t.Context(), make([]byte, 1), c.Extents[i].Offset); err != nil {
					t.Fatal(err)
				}
			}
			file.Prefetch(t.Context(), tt.prefetch[0], tt.prefetch[1])
			// Every prefetch is registered before Prefetch or ReadAt
			// returns, so this waits for any stray one too.
			store.background.Wait()
			var got []int
			for i, e := range c.Extents {
				if f.count(e.Hash) > 0 {
					got = append(got, i)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("fetched chunks %v, want %v", got, tt.want)
			}
		})
	}
}

// TestReadFetchesItsChunksAtOnce checks that a read spanning several
// chunks it lacks fetches them at once, rather than each in turn, but no
// more than 4 at a time however many it spans (#505). An exact File, so no
// readahead runs beside it.
func TestReadFetchesItsChunksAtOnce(t *testing.T) {
	tests := []struct {
		name   string
		chunks int
		// atOnce is how many of the read's chunks download at once.
		atOnce int32
	}{
		{"all of a few", 3, 3},
		{"4 of many", 10, 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				data := pattern(10 * tt.chunks)
				c, chunks := contentOf(data, slices.Repeat([]int{10}, tt.chunks)...)
				f := newFakeFetcher(chunks...)
				f.gate = make(chan struct{})
				s := openStore(t, t.TempDir(), 1<<20, f)
				file := NewExactFile(s, c)

				type result struct {
					n   int
					err error
				}
				done := make(chan result, 1)
				// From within the first chunk to the end of the last.
				p := make([]byte, len(data)-5)
				go func() {
					n, err := file.ReadAt(t.Context(), p, 5)
					done <- result{n, err}
				}()
				// Once everything is blocked, every fetch that can start has.
				synctest.Wait()
				if got := f.inFlight.Load(); got != tt.atOnce {
					t.Errorf("%d of the read's %d chunks in flight, want %d", got, tt.chunks, tt.atOnce)
				}
				close(f.gate)
				r := <-done
				if r.err != nil || r.n != len(p) || !bytes.Equal(p, data[5:]) {
					t.Fatalf("read %d bytes, %v", r.n, r.err)
				}
				s.background.Wait()
				for i, ch := range chunks {
					if n := f.count(sha256.Sum256(ch)); n != 1 {
						t.Errorf("chunk %d fetched %d times, want 1", i, n)
					}
				}
				if got := f.maxSeen.Load(); got != tt.atOnce {
					t.Errorf("%d chunks were in flight at once, want %d", got, tt.atOnce)
				}
				// A chunk whose fetch finished before the read got to it
				// counts as a hit, as one readahead fetched does.
				if st := s.Stats(); st.Hits+st.Misses != uint64(tt.chunks) || st.Misses == 0 || st.Readaheads != 0 {
					t.Errorf("stats %+v: want the read's %d chunks counted once each, the first a miss, and none as readahead", st, tt.chunks)
				}
			})
		})
	}
}

func TestReadaheadLeavesTransfersForReads(t *testing.T) {
	// Readahead downloads up to 16 chunks at once across every file, and
	// leaves 8 of the 24 transfers for reads waiting on a chunk (#505).
	// synctest.Wait returns once every fetch that can start has, so the
	// counts are exact.
	synctest.Test(t, func(t *testing.T) {
		const ahead, reads, asked = 16, 8, 30
		lengths := slices.Repeat([]int{4}, asked+reads)
		c, chunks := contentOf(pattern(4*len(lengths)), lengths...)
		f := newFakeFetcher(chunks...)
		f.gate = make(chan struct{})
		s := openStore(t, t.TempDir(), 1<<20, f)

		// Readahead from many files at once asks for more chunks than it
		// may download at once.
		for _, e := range c.Extents[:asked] {
			s.readAhead(t.Context(), fileKey{}, nil, e)
		}
		synctest.Wait()
		if n := f.inFlight.Load(); n != ahead {
			t.Errorf("readahead has %d chunks in flight, want %d", n, ahead)
		}

		// Reads still get a transfer at once.
		read := make(chan error, reads)
		for _, e := range c.Extents[asked:] {
			go func() {
				_, err := s.ReadAt(t.Context(), e, make([]byte, 4), 0)
				read <- err
			}()
		}
		synctest.Wait()
		if n := f.inFlight.Load(); n != ahead+reads {
			t.Errorf("%d chunks in flight with the reads, want %d", n, ahead+reads)
		}

		close(f.gate)
		for range reads {
			if err := <-read; err != nil {
				t.Fatal(err)
			}
		}
		s.background.Wait()
		if got := f.total(); got != asked+reads {
			t.Errorf("fetched %d chunks, want %d", got, asked+reads)
		}
		if got := f.maxSeen.Load(); got != ahead+reads {
			t.Errorf("%d chunks were in flight at once, want %d", got, ahead+reads)
		}
		if st := s.Stats(); st.Readaheads != asked || st.Misses != reads {
			t.Errorf("stats %+v: want %d readahead downloads, and the %d reads counted as misses", st, asked, reads)
		}
	})
}

func TestReadaheadQueueIsBounded(t *testing.T) {
	// A reader that skips to chunks already cached reads each at once, and
	// each read asks readahead for the next 128 chunks while the last are
	// still waiting to download. However many such reads, readahead holds
	// at most ReadaheadQueue chunks waiting or downloading, and refuses the
	// rest rather than hold up the read (#505). synctest.Wait returns once
	// every fetch that can start has, so the counts are exact.
	synctest.Test(t, func(t *testing.T) {
		const reads, stride = 10, MaxReadaheadChunks
		n := (reads+1)*stride + 1
		// Each chunk is its index, so no two share a hash.
		b := make([]byte, 4*n)
		for i := range n {
			binary.BigEndian.PutUint32(b[4*i:], uint32(i))
		}
		c, chunks := contentOf(b, slices.Repeat([]int{4}, n)...)
		f := newFakeFetcher(chunks...)
		f.gate = make(chan struct{})
		s := openStore(t, t.TempDir(), 1<<20, f)
		for i := 0; i < n; i += stride {
			if err := s.Put(c.Extents[i].Hash, chunks[i]); err != nil {
				t.Fatal(err)
			}
		}
		file := NewFile(s, c)
		read := func(i int) {
			t.Helper()
			if _, err := file.ReadAt(t.Context(), make([]byte, 1), c.Extents[i].Offset); err != nil {
				t.Fatal(err)
			}
		}

		for i := range reads {
			read(i * stride)
		}
		synctest.Wait()
		if got := f.inFlight.Load(); got != ReadaheadTransfers {
			t.Errorf("readahead has %d chunks in flight, want %d", got, ReadaheadTransfers)
		}
		close(f.gate)
		s.background.Wait()
		if got := f.total(); got != ReadaheadQueue {
			t.Fatalf("readahead fetched %d chunks for %d reads, want the %d it may queue", got, reads, ReadaheadQueue)
		}

		// Once the queue has room, the reader's next read asks again: for
		// the chunks after it, but the cached one.
		read(reads * stride)
		s.background.Wait()
		if got, want := f.total(), ReadaheadQueue+stride-1; got != want {
			t.Errorf("readahead fetched %d chunks after the next read, want %d", got, want)
		}
	})
}

func TestExactPrefetchUsesEveryTransfer(t *testing.T) {
	// A Commit cutting a sparse Working copy prefetches what the cut
	// needs and then waits on it, so its fetches aren't speculation: they
	// may use every transfer, not only readahead's (#506).
	lengths := slices.Repeat([]int{4}, MaxTransfers+4)
	c, chunks := contentOf(pattern(4*len(lengths)), lengths...)
	f := newFakeFetcher(chunks...)
	f.gate = make(chan struct{})
	s := openStore(t, t.TempDir(), 1<<20, f)
	// Cleanups run last first, so a failure opens the gate before the
	// store waits for its fetches.
	var open sync.Once
	release := func() { open.Do(func() { close(f.gate) }) }
	t.Cleanup(release)
	file := NewExactFile(s, c)

	file.Prefetch(t.Context(), 0, c.Size)
	deadline := time.Now().Add(5 * time.Second)
	for f.inFlight.Load() < MaxTransfers {
		if time.Now().After(deadline) {
			t.Fatalf("%d chunks in flight, want %d", f.inFlight.Load(), MaxTransfers)
		}
		time.Sleep(time.Millisecond)
	}
	release()
	s.background.Wait()
	if got := f.total(); got != len(lengths) {
		t.Errorf("fetched %d chunks, want %d", got, len(lengths))
	}
	if got := f.maxSeen.Load(); got > MaxTransfers {
		t.Errorf("%d chunks were in flight at once, want at most %d", got, MaxTransfers)
	}
	if st := s.Stats(); st.Readaheads != 0 {
		t.Errorf("stats %+v: want no fetch counted as readahead", st)
	}
}

func TestHTTPFetcher(t *testing.T) {
	chunk := []byte("chunk content")
	hash := sha256.Sum256(chunk)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case fmt.Sprintf("/v1/volumes/vol/chunks/%x", hash):
			_, _ = w.Write(chunk)
		default:
			http.Error(w, "No such chunk", http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		token   string
		hash    [32]byte
		want    []byte
		wantErr error
		errText string
	}{
		{"found", "secret", hash, chunk, nil, ""},
		{"missing", "secret", sha256.Sum256([]byte("other")), nil, ErrNoChunk, ""},
		{"refused", "wrong", hash, nil, nil, "401"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := HTTPFetcher{Server: u, Volume: "vol", Tokens: staticTokens(tt.token)}.Fetch(t.Context(), tt.hash)
			switch {
			case tt.wantErr != nil:
				if !errors.Is(err, tt.wantErr) {
					t.Errorf("err = %v, want %v", err, tt.wantErr)
				}
			case tt.errText != "":
				if err == nil || !strings.Contains(err.Error(), tt.errText) {
					t.Errorf("err = %v, want %q", err, tt.errText)
				}
			default:
				if err != nil || !bytes.Equal(got, tt.want) {
					t.Errorf("got %q, %v", got, err)
				}
			}
		})
	}
}

// passes is a PassSource that hands out one pass.
type passes string

func (p passes) ChunkPass() string { return string(p) }

// The headers a chunk request carries its Chunk pass in, spelled out rather
// than taken from chunkPassHeader, so the tests pin the name on the wire.
const (
	passHeader    = "X-FlareFS-Chunk-Pass-Token"
	oldPassHeader = "X-FlareFS-Chunk-Pass"
)

// TestChunkPassHeaderIsRedacted checks that the header's name is one
// Workers Logs redacts: one containing auth, jwt, key, secret or token.
// The Worker's logs keep request headers whose names don't match in full.
func TestChunkPassHeaderIsRedacted(t *testing.T) {
	if chunkPassHeader != passHeader {
		t.Errorf("chunkPassHeader = %q, want %q", chunkPassHeader, passHeader)
	}
	if !strings.Contains(strings.ToLower(chunkPassHeader), "token") {
		t.Errorf("%q doesn't contain %q, so Workers Logs would keep its value", chunkPassHeader, "token")
	}
}

func TestChunkRequestsCarryTheChunkPass(t *testing.T) {
	chunk := []byte("passed")
	hash := sha256.Sum256(chunk)
	var got, old atomic.Pointer[[]string]
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v, o := r.Header.Values(passHeader), r.Header.Values(oldPassHeader)
		got.Store(&v)
		old.Store(&o)
		if r.Method == http.MethodPut {
			w.WriteHeader(http.StatusCreated)
			return
		}
		_, _ = w.Write(chunk)
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		passes PassSource
		want   []string
	}{
		{"a pass", passes("the-pass"), []string{"the-pass"}},
		{"none yet", passes(""), nil},
		{"no source", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := HTTPFetcher{Server: u, Volume: "vol", Tokens: staticTokens("secret"), Passes: tt.passes}
			if _, err := f.Fetch(t.Context(), hash); err != nil {
				t.Fatal(err)
			}
			if v := *got.Load(); !slices.Equal(v, tt.want) {
				t.Errorf("GET sent %q, want %q", v, tt.want)
			}
			if o := *old.Load(); o != nil {
				t.Errorf("GET sent the old header %q", o)
			}
			if err := f.Upload(t.Context(), hash, chunk); err != nil {
				t.Fatal(err)
			}
			if v := *got.Load(); !slices.Equal(v, tt.want) {
				t.Errorf("PUT sent %q, want %q", v, tt.want)
			}
			if o := *old.Load(); o != nil {
				t.Errorf("PUT sent the old header %q", o)
			}
		})
	}
}

// TestHTTPFetcherFollowsNoRedirect checks that a redirect, on the same host
// or to another, never takes the credentials along, and that a transfer gets
// through once the redirect stops.
func TestHTTPFetcherFollowsNoRedirect(t *testing.T) {
	chunk := []byte("redirected")
	hash := sha256.Sum256(chunk)
	var followed atomic.Int32
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed.Add(1) }))
	t.Cleanup(elsewhere.Close)
	for _, to := range []struct{ name, url string }{
		{"on the same host", "/elsewhere"},
		{"to another host", elsewhere.URL},
	} {
		for _, tt := range []struct {
			name string
			// redirects is how many requests are redirected; -1 is all.
			redirects int32
			upload    bool
		}{
			{"a download, until it stops", 2, false},
			{"an upload, until it stops", 2, true},
			{"a download that gives up", -1, false},
		} {
			t.Run(to.name+", "+tt.name, func(t *testing.T) {
				followed.Store(0)
				var requests atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/elsewhere" {
						followed.Add(1)
						return
					}
					if n := requests.Add(1); tt.redirects < 0 || n <= tt.redirects {
						http.Redirect(w, r, to.url, http.StatusTemporaryRedirect)
						return
					}
					_, _ = w.Write(chunk)
				}))
				t.Cleanup(srv.Close)
				u, err := url.Parse(srv.URL)
				if err != nil {
					t.Fatal(err)
				}
				f := HTTPFetcher{Server: u, Volume: "vol", Tokens: staticTokens("secret"), Passes: passes("the-pass"),
					RetryFor: 500 * time.Millisecond, backoff: 10 * time.Millisecond}
				if tt.upload {
					err = f.Upload(t.Context(), hash, chunk)
				} else {
					_, err = f.Fetch(t.Context(), hash)
				}
				if tt.redirects >= 0 && err != nil {
					t.Errorf("err = %v, want it to get through", err)
				}
				if tt.redirects < 0 && (!errors.Is(err, ErrTransferFailed) || !strings.Contains(err.Error(), "so check its URL")) {
					t.Errorf("err = %v, want ErrTransferFailed, saying the server redirected", err)
				}
				if n := followed.Load(); n != 0 {
					t.Errorf("the redirect's target got %d requests, want none", n)
				}
			})
		}
	}
}

// fakeTokens hands out token, and renewed once it's refused, or fails to
// renew with err.
type fakeTokens struct {
	token, renewed string
	err            error
	refreshes      atomic.Int32
}

func (f *fakeTokens) Token(context.Context) (string, error) { return f.token, nil }

func (f *fakeTokens) Refresh(_ context.Context, refused string) (string, error) {
	f.refreshes.Add(1)
	if refused != f.token {
		return "", errors.New("refreshed a token it didn't hand out")
	}
	if f.err != nil {
		return "", f.err
	}
	return f.renewed, nil
}

// TestHTTPFetcherRenewsARefusedToken checks that a token refused with a 401
// is renewed once, and the request sent again with the new one.
func TestHTTPFetcherRenewsARefusedToken(t *testing.T) {
	chunk := []byte("chunk content")
	hash := sha256.Sum256(chunk)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		if r.Header.Get("Authorization") != "Bearer new" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodPut {
			w.WriteHeader(http.StatusCreated)
			return
		}
		_, _ = w.Write(chunk)
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		tokens *fakeTokens
		upload bool
		// wantErr is what the error says, or "" for none.
		wantErr      string
		wantRequests int32
	}{
		{name: "a download", tokens: &fakeTokens{token: "old", renewed: "new"}, wantRequests: 2},
		{name: "an upload", tokens: &fakeTokens{token: "old", renewed: "new"}, upload: true, wantRequests: 2},
		{name: "renewed, and refused again", tokens: &fakeTokens{token: "old", renewed: "newer"}, wantErr: "401", wantRequests: 2},
		{name: "renewal refused", tokens: &fakeTokens{token: "old", err: errors.New("sign in again")}, wantErr: "sign in again", wantRequests: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requests.Store(0)
			f := HTTPFetcher{Server: u, Volume: "vol", Tokens: tt.tokens, RetryFor: time.Second, backoff: 10 * time.Millisecond}
			if tt.upload {
				err = f.Upload(t.Context(), hash, chunk)
			} else {
				_, err = f.Fetch(t.Context(), hash)
			}
			if tt.wantErr == "" && err != nil {
				t.Errorf("err = %v", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("err = %v, want it to say %q", err, tt.wantErr)
			}
			if n := tt.tokens.refreshes.Load(); n != 1 {
				t.Errorf("%d refreshes, want 1", n)
			}
			if n := requests.Load(); n != tt.wantRequests {
				t.Errorf("%d requests, want %d", n, tt.wantRequests)
			}
		})
	}
}

// flakyServer fails the first fails requests, by resetting the connection
// or with status, then serves chunk.
func flakyServer(t *testing.T, fails int, status int, chunk []byte) (*url.URL, *atomic.Int32) {
	t.Helper()
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if int(requests.Add(1)) <= fails || fails < 0 {
			if status != 0 {
				http.Error(w, "unavailable", status)
				return
			}
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			// A reset, as when a connection drops mid-request.
			_ = conn.(*net.TCPConn).SetLinger(0)
			_ = conn.Close()
			return
		}
		if r.Method == http.MethodPut {
			w.WriteHeader(http.StatusCreated)
			return
		}
		_, _ = w.Write(chunk)
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return u, &requests
}

func TestHTTPFetcherRetries(t *testing.T) {
	chunk := []byte("chunk content")
	hash := sha256.Sum256(chunk)
	tests := []struct {
		name   string
		fails  int // -1: every request fails
		status int // 0: reset the connection
		upload bool
		// wantRequests is how many requests the server should see; 0
		// means it gives up.
		wantRequests int32
	}{
		{"an upload after two dropped connections", 2, 0, true, 3},
		{"an upload after two 503s", 2, http.StatusServiceUnavailable, true, 3},
		{"a download after a dropped connection", 1, 0, false, 2},
		{"a download after two 500s not marked corrupt", 2, http.StatusInternalServerError, false, 3},
		{"an upload is tried only once more after a 401, with the token renewed", -1, http.StatusUnauthorized, true, 2},
		{"an upload gives up", -1, 0, true, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, requests := flakyServer(t, tt.fails, tt.status, chunk)
			var retries, wrong atomic.Int32
			f := HTTPFetcher{Server: u, Volume: "vol", Tokens: staticTokens("secret"), RetryFor: 500 * time.Millisecond, backoff: 10 * time.Millisecond,
				OnRetry: func(upload bool) {
					retries.Add(1)
					if upload != tt.upload {
						wrong.Add(1)
					}
				}}
			var err error
			if tt.upload {
				err = f.Upload(t.Context(), hash, chunk)
			} else {
				var got []byte
				got, err = f.Fetch(t.Context(), hash)
				if err == nil && !bytes.Equal(got, chunk) {
					t.Errorf("fetched %q", got)
				}
			}
			switch {
			case tt.wantRequests == 0:
				if !errors.Is(err, ErrTransferFailed) {
					t.Errorf("err = %v, want ErrTransferFailed", err)
				}
				// The cause is kept as text, not as an errno an adapter
				// would hand to the application in place of EIO.
				var errno syscall.Errno
				if errors.As(err, &errno) {
					t.Errorf("err %v wraps errno %v", err, errno)
				}
			case tt.status >= 400 && tt.status < 500:
				if err == nil || errors.Is(err, ErrTransferFailed) {
					t.Errorf("err = %v, want the refusal", err)
				}
			default:
				if err != nil {
					t.Errorf("err = %v", err)
				}
			}
			if tt.wantRequests > 0 && requests.Load() != tt.wantRequests {
				t.Errorf("%d requests, want %d", requests.Load(), tt.wantRequests)
			}
			// Renewing a refused token isn't a retry.
			wantRetries := requests.Load() - 1
			if tt.status == http.StatusUnauthorized {
				wantRetries--
			}
			if got := retries.Load(); got != wantRetries {
				t.Errorf("OnRetry was told of %d retries in %d requests", got, requests.Load())
			}
			if wrong.Load() != 0 {
				t.Errorf("OnRetry was told the wrong direction %d times", wrong.Load())
			}
		})
	}
}

func TestHTTPFetcherCorruptChunk(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set(chunkStatusHeader, "corrupt")
		http.Error(w, "The chunk failed its integrity check", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte("chunk content"))
	f := HTTPFetcher{Server: u, Volume: "vol", Tokens: staticTokens("secret"), RetryFor: time.Minute, backoff: 10 * time.Millisecond}
	start := time.Now()
	_, err = f.Fetch(t.Context(), hash)
	if !errors.Is(err, ErrCorruptChunk) {
		t.Errorf("err = %v, want ErrCorruptChunk", err)
	}
	if errors.Is(err, ErrTransferFailed) {
		t.Errorf("err = %v, which an adapter would map to a network error", err)
	}
	if strings.Contains(err.Error(), fmt.Sprintf("%x", hash)) {
		t.Errorf("err = %v names the chunk's hash", err)
	}
	if n := requests.Load(); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v", d)
	}
}

// corruptFetcher answers every fetch as the server does a chunk that
// failed its integrity check.
type corruptFetcher struct{}

func (corruptFetcher) Fetch(context.Context, [32]byte) ([]byte, error) {
	return nil, fmt.Errorf("fetching a chunk: %w", ErrCorruptChunk)
}

// wrongFetcher answers every fetch with bytes of the right length that
// don't match the hash.
type wrongFetcher struct{ length int }

func (f wrongFetcher) Fetch(context.Context, [32]byte) ([]byte, error) {
	return make([]byte, f.length), nil
}

// TestStoreRefusesMismatchedChunk checks a chunk that comes back as other
// bytes of its length fails with ErrChunkMismatch, which a sparse Working
// copy's recovery counts as lost (#371).
func TestStoreRefusesMismatchedChunk(t *testing.T) {
	c, _ := contentOf(pattern(10), 10)
	s, err := OpenStore(t.Context(), t.TempDir(), 1<<20, wrongFetcher{10}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetKey(testKey); err != nil {
		t.Fatal(err)
	}
	if _, err := NewFile(s, c).ReadAt(t.Context(), make([]byte, 10), 0); !errors.Is(err, ErrChunkMismatch) {
		t.Errorf("err = %v, want ErrChunkMismatch", err)
	}
}

func TestStoreLogsCorruptChunkOnce(t *testing.T) {
	c, _ := contentOf(pattern(10), 10)
	var logs bytes.Buffer
	s, err := OpenStore(t.Context(), t.TempDir(), 1<<20, corruptFetcher{}, slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetKey(testKey); err != nil {
		t.Fatal(err)
	}
	_, err = NewFile(s, c).ReadAt(t.Context(), make([]byte, 10), 0)
	if !errors.Is(err, ErrCorruptChunk) {
		t.Errorf("err = %v, want ErrCorruptChunk", err)
	}
	out := logs.String()
	if n := strings.Count(out, "failed its integrity check"); n != 1 {
		t.Errorf("logged %d times, want once:\n%s", n, out)
	}
	if strings.Contains(out, fmt.Sprintf("%x", c.Extents[0].Hash)) {
		t.Errorf("the log names the chunk's hash:\n%s", out)
	}
}

// fileOf is the file the chunk hash is cached in.
func (s *Store) fileOf(hash [32]byte) string {
	return s.path(s.keys.Load().name(hash))
}

// staticTokens hands out one token, and the same one again when it's
// refused, as a credential that can't be renewed.
type staticTokens string

func (s staticTokens) Token(context.Context) (string, error) { return string(s), nil }

func (s staticTokens) Refresh(context.Context, string) (string, error) { return string(s), nil }

// TestForgetSeen checks that after a Rollback a cached chunk still reads
// without a fetch, but isn't taken to be in the Volume until it's uploaded,
// or the server says the Volume has it (ADR 0027).
func TestForgetSeen(t *testing.T) {
	again := map[string]func(*Store, [32]byte, []byte) error{
		"uploaded again":         func(s *Store, h [32]byte, b []byte) error { return s.Put(h, b) },
		"the server says it has": func(s *Store, h [32]byte, _ []byte) error { s.Seen(h); return nil },
	}
	for name, see := range again {
		t.Run(name, func(t *testing.T) {
			s := openStore(t, t.TempDir(), 1<<20, nil) // nothing to fetch from
			b := []byte("a chunk")
			h := sha256.Sum256(b)
			if err := s.Put(h, b); err != nil {
				t.Fatal(err)
			}
			if !s.Has(h) {
				t.Fatal("a chunk just uploaded isn't seen")
			}
			s.ForgetSeen()
			if s.Has(h) {
				t.Error("the chunk is still taken to be in the Volume")
			}
			got := make([]byte, len(b))
			if n, err := s.ReadAt(t.Context(), Extent{Hash: h, Length: uint32(len(b))}, got, 0); err != nil || string(got[:n]) != string(b) {
				t.Errorf("reading it = %q, %v; want its content, from the cache", got[:n], err)
			}
			if s.Has(h) {
				t.Error("reading it from the cache says the Volume has it")
			}
			if err := see(s, h, b); err != nil {
				t.Fatal(err)
			}
			if !s.Has(h) {
				t.Error("the chunk still isn't seen")
			}
		})
	}
}

// heldFetcher holds each fetch until its context ends, then takes a moment
// to return.
type heldFetcher struct {
	started chan struct{}
	ended   atomic.Bool
}

func (h *heldFetcher) Fetch(ctx context.Context, _ [32]byte) ([]byte, error) {
	h.started <- struct{}{}
	<-ctx.Done()
	time.Sleep(50 * time.Millisecond)
	h.ended.Store(true)
	return nil, ctx.Err()
}

// TestStoreCloseStopsFetches checks that Close ends a fetch its reader has
// given up on, and returns only once it has stopped, that nothing is
// fetched afterwards, and that cached chunks stay for the next Store.
func TestStoreCloseStopsFetches(t *testing.T) {
	tests := []struct {
		name  string
		start func(ctx context.Context, s *Store, e Extent)
	}{
		{"a read's", func(ctx context.Context, s *Store, e Extent) { _, _ = s.ReadAt(ctx, e, make([]byte, 1), 0) }},
		{"readahead's", func(ctx context.Context, s *Store, e Extent) { s.readAhead(ctx, fileKey{}, nil, e) }},
		{"a prefetch's", func(ctx context.Context, s *Store, e Extent) { s.Prefetch(ctx, []Extent{e}) }},
		{"a wanted chunk's", func(ctx context.Context, s *Store, e Extent) { s.Want(ctx, e) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			h := &heldFetcher{started: make(chan struct{}, 10)}
			s := openStore(t, dir, 1<<20, h)
			kept := []byte("cached before")
			if err := s.Put(sha256.Sum256(kept), kept); err != nil {
				t.Fatal(err)
			}
			missing := Extent{Hash: sha256.Sum256([]byte("missing")), Length: 7}
			ctx, giveUp := context.WithCancel(t.Context())
			done := make(chan struct{})
			go func() {
				defer close(done)
				tt.start(ctx, s, missing)
			}()
			<-h.started
			giveUp()
			<-done
			if h.ended.Load() {
				t.Fatal("the fetch ended with its reader")
			}

			s.Close()
			if !h.ended.Load() {
				t.Error("Close returned with the fetch still running")
			}
			s.readAhead(t.Context(), fileKey{}, nil, missing)
			<-s.Prefetch(t.Context(), []Extent{missing}).Done()
			s.Want(t.Context(), missing)
			if _, err := s.ReadAt(t.Context(), missing, make([]byte, 1), 0); !errors.Is(err, ErrClosed) {
				t.Errorf("a read after Close: err = %v, want ErrClosed", err)
			}
			if n := len(h.started); n != 0 {
				t.Errorf("%d fetches started after Close", n)
			}

			next := openStore(t, dir, 1<<20, h)
			got := make([]byte, len(kept))
			if _, err := next.ReadAt(t.Context(), Extent{Hash: sha256.Sum256(kept), Length: uint32(len(kept))}, got, 0); err != nil || string(got) != string(kept) {
				t.Errorf("the next Store read %q, %v; want %q", got, err, kept)
			}
		})
	}
}

// TestStoreCheckCutShortKeepsTheChunk checks that a check of a cached chunk
// that Close cancels doesn't drop the chunk as damaged.
func TestStoreCheckCutShortKeepsTheChunk(t *testing.T) {
	s := openStore(t, t.TempDir(), 1<<20, &heldFetcher{started: make(chan struct{}, 1)})
	b := []byte("cached")
	hash := sha256.Sum256(b)
	if err := s.Put(hash, b); err != nil {
		t.Fatal(err)
	}
	k, err := s.key()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.check(ctx, k, k.name(hash), Extent{Hash: hash, Length: uint32(len(b))}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if !s.Has(hash) || s.Stats().Damaged != 0 {
		t.Errorf("Has = %t, Damaged = %d; want the chunk kept", s.Has(hash), s.Stats().Damaged)
	}
}

// listOf returns a GetExtentsResult of n one-byte extents, each named for
// its file and place, at Generation gen.
func listOf(id uint64, n int, gen uint64) *flarefsv1.GetExtentsResult {
	r := &flarefsv1.GetExtentsResult{Generation: gen, Size: uint64(n)}
	for i := range n {
		h := sha256.Sum256(binary.AppendUvarint(binary.AppendUvarint(nil, id), uint64(i)))
		r.Extents = append(r.Extents, &flarefsv1.Extent{Sha256: h[:], Length: 1})
	}
	return r
}

// openSet is a set of open files' IDs, for ExtentCache.SetOpen.
type openSet struct {
	mu  sync.Mutex
	ids map[uint64]bool
}

func (o *openSet) set(id uint64, open bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.ids == nil {
		o.ids = map[uint64]bool{}
	}
	o.ids[id] = open
}

func (o *openSet) open(id uint64) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.ids[id]
}

// mustGet gets the file's content, failing the test on an error.
func mustGet(t testing.TB, x *ExtentCache, id uint64) Content {
	t.Helper()
	c, err := x.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestExtentCacheStaysWithinItsLimit checks that the cache's estimate of
// its size stays within its limit, whether it holds many small lists or a
// few large ones, and that it keeps the latest.
func TestExtentCacheStaysWithinItsLimit(t *testing.T) {
	tests := []struct {
		name    string
		files   int
		extents int
		limit   int64
		// kept is how many of the latest lists fit.
		kept int
	}{
		{name: "many small files", files: 10_000, extents: 1, limit: listCost(1) * 100, kept: 100},
		{name: "a few large files", files: 20, extents: 5000, limit: 4 * listCost(5000), kept: 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeCaller{results: map[uint64]*flarefsv1.GetExtentsResult{}}
			for id := range uint64(tt.files) {
				f.results[id+1] = listOf(id+1, tt.extents, 1)
			}
			x := NewExtentCache(f, nil)
			x.limit = tt.limit
			for id := range uint64(tt.files) {
				if c := mustGet(t, x, id+1); len(c.Extents) != tt.extents {
					t.Fatalf("%d extents, want %d", len(c.Extents), tt.extents)
				}
				if n := x.estimate(); n > tt.limit {
					t.Fatalf("after %d files, the cache estimates it holds %d bytes, past its limit of %d", id+1, n, tt.limit)
				}
			}
			for id := range uint64(tt.files) {
				_, ok := x.Peek(id + 1)
				if want := int(id) >= tt.files-tt.kept; ok != want {
					t.Errorf("file %d of %d cached: %v, want %v", id+1, tt.files, ok, want)
				}
			}
		})
	}
}

// TestExtentCacheDropsLeastRecentlyUsed checks which list goes when the
// cache is full: the one least recently read or stored. A push saying a
// file changed isn't a use.
func TestExtentCacheDropsLeastRecentlyUsed(t *testing.T) {
	content := func(id uint64) []*flarefsv1.Change {
		return []*flarefsv1.Change{{Id: id, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT}}
	}
	tests := []struct {
		name string
		// between runs once files 1 to 3 are cached, before file 4 is.
		between func(t *testing.T, x *ExtentCache)
		dropped uint64
	}{
		{"none used since", func(*testing.T, *ExtentCache) {}, 1},
		{"the first read again", func(t *testing.T, x *ExtentCache) { mustGet(t, x, 1) }, 2},
		{"the first peeked at", func(_ *testing.T, x *ExtentCache) { x.Peek(1) }, 2},
		{"the first stored again", func(_ *testing.T, x *ExtentCache) {
			x.Put(1, Content{Generation: 2, Size: 1, Extents: []Extent{{Length: 1}}})
		}, 2},
		{"the first pushed", func(_ *testing.T, x *ExtentCache) { x.Apply(content(1)) }, 1},
		{"the second pushed and read", func(t *testing.T, x *ExtentCache) {
			x.Apply(content(2))
			mustGet(t, x, 2)
			mustGet(t, x, 1)
		}, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeCaller{results: map[uint64]*flarefsv1.GetExtentsResult{}}
			for id := range uint64(4) {
				f.results[id+1] = listOf(id+1, 1, 1)
			}
			x := NewExtentCache(f, nil)
			x.limit = 3 * listCost(1)
			for id := range uint64(3) {
				mustGet(t, x, id+1)
			}
			tt.between(t, x)
			mustGet(t, x, 4)
			for id := range uint64(4) {
				x.mu.Lock()
				_, ok := x.byID[id+1]
				x.mu.Unlock()
				if ok == (id+1 == tt.dropped) {
					t.Errorf("file %d cached: %v, want %v", id+1, ok, id+1 != tt.dropped)
				}
			}
			calls := f.calls
			mustGet(t, x, tt.dropped)
			if f.calls != calls+1 || !slices.Equal(f.since[calls:], []uint64{0}) {
				t.Errorf("reading the dropped list again asked since %v, want one call for the whole list", f.since[calls:])
			}
		})
	}
}

// TestExtentCacheKeepsOpenFiles checks that an open file's list stays
// however far past its limit the cache goes, and goes once the file is
// closed and room is needed.
func TestExtentCacheKeepsOpenFiles(t *testing.T) {
	const small, large = 1, 2
	f := &fakeCaller{results: map[uint64]*flarefsv1.GetExtentsResult{
		small: listOf(small, 1, 1),
		// Alone far past the limit.
		large: listOf(large, 1000, 1),
	}}
	for id := uint64(10); id < 20; id++ {
		f.results[id] = listOf(id, 1, 1)
	}
	var open openSet
	open.set(small, true)
	open.set(large, true)
	x := NewExtentCache(f, nil)
	x.SetOpen(open.open)
	x.limit = 2 * listCost(1)
	cached := func(id uint64) bool {
		x.mu.Lock()
		defer x.mu.Unlock()
		_, ok := x.byID[id]
		return ok
	}
	mustGet(t, x, small)
	mustGet(t, x, large)
	for id := uint64(10); id < 20; id++ {
		mustGet(t, x, id)
		if !cached(small) || !cached(large) {
			t.Fatalf("after file %d, the open files' lists cached: %v and %v, want both", id, cached(small), cached(large))
		}
	}
	// The open files' lists count, and take all the room.
	if n, want := x.estimate(), listCost(1)+listCost(1000); n != want {
		t.Errorf("the cache estimates %d bytes, want %d, the open files' lists", n, want)
	}
	if cached(19) {
		t.Error("the latest closed file's list stayed, past the limit")
	}

	// Closing the large file makes room by dropping it at once.
	open.set(large, false)
	x.Closed(large)
	if cached(large) {
		t.Error("the large file's list stayed once it was closed, past the limit")
	}
	if n := x.estimate(); n != listCost(1) {
		t.Errorf("the cache estimates %d bytes once the large file is closed, want %d, the small one's", n, listCost(1))
	}
	if !cached(small) {
		t.Error("the open file's list went when another was closed")
	}

	// Closed with room to spare, a list stays until room is needed.
	open.set(small, false)
	x.Closed(small)
	if !cached(small) {
		t.Error("the small file's list went once it was closed, with room to spare")
	}
	mustGet(t, x, 18)
	mustGet(t, x, 17)
	if cached(small) {
		t.Error("the small file's list stayed once room was needed")
	}
}

// TestExtentCacheRestoresByLastUse checks that lists set aside while their
// files were open go back among the rest in the order they were last used,
// whichever file is closed first.
func TestExtentCacheRestoresByLastUse(t *testing.T) {
	const older, newer = 1, 2
	tests := []struct {
		name   string
		closes []uint64
	}{
		{"the older closed first", []uint64{older, newer}},
		{"the newer closed first", []uint64{newer, older}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeCaller{results: map[uint64]*flarefsv1.GetExtentsResult{}}
			for id := range uint64(4) {
				f.results[id+1] = listOf(id+1, 1, 1)
			}
			var open openSet
			open.set(older, true)
			open.set(newer, true)
			x := NewExtentCache(f, nil)
			x.SetOpen(open.open)
			x.limit = 2 * listCost(1)
			mustGet(t, x, older)
			mustGet(t, x, newer)
			// Past the limit: both are set aside, and file 3 goes.
			mustGet(t, x, 3)
			for _, id := range tt.closes {
				open.set(id, false)
				x.Closed(id)
			}
			mustGet(t, x, 4)
			x.mu.Lock()
			_, keptOlder := x.byID[older]
			_, keptNewer := x.byID[newer]
			x.mu.Unlock()
			if keptOlder || !keptNewer {
				t.Errorf("the older list kept: %v, and the newer: %v; want only the newer", keptOlder, keptNewer)
			}
		})
	}
}

// TestExtentCacheDroppedDuringCall checks that a call under way when its
// file's list is dropped still answers every Get waiting for it, with the
// content it fetched.
func TestExtentCacheDroppedDuringCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const id = 7
		var gen atomic.Uint64
		g := &gatedCaller{gate: make(chan struct{}), result: func() *flarefsv1.GetExtentsResult {
			return listOf(id, 3, gen.Add(1))
		}}
		x := NewExtentCache(g, nil)
		x.limit = listCost(3)
		close(g.gate)
		mustGet(t, x, id)
		if len(x.Held(id).Extents) != 3 {
			t.Fatal("the list wasn't held before the call")
		}
		x.Apply([]*flarefsv1.Change{{Id: id, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT}})
		g.gate = make(chan struct{})
		got := make(chan Content, 2)
		for range 2 {
			go func() {
				c, err := x.Get(t.Context(), id)
				if err != nil {
					t.Error(err)
				}
				got <- c
			}()
		}
		synctest.Wait()
		// Another list takes the cache past its limit.
		x.Put(8, Content{Generation: 1, Size: 3, Extents: make([]Extent, 3)})
		if len(x.Held(id).Extents) > 0 {
			t.Error("the list was still held after another took its room")
		}
		close(g.gate)
		for range 2 {
			if c := <-got; c.Generation != 2 || len(c.Extents) != 3 {
				t.Errorf("Generation %d of %d extents, want Generation 2 of 3", c.Generation, len(c.Extents))
			}
		}
		if n := g.calls.Load(); n != 2 {
			t.Errorf("%d calls, want 2", n)
		}
	})
}

// TestExtentCacheLimitRaces reads, opens, closes and drops at once, for the
// race detector.
func TestExtentCacheLimitRaces(t *testing.T) {
	f := &fakeCaller{results: map[uint64]*flarefsv1.GetExtentsResult{}}
	for id := range uint64(50) {
		f.results[id] = listOf(id, 1+int(id%4), 1)
	}
	var open openSet
	x := NewExtentCache(f, nil)
	x.SetOpen(open.open)
	x.limit = 10 * listCost(1)
	var wg sync.WaitGroup
	for w := range uint64(8) {
		wg.Go(func() {
			for i := range uint64(500) {
				id := (w*31 + i*7) % 50
				switch i % 5 {
				case 0:
					open.set(id, true)
				case 1:
					open.set(id, false)
					x.Closed(id)
				case 2:
					x.Apply([]*flarefsv1.Change{{Id: id, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT}})
				default:
					if c, err := x.Get(t.Context(), id); err != nil {
						t.Error(err)
					} else if len(c.Extents) != 1+int(id%4) {
						t.Errorf("file %d has %d extents, want %d", id, len(c.Extents), 1+id%4)
					}
				}
				if i == 250 && w == 0 {
					x.Reset()
				}
			}
		})
	}
	wg.Wait()
	for id := range uint64(50) {
		open.set(id, false)
		x.Closed(id)
	}
	if n := x.estimate(); n > x.limit {
		t.Errorf("the cache estimates %d bytes with nothing open, past its limit of %d", n, x.limit)
	}
}

// newLimit returns a SharedLimit for the tests' Stores to share.
func newLimit(t *testing.T, limit int64) *SharedLimit {
	t.Helper()
	l, err := NewSharedLimit(limit)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// joinLimit opens a Store in dir that shares l, with a key of its own made
// from key.
func joinLimit(t *testing.T, l *SharedLimit, dir string, key byte) *Store {
	t.Helper()
	s, err := l.OpenStore(t.Context(), dir, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetKey(bytes.Repeat([]byte{key}, KeyLength)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.background.Wait)
	return s
}

// putNumbered puts numbered chunk i, of n bytes, in s and returns its hash.
func putNumbered(t *testing.T, s *Store, i, n int) [32]byte {
	t.Helper()
	b, e := numbered(i, n)
	if err := s.Put(e.Hash, b); err != nil {
		t.Fatal(err)
	}
	return e.Hash
}

// TestSharedLimitEvictsAcrossStores checks that Stores sharing a limit drop
// the chunk read least recently in any of them, whichever is written to.
func TestSharedLimitEvictsAcrossStores(t *testing.T) {
	const size = 100
	l := newLimit(t, 3*(size+sealOverhead))
	a, b := joinLimit(t, l, t.TempDir(), 1), joinLimit(t, l, t.TempDir(), 2)
	a0 := putNumbered(t, a, 0, size)
	b1 := putNumbered(t, b, 1, size)
	a2 := putNumbered(t, a, 2, size)
	// Reading the oldest leaves b's as the next to go.
	mustRead(t, a, Extent{Hash: a0, Length: size}, firstOf(numbered(0, size)))
	b3 := putNumbered(t, b, 3, size)
	b4 := putNumbered(t, b, 4, size)
	for _, c := range []struct {
		name string
		s    *Store
		hash [32]byte
		want bool
	}{
		{"a's chunk 0, read since", a, a0, true},
		{"b's chunk 1", b, b1, false},
		{"a's chunk 2", a, a2, false},
		{"b's chunk 3", b, b3, true},
		{"b's chunk 4", b, b4, true},
	} {
		if got := c.s.Has(c.hash); got != c.want {
			t.Errorf("%s: cached %t, want %t", c.name, got, c.want)
		}
		if _, err := os.Stat(c.s.fileOf(c.hash)); (err == nil) != c.want {
			t.Errorf("%s: its file: %v, want it kept %t", c.name, err, c.want)
		}
	}
	const sealed, limit = size + sealOverhead, 3 * (size + sealOverhead)
	if got, want := a.Stats(), (StoreStats{Hits: 1, Evictions: 1, Used: sealed, Limit: limit}); got != want {
		t.Errorf("a's Stats() = %+v, want %+v", got, want)
	}
	if got, want := b.Stats(), (StoreStats{Evictions: 1, Used: 2 * sealed, Limit: limit}); got != want {
		t.Errorf("b's Stats() = %+v, want %+v", got, want)
	}
}

func firstOf(b []byte, _ Extent) []byte { return b }

// TestSharedLimitJoinedWhenFull checks that a Store that joins a limit its
// others already fill puts its chunks among theirs by when each was last
// read, and that the oldest of them all go.
func TestSharedLimitJoinedWhenFull(t *testing.T) {
	const size = 100
	// b's folder, from a run before, whose chunks were last read 3 hours ago
	// and just now, going by their files' times.
	dir := t.TempDir()
	before := joinLimit(t, newLimit(t, 1<<20), dir, 2)
	bOld, bNew := putNumbered(t, before, 10, size), putNumbered(t, before, 11, size)
	before.Close()
	now := time.Now()
	setFileTime(t, before, bOld, now.Add(-3*time.Hour))

	// a's were last read 4 and 2 hours ago, and one since it opened.
	dirA := t.TempDir()
	before = joinLimit(t, newLimit(t, 1<<20), dirA, 1)
	a0, a1, a2 := putNumbered(t, before, 0, size), putNumbered(t, before, 1, size), putNumbered(t, before, 2, size)
	before.Close()
	setFileTime(t, before, a0, now.Add(-4*time.Hour))
	setFileTime(t, before, a1, now.Add(-2*time.Hour))
	setFileTime(t, before, a2, now.Add(-5*time.Hour))
	l := newLimit(t, 3*(size+sealOverhead))
	a := joinLimit(t, l, dirA, 1)
	mustRead(t, a, Extent{Hash: a2, Length: size}, firstOf(numbered(2, size)))

	b := joinLimit(t, l, dir, 2)
	for _, c := range []struct {
		name string
		s    *Store
		hash [32]byte
		want bool
	}{
		{"a's, read 4 hours ago", a, a0, false},
		{"b's, read 3 hours ago", b, bOld, false},
		{"a's, read 2 hours ago", a, a1, true},
		{"a's, read since it opened", a, a2, true},
		{"b's, read last", b, bNew, true},
	} {
		if got := c.s.Has(c.hash); got != c.want {
			t.Errorf("%s: cached %t, want %t", c.name, got, c.want)
		}
	}
	// The next to go is the oldest of both, then the one read before b joined.
	putNumbered(t, b, 12, size)
	if a.Has(a1) || !a.Has(a2) || !b.Has(bNew) {
		t.Error("the next chunk to go wasn't the one read 2 hours ago")
	}
	mustRead(t, a, Extent{Hash: a2, Length: size}, firstOf(numbered(2, size)))
	putNumbered(t, b, 13, size)
	if !a.Has(a2) || b.Has(bNew) {
		t.Error("a chunk that joined outlived one read since")
	}
}

// setFileTime sets when the chunk's file says it was last read.
func setFileTime(t *testing.T, s *Store, hash [32]byte, at time.Time) {
	t.Helper()
	if err := os.Chtimes(s.fileOf(hash), at, at); err != nil {
		t.Fatal(err)
	}
}

// filesIn returns how many files dirs hold, and their bytes.
func filesIn(t *testing.T, dirs ...string) (n int, size int64) {
	t.Helper()
	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			n++
			size += info.Size()
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return n, size
}

// TestSharedLimitAfterRestart checks that Stores opened again after a restart
// still keep the total under the limit, dropping the chunks read longest ago
// whichever Store they're in, also if the limit is smaller now.
func TestSharedLimitAfterRestart(t *testing.T) {
	const size, sealed, each = 100, 100 + sealOverhead, 4
	dirs := []string{t.TempDir(), t.TempDir(), t.TempDir()}
	open := func(limit int64) []*Store {
		l := newLimit(t, limit)
		var stores []*Store
		for i, dir := range dirs {
			stores = append(stores, joinLimit(t, l, dir, byte(i+1)))
		}
		return stores
	}
	stores := open(int64(len(dirs)) * each * sealed)
	now := time.Now()
	// In turn, so each Store has chunks of every age: number 0 the oldest.
	var hashes [][32]byte
	for i := range len(dirs) * each {
		s := stores[i%len(dirs)]
		hashes = append(hashes, putNumbered(t, s, i, size))
		setFileTime(t, s, hashes[i], now.Add(time.Duration(i-100)*time.Minute))
	}
	for _, s := range stores {
		s.Close()
	}

	for _, keep := range []int{12, 7, 5} {
		limit := int64(keep*sealed + sealed/2)
		stores = open(limit)
		if n, used := filesIn(t, dirs...); n != keep || used > limit {
			t.Errorf("limit of %d: %d files of %d bytes on disk, want %d files", limit, n, used, keep)
		}
		for i, h := range hashes {
			if got, want := stores[i%len(dirs)].Has(h), i >= len(hashes)-keep; got != want {
				t.Errorf("limit of %d: chunk %d cached %t, want %t", limit, i, got, want)
			}
		}
		for _, s := range stores {
			s.Close()
		}
	}
}

// TestSharedLimitClose checks that a closed Store's chunks no longer count
// towards the limit, and that the others leave its files alone.
func TestSharedLimitClose(t *testing.T) {
	const size = 100
	l := newLimit(t, 2*(size+sealOverhead))
	dir := t.TempDir()
	a, b := joinLimit(t, l, dir, 1), joinLimit(t, l, t.TempDir(), 2)
	a0 := putNumbered(t, a, 0, size)
	a.Close()
	b1, b2 := putNumbered(t, b, 1, size), putNumbered(t, b, 2, size)
	if !b.Has(b1) || !b.Has(b2) {
		t.Error("a closed Store's chunk still takes room")
	}
	if _, err := os.Stat(a.fileOf(a0)); err != nil {
		t.Errorf("a closed Store's file: %v", err)
	}
	// Its folder can join again, where its chunk is now the oldest.
	again := joinLimit(t, l, dir, 1)
	if again.Has(a0) || !b.Has(b1) || !b.Has(b2) {
		t.Error("the chunk read longest ago wasn't the one to go")
	}
}

// TestSharedLimitKeepsStoresApart checks that a chunk in one Store is never
// found through another that shares its limit (ADR 0018), and that dropping
// one Store's copy leaves the other's.
func TestSharedLimitKeepsStoresApart(t *testing.T) {
	const size = 100
	// With the same key, their names for a chunk are the same too, so only
	// their indexes and folders keep them apart.
	l := newLimit(t, 1<<20)
	same, sameToo := joinLimit(t, l, t.TempDir(), 1), joinLimit(t, l, t.TempDir(), 1)
	if h := putNumbered(t, same, 0, size); sameToo.Has(h) {
		t.Error("Has finds a chunk of another Store with the same key")
	}

	l = newLimit(t, 2*(size+sealOverhead))
	a, b := joinLimit(t, l, t.TempDir(), 1), joinLimit(t, l, t.TempDir(), 2)
	h := putNumbered(t, a, 0, size)
	if b.Has(h) {
		t.Error("Has finds another Store's chunk")
	}
	if _, err := b.Read(t.Context(), h); !errors.Is(err, ErrNotCached) {
		t.Errorf("Read of another Store's chunk: err = %v, want ErrNotCached", err)
	}
	if a.fileOf(h) == b.fileOf(h) || filepath.Base(a.fileOf(h)) == filepath.Base(b.fileOf(h)) {
		t.Error("both Stores name the chunk's file the same")
	}
	putNumbered(t, b, 0, size)
	putNumbered(t, b, 1, size) // drops a's copy
	if a.Has(h) || !b.Has(h) {
		t.Errorf("cached in a %t and in b %t, want only in b", a.Has(h), b.Has(h))
	}
}

// TestSharedLimitMakesRoomOnAFullDisk checks that a Store writing to a full
// disk makes room with the least recently read chunks of the Stores that
// share its limit, down to 64 MiB between them.
func TestSharedLimitMakesRoomOnAFullDisk(t *testing.T) {
	const size = 1 << 20
	d := useFaultyDisk(t)
	l := newLimit(t, 1<<30)
	a, b := joinLimit(t, l, t.TempDir(), 1), joinLimit(t, l, t.TempDir(), 2)
	// Neither holds 64 MiB of its own, but together they hold more.
	var held [][32]byte
	for i := range 40 {
		held = append(held, putNumbered(t, a, i, size))
	}
	for i := range 30 {
		putNumbered(t, b, 100+i, size)
	}
	full := int64(70 * (size + sealOverhead))
	d.failUnless(errDiskFull, func(n int) bool { return a.Stats().Used+b.Stats().Used+int64(n) <= full })
	added := putNumbered(t, b, 200, size)
	if !b.Has(added) {
		t.Error("the new chunk isn't cached")
	}
	for i, h := range held {
		// Two go, as a chunk needs a little more room than its file.
		if got, want := a.Has(h), i >= 2; got != want {
			t.Errorf("a's chunk %d: cached %t, want %t", i, got, want)
		}
	}
	if got := a.Stats().Evictions; got != 2 {
		t.Errorf("a counted %d evictions, want 2", got)
	}
	if got := b.Stats().Evictions; got != 0 {
		t.Errorf("b counted %d evictions, want 0", got)
	}

	// While nothing helps, they stop dropping chunks at 64 MiB.
	d.fail(errDiskFull)
	for i := range 5 {
		c, e := numbered(300+i, size)
		if err := b.Put(e.Hash, c); err == nil {
			t.Fatal("a chunk was written to a full disk")
		}
	}
	if got, want := a.Stats().Used+b.Stats().Used, int64(64*(size+sealOverhead)); got != want {
		t.Errorf("the Stores hold %d bytes on a disk that stays full, want %d", got, want)
	}
}

// TestSharedLimitMakesRoomPastAnothersStuckFile checks that a file that can't
// be removed, in one Store, doesn't keep the others that share its limit from
// making room.
func TestSharedLimitMakesRoomPastAnothersStuckFile(t *testing.T) {
	const size, sealed = 1 << 20, 1<<20 + sealOverhead
	d := useFaultyDisk(t)
	l := newLimit(t, 1<<30)
	a, b := joinLimit(t, l, t.TempDir(), 1), joinLimit(t, l, t.TempDir(), 2)
	stuck := putNumbered(t, a, 0, size)
	var held [][32]byte
	for i := range 69 {
		held = append(held, putNumbered(t, b, 100+i, size))
	}
	// No system removes a folder that isn't empty.
	if err := os.Remove(a.fileOf(stuck)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(a.fileOf(stuck), "in the way"), 0o700); err != nil {
		t.Fatal(err)
	}
	d.failUnless(errDiskFull, func(n int) bool { return a.Stats().Used+b.Stats().Used+int64(n) <= 70*sealed })
	if added := putNumbered(t, b, 200, size); !b.Has(added) {
		t.Error("the new chunk isn't cached")
	}
	if !a.Has(stuck) || a.Stats().Used != sealed {
		t.Error("the chunk whose file couldn't be removed isn't counted any more")
	}
	for i, h := range held {
		if got, want := b.Has(h), i >= 2; got != want {
			t.Errorf("chunk %d: cached %t, want %t", i, got, want)
		}
	}
}

// TestSharedLimitConcurrently reads and writes several Stores that share a
// limit too small for them at once, while another joins and leaves. It's for
// the race detector, and checks that every read is right and that the Stores
// agree with their folders at the end.
func TestSharedLimitConcurrently(t *testing.T) {
	const size, count, rounds = 1000, 12, 60
	limit := int64(10 * (size + sealOverhead))
	l := newLimit(t, limit)
	var chunks [][]byte
	var extents []Extent
	for i := range count {
		b, e := numbered(i, size)
		chunks, extents = append(chunks, b), append(extents, e)
	}
	open := func(dir string, key byte) (*Store, error) {
		s, err := l.OpenStore(t.Context(), dir, newFakeFetcher(chunks...), nil)
		if err != nil {
			return nil, err
		}
		return s, s.SetKey(bytes.Repeat([]byte{key}, KeyLength))
	}
	dirs := []string{t.TempDir(), t.TempDir(), t.TempDir()}
	var stores []*Store
	for i, dir := range dirs {
		s, err := open(dir, byte(i+1))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.background.Wait)
		stores = append(stores, s)
	}
	// Windows refuses to remove or replace a file while a read has it open, so
	// there an evicted chunk's file can stay, and a write can fail.
	// It says so with ERROR_ACCESS_DENIED or ERROR_SHARING_VIOLATION.
	windows := runtime.GOOS == "windows"
	inUse := func(err error) bool {
		return windows && (errors.Is(err, syscall.Errno(5)) || errors.Is(err, syscall.Errno(32)))
	}
	var wg sync.WaitGroup
	for i, s := range stores {
		for w := range 3 {
			wg.Go(func() {
				got := make([]byte, size)
				for r := range rounds {
					n := (r*(w+1) + i) % count
					e, want := extents[n], chunks[n]
					switch w {
					case 0:
						if err := s.Put(e.Hash, want); err != nil && !inUse(err) {
							t.Errorf("putting chunk %d: %v", n, err)
						}
					case 1:
						// Evicted twice while it was being read is no fault.
						if _, err := s.ReadAt(t.Context(), e, got, 0); err != nil {
							if !inUse(err) && !strings.Contains(err.Error(), "keeps being evicted") {
								t.Errorf("reading chunk %d: %v", n, err)
							}
						} else if !bytes.Equal(got, want) {
							t.Errorf("read the wrong bytes for chunk %d", n)
						}
					case 2:
						if b, err := s.Read(t.Context(), e.Hash); err == nil && !bytes.Equal(b, want) {
							t.Errorf("read the wrong bytes for chunk %d by its hash", n)
						} else if err != nil && !inUse(err) && !errors.Is(err, ErrNotCached) {
							t.Errorf("reading chunk %d by its hash: %v", n, err)
						}
					}
				}
			})
		}
	}
	joining := t.TempDir()
	wg.Go(func() {
		for r := range rounds / 4 {
			s, err := open(joining, 9)
			if err != nil {
				t.Errorf("joining: %v", err)
				return
			}
			if err := s.Put(extents[r%count].Hash, chunks[r%count]); err != nil {
				t.Errorf("putting a chunk in the Store that joined: %v", err)
			}
			s.Close()
		}
	})
	wg.Wait()
	var used int64
	for i, s := range stores {
		s.background.Wait()
		st := s.Stats()
		used += st.Used
		// It can hold less: a chunk that two writers put at once, and that was
		// evicted between them, is counted without its file until it's read.
		if _, onDisk := filesIn(t, dirs[i]); !windows && onDisk > st.Used {
			t.Errorf("Store %d counts %d bytes, but its folder holds %d", i, st.Used, onDisk)
		}
		if st.Damaged != 0 {
			t.Errorf("Store %d dropped %d chunks as damaged", i, st.Damaged)
		}
	}
	// On Windows, the files that couldn't be removed are counted, and can come to
	// more than the limit.
	if used == 0 || !windows && used > limit {
		t.Errorf("the Stores hold %d bytes, want some, within the limit of %d", used, limit)
	}
}

// TestStoreRead checks reads that know only a chunk's hash: the size comes
// from what's stored, and a chunk that can't be used is dropped and reported
// as missing.
func TestStoreRead(t *testing.T) {
	const size = 1234
	tests := []struct {
		name string
		// put puts a chunk under the hash numbered chunk 0 has, or doesn't.
		put     func(t *testing.T, s *Store, hash [32]byte)
		found   bool
		damaged uint64
	}{
		{"cached", func(t *testing.T, s *Store, _ [32]byte) { putNumbered(t, s, 0, size) }, true, 0},
		{"missing", func(*testing.T, *Store, [32]byte) {}, false, 0},
		{"damaged", func(t *testing.T, s *Store, hash [32]byte) {
			putNumbered(t, s, 0, size)
			b, err := os.ReadFile(s.fileOf(hash))
			if err != nil {
				t.Fatal(err)
			}
			b[len(b)/2] ^= 1
			if err := os.WriteFile(s.fileOf(hash), b, 0o600); err != nil {
				t.Fatal(err)
			}
		}, false, 1},
		// It opens, but isn't what its name says.
		{"wrong", func(t *testing.T, s *Store, hash [32]byte) {
			other, _ := numbered(1, size)
			if err := s.Put(hash, other); err != nil {
				t.Fatal(err)
			}
		}, false, 1},
	}
	for _, tt := range tests {
		for _, restart := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/restart=%t", tt.name, restart), func(t *testing.T) {
				want, e := numbered(0, size)
				dir := t.TempDir()
				s := joinLimit(t, newLimit(t, 1<<20), dir, 1)
				tt.put(t, s, e.Hash)
				if restart {
					s.Close()
					s = joinLimit(t, newLimit(t, 1<<20), dir, 1)
				}
				got, err := s.Read(t.Context(), e.Hash)
				if tt.found {
					if err != nil || !bytes.Equal(got, want) {
						t.Errorf("Read = %d bytes, %v; want the chunk's %d", len(got), err, size)
					}
				} else if !errors.Is(err, ErrNotCached) {
					t.Errorf("Read: err = %v, want ErrNotCached", err)
				}
				if s.Has(e.Hash) != tt.found {
					t.Errorf("Has = %t after the read, want %t", !tt.found, tt.found)
				}
				st := s.Stats()
				if hit := st.Hits == 1; hit != tt.found || st.Damaged != tt.damaged {
					t.Errorf("%d hits and %d damaged, want a hit %t and %d damaged", st.Hits, st.Damaged, tt.found, tt.damaged)
				}
			})
		}
	}
}

// TestStoreReadOrdersEviction checks that a read by hash alone keeps its
// chunk from being the next dropped, now and after a restart.
func TestStoreReadOrdersEviction(t *testing.T) {
	const size, sealed = 100, 100 + sealOverhead
	dir := t.TempDir()
	s := joinLimit(t, newLimit(t, 2*sealed), dir, 1)
	first, second := putNumbered(t, s, 0, size), putNumbered(t, s, 1, size)
	s.Close()
	setFileTime(t, s, first, time.Now().Add(-3*time.Hour))
	setFileTime(t, s, second, time.Now().Add(-2*time.Hour))

	s = joinLimit(t, newLimit(t, 2*sealed), dir, 1)
	if _, err := s.Read(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	s.Close()
	// Room for one: the one just read.
	s = joinLimit(t, newLimit(t, sealed), dir, 1)
	if !s.Has(first) || s.Has(second) {
		t.Errorf("after a restart, cached %t and %t; want only the first, read last", s.Has(first), s.Has(second))
	}
	s.Close()

	s = joinLimit(t, newLimit(t, 2*sealed), t.TempDir(), 1)
	putNumbered(t, s, 0, size)
	putNumbered(t, s, 1, size)
	if _, err := s.Read(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	putNumbered(t, s, 2, size)
	if !s.Has(first) || s.Has(second) {
		t.Errorf("cached %t and %t; want only the first, read last", s.Has(first), s.Has(second))
	}
}

// lockedFiles stands in for what keeps chunks' files from being deleted, such
// as another program that has them open on Windows.
type lockedFiles struct {
	mu     sync.Mutex
	locked map[string]bool
	// all is set if no file can be deleted.
	all bool
	// failed counts the tries to delete each file that failed.
	failed map[string]int
}

// useLockedFiles has every Store delete its chunks' files through the
// lockedFiles it returns. Call it before opening the Store.
func useLockedFiles(t *testing.T) *lockedFiles {
	t.Helper()
	l := &lockedFiles{locked: map[string]bool{}, failed: map[string]int{}}
	deleteFile = l.delete
	t.Cleanup(func() { deleteFile = os.Remove })
	return l
}

func (l *lockedFiles) delete(path string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.all || l.locked[path] {
		l.failed[path]++
		return &fs.PathError{Op: "remove", Path: path, Err: fs.ErrPermission}
	}
	return os.Remove(path)
}

// lock keeps the chunk's file in s from being deleted, and unlock lets it be.
func (l *lockedFiles) lock(s *Store, e Extent) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.locked[s.fileOf(e.Hash)] = true
}

func (l *lockedFiles) unlock(s *Store, e Extent) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.locked, s.fileOf(e.Hash))
}

// tries returns how many tries to delete a file have failed.
func (l *lockedFiles) tries() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	var n int
	for _, f := range l.failed {
		n += f
	}
	return n
}

// fillNumbered puts numbered chunks first to first+n-1, of size bytes each, in
// s, and returns their extents.
func fillNumbered(t *testing.T, s *Store, first, n, size int) []Extent {
	t.Helper()
	extents := make([]Extent, n)
	for i := range extents {
		var b []byte
		b, extents[i] = numbered(first+i, size)
		if err := s.Put(extents[i].Hash, b); err != nil {
			t.Fatal(err)
		}
	}
	return extents
}

// readNumbered reads numbered chunk i, of size bytes, through s, whose
// Fetcher is f, and checks its bytes.
func readNumbered(t *testing.T, s *Store, f *fakeFetcher, i, size int) Extent {
	t.Helper()
	b, e := numbered(i, size)
	f.mu.Lock()
	f.chunks[e.Hash] = b
	f.mu.Unlock()
	mustRead(t, s, e, b)
	return e
}

// checkCounted checks that s counts want chunks of size bytes, and that its
// folder holds just those.
func checkCounted(t *testing.T, s *Store, want, size int) {
	t.Helper()
	n, onDisk := filesIn(t, s.dir)
	if used := s.Stats().Used; n != want || onDisk != used || used != int64(want)*int64(size+sealOverhead) {
		t.Errorf("counts %d bytes, and holds %d in %d files; want %d files, all counted", used, onDisk, n, want)
	}
}

// TestStoreEvictsPastStuckFiles checks that chunks whose files can't be
// deleted stay counted, and that the cache keeps to its limit by evicting the
// others instead (#956).
func TestStoreEvictsPastStuckFiles(t *testing.T) {
	const size, limit, stuck = 100, 50, 20
	l := useLockedFiles(t)
	f := newFakeFetcher()
	s := openStore(t, t.TempDir(), limit*(size+sealOverhead), f)
	var logs bytes.Buffer
	s.log = slog.New(slog.NewTextHandler(&logs, nil))
	held := fillNumbered(t, s, 0, limit, size)
	for _, e := range held[:stuck] {
		l.lock(s, e)
	}
	for i := range 100 {
		readNumbered(t, s, f, 1000+i, size)
		n, _ := filesIn(t, s.dir)
		// One eviction gives up after 16, and the next gets past them.
		if n > limit+1 {
			t.Fatalf("%d chunks on disk after %d reads, want at most %d", n, i+1, limit+1)
		}
		checkCounted(t, s, n, size)
	}
	checkCounted(t, s, limit, size)
	for i, e := range held {
		if got, want := s.Has(e.Hash), i < stuck; got != want {
			t.Errorf("chunk %d: cached %t, want %t", i, got, want)
		}
	}
	if got := s.Stats().Evictions; got != 100 {
		t.Errorf("counted %d evictions, want 100", got)
	}
	if n := strings.Count(logs.String(), "level=WARN"); n != stuck {
		t.Errorf("logged %d warnings, want one for each of the %d stuck files", n, stuck)
	}
	// A stuck chunk's file is as good as any other.
	for i, e := range held[:stuck] {
		mustRead(t, s, e, firstOf(numbered(i, size)))
		if n := f.count(e.Hash); n != 0 {
			t.Errorf("stuck chunk %d was downloaded %d times, want 0", i, n)
		}
	}
}

// TestStoreReadsWhenEveryFileIsStuck checks that reads work, and that the
// cache counts what it holds, when stuck files leave no room for anything else.
func TestStoreReadsWhenEveryFileIsStuck(t *testing.T) {
	const size, limit = 100, 50
	for _, tt := range []struct {
		name string
		// all is set if the new chunks' files are stuck too.
		all  bool
		want int
	}{
		{"the files it held", false, limit},
		{"new files too", true, limit + 100},
	} {
		t.Run(tt.name, func(t *testing.T) {
			l := useLockedFiles(t)
			f := newFakeFetcher()
			s := openStore(t, t.TempDir(), limit*(size+sealOverhead), f)
			for _, e := range fillNumbered(t, s, 0, limit, size) {
				l.lock(s, e)
			}
			l.all = tt.all
			for i := range 100 {
				readNumbered(t, s, f, 1000+i, size)
			}
			checkCounted(t, s, tt.want, size)
		})
	}
}

// TestStoreDownloadsOnceWithNoRoom checks that small reads of chunks that stuck
// files leave no room for download each once, as they do when it can't be
// written to disk.
func TestStoreDownloadsOnceWithNoRoom(t *testing.T) {
	const size, limit = 100, 10
	l := useLockedFiles(t)
	content := pattern(4 * size)
	c, chunks := contentOf(content, size, size, size, size)
	f := newFakeFetcher(chunks...)
	s := openStore(t, t.TempDir(), limit*(size+sealOverhead), f)
	for _, e := range fillNumbered(t, s, 1000, limit, size) {
		l.lock(s, e)
	}
	if got := readAll(t, NewFile(s, c)); !bytes.Equal(got, content) {
		t.Error("read the wrong bytes")
	}
	for i, e := range c.Extents {
		if n := f.count(e.Hash); n != 1 {
			t.Errorf("chunk %d was downloaded %d times, want 1", i, n)
		}
	}
	s.background.Wait()
	checkCounted(t, s, limit, size)
}

// TestStoreConcurrentReadsWithStuckFiles checks that reads that leave each
// other no room, as stuck files take all but one chunk's worth, still work.
func TestStoreConcurrentReadsWithStuckFiles(t *testing.T) {
	const size, limit = 100, 10
	l := useLockedFiles(t)
	f := newFakeFetcher()
	s := openStore(t, t.TempDir(), limit*(size+sealOverhead), f)
	for _, e := range fillNumbered(t, s, 0, limit-1, size) {
		l.lock(s, e)
	}
	chunks, extents := make([][]byte, 200), make([]Extent, 200)
	for i := range chunks {
		chunks[i], extents[i] = numbered(1000+i, size)
		f.chunks[extents[i].Hash] = chunks[i]
	}
	var wg sync.WaitGroup
	for i, e := range extents {
		wg.Go(func() {
			got := make([]byte, size)
			if _, err := s.ReadAt(t.Context(), e, got, 0); err != nil {
				t.Errorf("reading chunk %d: %v", i, err)
			} else if !bytes.Equal(got, chunks[i]) {
				t.Errorf("read the wrong bytes for chunk %d", i)
			}
		})
	}
	wg.Wait()
	checkCounted(t, s, limit, size)
}

// TestStoreLeavesAStuckFileAlone checks how often eviction tries to delete
// stuck files: 16 of them at most each time, each again only after a minute.
// One that can be deleted by then goes in its turn.
func TestStoreLeavesAStuckFileAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const size, limit, stuck = 100, 50, 20
		l := useLockedFiles(t)
		f := newFakeFetcher()
		s := openStore(t, t.TempDir(), limit*(size+sealOverhead), f)
		var logs bytes.Buffer
		s.log = slog.New(slog.NewTextHandler(&logs, nil))
		held := fillNumbered(t, s, 0, limit, size)
		for _, e := range held[:stuck] {
			l.lock(s, e)
		}
		steps := []struct {
			name string
			wait time.Duration
			// tries is how many tries have failed by then, and chunks how many
			// are cached.
			tries, chunks int
		}{
			{"the first eviction", 0, 16, limit + 1},
			{"the next, past those", 0, 20, limit},
			{"another", 0, 20, limit},
			{"just before a minute", time.Minute - time.Second, 20, limit},
			{"at a minute", time.Second, 36, limit + 1},
			{"the next after that", 0, 40, limit},
		}
		for i, step := range steps {
			time.Sleep(step.wait)
			readNumbered(t, s, f, 1000+i, size)
			if got := l.tries(); got != step.tries {
				t.Errorf("%s: %d tries have failed, want %d", step.name, got, step.tries)
			}
			checkCounted(t, s, step.chunks, size)
		}

		l.unlock(s, held[3])
		readNumbered(t, s, f, 2000, size)
		if !s.Has(held[3].Hash) {
			t.Error("a file that had just failed was tried again within the minute")
		}
		time.Sleep(time.Minute)
		readNumbered(t, s, f, 2001, size)
		if s.Has(held[3].Hash) {
			t.Error("a file that can be deleted again wasn't evicted after the minute")
		}
		checkCounted(t, s, limit, size)
		if n := strings.Count(logs.String(), "level=WARN"); n != stuck {
			t.Errorf("logged %d warnings, want one for each of the %d stuck files", n, stuck)
		}
	})
}

// TestStoreDownloadsAStuckChunkItCannotRead checks that a chunk is downloaded
// if its file can be neither deleted nor read, and that it stays counted.
func TestStoreDownloadsAStuckChunkItCannotRead(t *testing.T) {
	const size, limit = 100, 3
	for _, restart := range []bool{false, true} {
		// Whether the download can take the file's place.
		for _, replaced := range []bool{false, true} {
			t.Run(fmt.Sprintf("restart=%t/replaced=%t", restart, replaced), func(t *testing.T) {
				l := useLockedFiles(t)
				f := newFakeFetcher()
				dir := t.TempDir()
				s := openStore(t, dir, limit*(size+sealOverhead), f)
				held := fillNumbered(t, s, 0, limit, size)
				if restart {
					for i, e := range held {
						setFileTime(t, s, e.Hash, time.Now().Add(time.Duration(i-10)*time.Minute))
					}
					// Its chunks aren't checked yet.
					s = openStore(t, dir, limit*(size+sealOverhead), f)
				}
				l.lock(s, held[0])
				putNumbered(t, s, 100, size)

				path := s.fileOf(held[0].Hash)
				unreadable := true
				readFile = func(p string) ([]byte, error) {
					if p == path && unreadable {
						return nil, &fs.PathError{Op: "open", Path: p, Err: fs.ErrPermission}
					}
					return readSealed(p)
				}
				t.Cleanup(func() { readFile = readSealed })
				d := useFaultyDisk(t)
				if !replaced {
					d.fail(fs.ErrPermission)
				}
				if _, err := s.Cached(t.Context(), held[0].Hash); !errors.Is(err, ErrNotCached) {
					t.Errorf("Cached: err = %v, want ErrNotCached", err)
				}
				for range 2 {
					readNumbered(t, s, f, 0, size)
				}
				if n := f.count(held[0].Hash); n != 1 {
					t.Errorf("downloaded %d times, want 1", n)
				}
				if b, err := s.Cached(t.Context(), held[0].Hash); !replaced && (err != nil || len(b) != size) {
					t.Errorf("Cached gives %d bytes, %v; want the %d in memory", len(b), err, size)
				}
				if got := s.Stats().Damaged; got != 0 {
					t.Errorf("counted %d damaged, want 0", got)
				}
				checkCounted(t, s, limit, size)

				// Once its file can be read, that's used again.
				unreadable = false
				s.mu.Lock()
				s.forgetOpened(s.keys.Load().name(held[0].Hash))
				s.mu.Unlock()
				mustRead(t, s, held[0], firstOf(numbered(0, size)))
				if n := f.count(held[0].Hash); n != 1 {
					t.Errorf("downloaded %d times once its file can be read, want 1", n)
				}
			})
		}
	}
}

// TestStoreEvictsAFileOnceClosed checks eviction against what really keeps a
// file from being deleted on Windows: a program that has it open without
// letting others delete it, as Go's os.Open does.
func TestStoreEvictsAFileOnceClosed(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows refuses to delete a file that's open")
	}
	synctest.Test(t, func(t *testing.T) {
		const size, limit = 100, 3
		f := newFakeFetcher()
		s := openStore(t, t.TempDir(), limit*(size+sealOverhead), f)
		held := fillNumbered(t, s, 0, limit, size)
		open, err := os.Open(s.fileOf(held[0].Hash))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = open.Close() }()
		readNumbered(t, s, f, 100, size)
		if !s.Has(held[0].Hash) || s.Has(held[1].Hash) {
			t.Errorf("cached %t and %t; want the open file's chunk kept, and the next evicted", s.Has(held[0].Hash), s.Has(held[1].Hash))
		}
		checkCounted(t, s, limit, size)
		if err := open.Close(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		readNumbered(t, s, f, 101, size)
		if s.Has(held[0].Hash) {
			t.Error("the chunk wasn't evicted once its file was closed")
		}
		checkCounted(t, s, limit, size)
	})
}

// TestSharedLimitEvictsPastAnothersStuckFiles checks that one Store's stuck
// files stay counted in a shared limit, and don't keep another's chunks from
// being evicted.
func TestSharedLimitEvictsPastAnothersStuckFiles(t *testing.T) {
	const size, limit, stuck = 100, 50, 20
	files := useLockedFiles(t)
	l := newLimit(t, limit*(size+sealOverhead))
	a, b := joinLimit(t, l, t.TempDir(), 1), joinLimit(t, l, t.TempDir(), 2)
	var logs bytes.Buffer
	a.log = slog.New(slog.NewTextHandler(&logs, nil))
	for _, e := range fillNumbered(t, a, 0, stuck, size) {
		files.lock(a, e)
	}
	held := fillNumbered(t, b, 100, limit-stuck, size)
	fillNumbered(t, b, 1000, 100, size)
	checkCounted(t, a, stuck, size)
	checkCounted(t, b, limit-stuck, size)
	for i, e := range held {
		if b.Has(e.Hash) {
			t.Errorf("b's chunk %d wasn't evicted", i)
		}
	}
	// Each is tried once, as the minute isn't over, and logged by its own Store.
	if got := files.tries(); got != stuck {
		t.Errorf("%d tries to delete a file failed, want %d", got, stuck)
	}
	if n := strings.Count(logs.String(), "level=WARN"); n != stuck {
		t.Errorf("a logged %d warnings, want one for each of its %d stuck files", n, stuck)
	}
	if got := a.Stats().Evictions; got != 0 {
		t.Errorf("a counted %d evictions, want 0", got)
	}
	if got := b.Stats().Evictions; got != 100 {
		t.Errorf("b counted %d evictions, want 100", got)
	}
}
