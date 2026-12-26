package data

import (
	"sync"
	"sync/atomic"
	"time"
)

// fileKey says which file a read or a prefetch is for: by its ID, so that two
// opens of it count as one file, or by the File reading it where the ID isn't
// known, as for a sparse Working copy's base. The zero fileKey is no file.
type fileKey struct {
	id   uint64
	file *File
}

// readaheadGate shares readahead's places among the chunks it asks for:
// ReadaheadTransfers of them, but only YieldingTransfers for a chunk that
// gives way, while a read of another file waits on a download and for
// YieldFor after (#671). It gives them out in the order they were asked for,
// passing over a chunk held to the lower limit for one that isn't.
//
// Its lock is taken with Store.mu held, so nothing here may take that one.
type readaheadGate struct {
	mu sync.Mutex
	// taken is how many places are in use.
	taken int
	// queue holds the places asked for and not given yet, oldest first.
	queue []*place
	// reads holds the files with a read waiting on a download, or that had
	// one within YieldFor.
	reads map[fileKey]*fileReads
	// recheck looks at the queue again once a file's YieldFor is up. It's
	// set only while a chunk is queued, so nothing is left to run at Close.
	recheck *time.Timer
}

// fileReads is one file's reads that wait on a download.
type fileReads struct {
	waiting int
	// until is when readahead may stop giving way to the file, once waiting
	// is 0.
	until time.Time
}

// place is a readahead place asked for.
type place struct {
	file fileKey
	// large says whether the file is large now, and so gives way: it may
	// become so while the place is queued. It's nil for no file, which always
	// gives way.
	large *atomic.Bool
	// ready is closed once the place is given.
	ready chan struct{}
	given bool
}

func newReadaheadGate() *readaheadGate {
	return &readaheadGate{reads: map[fileKey]*fileReads{}}
}

// ask queues for a place, for a chunk of file, and never waits: the place's
// ready says when it's given. It gives way to reads of other files while large
// is set, or always if large is nil. Hand it back with leave, given or not.
func (g *readaheadGate) ask(file fileKey, large *atomic.Bool) *place {
	g.mu.Lock()
	defer g.mu.Unlock()
	p := &place{file: file, large: large, ready: make(chan struct{})}
	g.queue = append(g.queue, p)
	g.give()
	return p
}

// leave hands back a place, or stops waiting for one.
func (g *readaheadGate) leave(p *place) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if p.given {
		g.taken--
	} else {
		for i, q := range g.queue {
			if q == p {
				g.queue = append(g.queue[:i], g.queue[i+1:]...)
				break
			}
		}
	}
	g.give()
}

// reading notes that a read of file waits on a download, until the function
// it returns is called, once.
func (g *readaheadGate) reading(file fileKey) (stop func()) {
	g.mu.Lock()
	defer g.mu.Unlock()
	r := g.reads[file]
	if r == nil {
		r = &fileReads{}
		g.reads[file] = r
	}
	r.waiting++
	return func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		r.waiting--
		r.until = time.Now().Add(YieldFor)
		g.give()
	}
}

// give gives out the places that are free, and sets recheck for when more may
// be. The caller holds g.mu.
func (g *readaheadGate) give() {
	now := time.Now()
	// next is when the next file stops being given way to.
	var next time.Time
	for file, r := range g.reads {
		switch {
		case r.waiting > 0:
		case !now.Before(r.until):
			delete(g.reads, file)
		case next.IsZero() || r.until.Before(next):
			next = r.until
		}
	}
	queued := g.queue[:0]
	for _, p := range g.queue {
		if g.taken >= g.limit(p) {
			queued = append(queued, p)
			continue
		}
		g.taken++
		p.given = true
		close(p.ready)
	}
	clear(g.queue[len(queued):])
	g.queue = queued

	if g.recheck != nil {
		g.recheck.Stop()
		g.recheck = nil
	}
	if len(g.queue) > 0 && !next.IsZero() {
		g.recheck = time.AfterFunc(next.Sub(now), g.recheckQueue)
	}
}

// recheckQueue gives out any place a queued chunk may now have.
func (g *readaheadGate) recheckQueue() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.give()
}

// limit is how many places may be in use once p is given. The caller holds
// g.mu, and give has dropped the files whose YieldFor is up.
func (g *readaheadGate) limit(p *place) int {
	if p.large != nil && !p.large.Load() {
		return ReadaheadTransfers
	}
	for file := range g.reads {
		if file != p.file || file == (fileKey{}) {
			return YieldingTransfers
		}
	}
	return ReadaheadTransfers
}
