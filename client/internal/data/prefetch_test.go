package data

import (
	"errors"
	"slices"
	"testing"
	"testing/synctest"
)

// TestPrefetchLimits checks that prefetches of many files run at most 4
// downloads at once and hold at most 32 MiB waiting or downloading, skipping
// the chunks past it, and that they leave readahead its queue and the other 12
// places (#645).
func TestPrefetchLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, d := openDesk(t)
		d.hold()
		var files []Content
		var asked []*Prefetching
		for id := range uint64(5) {
			c := d.add(id+1, 32) // 8 MiB
			files = append(files, c)
			asked = append(asked, s.Prefetch(t.Context(), c.Extents))
		}
		synctest.Wait()
		wantRunning(t, d, files[0], 4, "with 5 files asked for")
		if len(d.running) != 4 {
			t.Errorf("%d chunks are downloading, want 4", len(d.running))
		}
		select {
		case <-asked[4].Done():
		default:
			t.Error("the fifth file's chunks, past 32 MiB, weren't skipped")
		}
		if !asked[4].Short() || asked[3].Short() {
			t.Error("want the fifth file's prefetch to say it's short, and not the fourth's")
		}
		if got := s.prefetches.bytes; got != 32<<20 {
			t.Errorf("%d bytes are waiting or downloading, want 32 MiB", got)
		}

		ahead := d.add(10, ReadaheadQueue)
		for i, e := range ahead.Extents {
			if !s.readAhead(t.Context(), fileKey{id: 10}, nil, e) {
				t.Fatalf("readahead was refused chunk %d of the %d it may queue", i, ReadaheadQueue)
			}
		}
		wantRunning(t, d, ahead, 12, "beside the prefetches")

		// Room for one chunk more.
		d.finishFirst(t, files[0], 1)
		if p := s.Prefetch(t.Context(), files[4].Extents[:2]); p.left != 1 {
			t.Errorf("%d chunks were taken once one had finished, want 1", p.left)
		}
		s.Close()
	})
}

// TestPrefetchDrop checks that Drop drops the chunks that aren't downloading,
// among them those with a transfer that wait on readahead's places, and lets
// the others finish, for whoever joined them.
func TestPrefetchDrop(t *testing.T) {
	const size = 256 << 10
	t.Run("downloading", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s, d := openDesk(t)
			d.hold()
			c, other := d.add(1, 32), d.add(2, 4)
			p := s.Prefetch(t.Context(), c.Extents)
			synctest.Wait()
			s.Prefetch(t.Context(), other.Extents)
			read := startRead(t.Context(), s, c, 0)
			wantRunning(t, d, c, 4, "with a read of a chunk that's downloading")

			p.Drop()
			wantRunning(t, d, c, 4, "after the drop")
			d.finishFirst(t, c, 4)
			if err := <-read; err != nil {
				t.Errorf("the read that joined a download: %v", err)
			}
			<-p.Done()
			if got := p.Downloaded(); got != 4*size {
				t.Errorf("%d bytes were downloaded, want 4 chunks", got)
			}
			if p.Short() {
				t.Error("the chunks dropped count as failed or skipped")
			}
			wantRunning(t, d, c, 0, "once those had finished")
			wantRunning(t, d, other, 4, "once those had finished")
			if s.Has(c.Extents[4].Hash) || !s.Has(c.Extents[3].Hash) {
				t.Error("want the first 4 chunks cached, and no more")
			}
		})
	})
	t.Run("waiting for a place", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s, d := openDesk(t)
			large := startLarge(t, s, d, 1).content // takes all 16 places
			c := d.add(2, 8)
			p := s.Prefetch(t.Context(), c.Extents)
			synctest.Wait()
			p.Drop()
			synctest.Wait()
			select {
			case <-p.Done():
			default:
				t.Error("the chunks weren't all dropped")
			}
			for len(d.of(large)) > 0 {
				d.finishFirst(t, large, 1)
			}
			if got := p.Downloaded(); got != 0 || s.prefetches.bytes != 0 || s.prefetches.transfers != 0 {
				t.Errorf("%d bytes downloaded, and %+v left", got, s.prefetches)
			}
			if slices.ContainsFunc(c.Extents, func(e Extent) bool { return s.Has(e.Hash) }) {
				t.Error("a dropped chunk was downloaded")
			}
		})
	})
}

// TestCloseWithPrefetchesWaiting checks that Close drops what's waiting and
// ends what's downloading. synctest fails the test if a goroutine is left.
func TestCloseWithPrefetchesWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, d := openDesk(t)
		d.hold()
		p := s.Prefetch(t.Context(), d.add(1, 32).Extents)
		synctest.Wait()
		s.Close()
		<-p.Done()
		if s.prefetches.bytes != 0 {
			t.Errorf("%d bytes are still counted", s.prefetches.bytes)
		}
		<-s.Prefetch(t.Context(), d.add(2, 1).Extents).Done()
	})
}

// TestPrefetchCountsDownloads checks that Downloaded counts the chunks that
// were downloaded, or failed to, but not one that turned out to be cached, and
// that Short says once one has failed.
func TestPrefetchCountsDownloads(t *testing.T) {
	const size = 256 << 10
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		d := &chunkDesk{chunks: map[[32]byte][]byte{}}
		c := d.add(1, 3)
		before := openStore(t, dir, 1<<30, d)
		readChunks(t, NewExactFile(before, c), 0, 0)
		before.Close()
		// The first chunk is cached, which a Store opened since learns only as
		// it checks the file.
		s := openStore(t, dir, 1<<30, d)
		t.Cleanup(s.Close)
		d.hold()
		p := s.Prefetch(t.Context(), c.Extents)
		synctest.Wait()
		d.finish(t, c, 1, nil)
		if p.Short() {
			t.Error("it's short before any chunk failed")
		}
		d.finish(t, c, 2, errors.New("refused"))
		<-p.Done()
		if !p.Short() {
			t.Error("it isn't short though a chunk failed")
		}
		if got := p.Downloaded(); got != 2*size {
			t.Errorf("%d bytes were downloaded, want 2 chunks", got)
		}
	})
}
