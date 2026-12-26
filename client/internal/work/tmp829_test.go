package work

// TEMPORARY (#829): reproduces the overlap on Windows CI, and runs the
// fixed TestFillSparse 200 times there. Removed before the PR is ready.

import (
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestTmp829Overlap reads the base in a tight loop while the fill's
// background save renames its base over the first, held in the sync hook
// until the readers are running.
func TestTmp829Overlap(t *testing.T) {
	const size = 8<<20 + 100
	b := randomBytes(size, 1)
	store := newChunkStore()
	pieces := chunkOf(t, b)
	store.putAll(b, pieces)
	d := sparseDir(t, t.TempDir(), store)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	hook := func(f *os.File) error {
		once.Do(func() { close(entered) })
		<-release
		return f.Sync()
	}
	d.syncHook.Store(&hook)
	c := d.Acquire(1)
	if err := c.FillSparse(t.Context(), State{Generation: 3}, pieces, int64(len(b))); err != nil {
		t.Fatal(err)
	}
	<-entered
	k, err := d.key()
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var reads, fails atomic.Int64
	var first atomic.Value
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				reads.Add(1)
				if _, err := d.loadBase(t.Context(), k, State{ID: 1}); err != nil {
					fails.Add(1)
					first.CompareAndSwap(nil, err.Error())
				}
			}
		})
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	d.flushes.Wait()
	time.Sleep(5 * time.Millisecond)
	close(stop)
	wg.Wait()
	d.syncHook.Store(nil)
	c.saving.Lock()
	landed := c.landed
	c.saving.Unlock()
	t.Logf("%d reads, %d failed (first: %v); background save landed: %v", reads.Load(), fails.Load(), first.Load(), landed == d.saves.Load())
	if fails.Load() > 0 {
		t.Errorf("reproduced: %d of %d reads failed during the rename: %v", fails.Load(), reads.Load(), first.Load())
	}
}

// TestTmp829FillSparse200 is go test -count=200 -run TestFillSparse, run
// under go test -race ./... on Windows CI. In parallel, as 200 runs one
// after another take longer than go test's default timeout of 10 minutes.
func TestTmp829FillSparse200(t *testing.T) {
	for i := range 200 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			TestFillSparse(t)
		})
	}
}
