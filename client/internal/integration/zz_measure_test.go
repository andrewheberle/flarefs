//go:build integration

package integration

// A one-off measurement for #86's follow-ups, not meant to merge: the share
// checks' pairs driven through the WinFsp adapter's platform-neutral core,
// with two Sessions, and no WinFsp or kernel.

import (
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	timing "github.com/andrewheberle/flarefs/client/internal/probe"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	volfs "github.com/andrewheberle/flarefs/client/internal/volume"
	"github.com/andrewheberle/flarefs/client/internal/winfsp"
	"github.com/andrewheberle/flarefs/client/internal/work"
)

type timedCaller struct{ s *session.Session }

func (c *timedCaller) Call(ctx context.Context, msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	defer timing.Since(fmt.Sprintf("inproc call %T", msg.GetCall()), time.Now())
	return c.s.Call(ctx, msg)
}

// newSession opens a Session of the Volume on env.server, as flarefs mount
// does, without mounting.
func newSession(t *testing.T, ctx context.Context) (*volfs.FS, *winfsp.FS) {
	t.Helper()
	server, _ := url.Parse("http://" + env.server)
	dir := t.TempDir()
	fetcher := data.HTTPFetcher{Server: server, Volume: volume, Token: env.token, RetryFor: 30 * time.Second}
	chunks, err := data.OpenStore(filepath.Join(dir, "chunks"), 1<<30, fetcher, nil)
	if err != nil {
		t.Fatal(err)
	}
	wd, err := work.OpenDir(filepath.Join(dir, "work"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(wd.Close)
	caller := &timedCaller{}
	fsys := volfs.New(caller, volfs.Options{Chunks: chunks, Uploader: fetcher, Work: wd, Machine: "probe"})
	s, err := session.Open(ctx, session.Config{
		Dialer:           session.WebSocketDialer{Server: server, Volume: volume, Token: env.token},
		Machine:          "probe",
		ReconnectTimeout: 30 * time.Second,
		OnChanges:        fsys.Apply,
		OnReconnect:      fsys.Reconnected,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	caller.s = s
	return fsys, winfsp.NewFS(ctx, fsys, nil)
}

// Bits of the pairs, as Windows values.
const (
	mFileReadData  = 0x1
	mFileWriteData = 0x2
	mDelete        = 0x10000
	mBase          = 0x80 | 0x100000 // FILE_READ_ATTRIBUTES | SYNCHRONIZE
	mNonDirectory  = 0x40
)

type probeOpen struct{ access, share, disp uint32 }

func (o probeOpen) mask() uint32 {
	m := uint32(mBase)
	if o.access&1 != 0 {
		m |= mFileReadData
	}
	if o.access&2 != 0 {
		m |= mFileWriteData
	}
	if o.access&4 != 0 {
		m |= mDelete
	}
	return m
}

// probePairs is the share checks' pairs, in their order, every step'th.
func probePairs(step int) [][2]probeOpen {
	var all [][2]probeOpen
	for a := range uint32(8) {
		for s := range uint32(8) {
			for _, d := range []uint32{1, 4, 0} { // FILE_OPEN, FILE_OVERWRITE, FILE_SUPERSEDE
				for a2 := range uint32(8) {
					for s2 := range uint32(8) {
						all = append(all, [2]probeOpen{{a, s, 1}, {a2, s2, d}})
					}
				}
			}
		}
	}
	var out [][2]probeOpen
	for i := 0; i < len(all); i += step {
		out = append(out, all[i])
	}
	return out
}

// openOn does what the kernel and WinFsp would for one NtCreateFile:
// SecurityByName, Open, and Overwrite for an overwrite or supersede.
func openOn(core *winfsp.FS, name string, o probeOpen) (uintptr, bool) {
	if _, err := core.SecurityByName(name); err != nil {
		return 0, false
	}
	fc, _, err := core.Open(name, o.disp<<24|mNonDirectory, o.mask(), o.share)
	if err != nil {
		return 0, false
	}
	if o.disp != 1 {
		if _, err := core.Overwrite(fc, 0, o.disp == 0); err != nil {
			core.Cleanup(fc, name, 0)
			core.Close(fc)
			return 0, false
		}
	}
	return fc, true
}

func closeOn(core *winfsp.FS, name string, fc uintptr) {
	core.Cleanup(fc, name, 0)
	core.Close(fc)
}

func TestMeasureSharePairsInProcess(t *testing.T) {
	ctx := context.Background()
	fsA, a := newSession(t, ctx)
	_, b := newSession(t, ctx)
	const workers = 8
	var names []string
	for w := range workers {
		name := fmt.Sprintf(`\probe-%d.bin`, w)
		names = append(names, name)
		fc, _, err := a.Create(name, 3<<24|mNonDirectory, mFileWriteData, 0, 7)
		if err != nil {
			t.Fatal(err)
		}
		closeOn(a, name, fc)
	}
	_ = fsA
	eventually(t, 30*time.Second, "b sees the files", func() bool {
		for _, n := range names {
			if _, err := b.SecurityByName(n); err != nil {
				return false
			}
		}
		return true
	})

	// Sequential calls: the server's latency with nothing else going on.
	timing.Reset()
	start := time.Now()
	for range 300 {
		fsA.StaleFolder(nil)
		if _, err := fsA.ReadDir(ctx, vfs.RootID); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("300 sequential ReadDir calls: %s, %s each", time.Since(start).Round(time.Millisecond), (time.Since(start) / 300).Round(10*time.Microsecond))

	run := func(label string, pairs [][2]probeOpen, workers int) {
		timing.Reset()
		start := time.Now()
		var wg sync.WaitGroup
		for w := range workers {
			wg.Go(func() {
				name := names[w]
				for i := w; i < len(pairs); i += workers {
					p := pairs[i]
					fc1, ok := openOn(a, name, p[0])
					if !ok {
						continue
					}
					if fc2, ok := openOn(b, name, p[1]); ok {
						closeOn(b, name, fc2)
					}
					closeOn(a, name, fc1)
				}
			})
		}
		wg.Wait()
		took := time.Since(start)
		t.Logf("%s: %d pairs, %d workers: %s, %s per pair\n%s", label, len(pairs), workers,
			took.Round(time.Millisecond), (took / time.Duration(len(pairs))).Round(10*time.Microsecond), timing.Summary())
	}
	run("every 4th pair", probePairs(4), 8)
	run("every 32nd pair", probePairs(32), 1)
}
