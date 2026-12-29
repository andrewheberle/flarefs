package volume

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

var (
	shareNone = vfs.Access{}
	shareRead = vfs.Access{Read: true}
	readOnly  = vfs.Access{Read: true}
	aPath     = []string{"Docs", "a.txt"}
)

func mustOpen(t *testing.T, fsys *FS, req vfs.OpenRequest) (vfs.Entry, vfs.Handle) {
	t.Helper()
	e, h, err := fsys.Open(t.Context(), req)
	if err != nil {
		t.Fatalf("Open(%+v): %v", req, err)
	}
	t.Cleanup(func() { _ = h.Close() })
	return e, h
}

func sameAccess(p *flarefsv1.Access, a vfs.Access) bool {
	return p.GetRead() == a.Read && p.GetWrite() == a.Write && p.GetDelete() == a.Delete
}

func TestClassicOpen(t *testing.T) {
	tests := []struct {
		name string
		req  vfs.OpenRequest
		// call is whether it's sent to the server, and registered whether
		// the server registers a Handle for it.
		call, registered bool
	}{
		{"reads, sharing all", vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: readOnly, Share: vfs.ShareAll}, false, false},
		{"attributes only", vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Share: shareNone}, false, false},
		{"a folder, to list it", vfs.OpenRequest{Path: []string{"Docs"}, Disposition: vfs.DispositionOpen, Want: vfs.WantFolder,
			Access: readOnly, Share: vfs.ShareAll}, false, false},
		{"the root", vfs.OpenRequest{Disposition: vfs.DispositionOpen, Want: vfs.WantFolder, Access: readOnly, Share: vfs.ShareAll}, false, false},
		{"open-if an existing file, reading", vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpenIf, Access: readOnly,
			Share: vfs.ShareAll}, false, false},
		{"reads, denying write", vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Want: vfs.WantFile, Access: readOnly,
			Share: shareRead}, true, true},
		{"writes", vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: vfs.Access{Read: true, Write: true},
			Share: shareRead}, true, true},
		{"deletes", vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: vfs.Access{Delete: true},
			Share: vfs.ShareAll}, true, true},
		{"a folder, to delete it", vfs.OpenRequest{Path: []string{"Docs"}, Disposition: vfs.DispositionOpen, Want: vfs.WantFolder,
			Access: vfs.Access{Delete: true}, Share: vfs.ShareAll}, true, true},
		{"a folder, to list it, sharing read and write", vfs.OpenRequest{Path: []string{"Docs"}, Disposition: vfs.DispositionOpen,
			Access: readOnly, Share: vfs.Access{Read: true, Write: true}}, false, false},
		{"a folder, to add a file to it", vfs.OpenRequest{Path: []string{"Docs"}, Disposition: vfs.DispositionOpen,
			Access: vfs.Access{Write: true}, Share: vfs.Access{Read: true, Write: true}}, false, false},
		{"a folder, reading and writing, sharing nothing", vfs.OpenRequest{Path: []string{"Docs"}, Disposition: vfs.DispositionOpen,
			Want: vfs.WantFolder, Access: vfs.Access{Read: true, Write: true}, Share: shareNone}, false, false},
		{"open-if an existing folder, writing", vfs.OpenRequest{Path: []string{"Docs"}, Disposition: vfs.DispositionOpenIf,
			Want: vfs.WantFolder, Access: vfs.Access{Write: true}, Share: shareRead}, false, false},
		{"the root, writing", vfs.OpenRequest{Disposition: vfs.DispositionOpen, Want: vfs.WantFolder, Access: vfs.Access{Write: true},
			Share: shareNone}, false, false},
		{"a folder, reading and deleting", vfs.OpenRequest{Path: []string{"Docs"}, Disposition: vfs.DispositionOpen,
			Access: vfs.Access{Read: true, Delete: true}, Share: vfs.ShareAll}, true, true},
		{"open-if a missing file, reading", vfs.OpenRequest{Path: []string{"Docs", "new.txt"}, Disposition: vfs.DispositionOpenIf,
			Access: readOnly, Share: vfs.ShareAll}, true, false},
		{"creates", vfs.OpenRequest{Path: []string{"Docs", "new.txt"}, Disposition: vfs.DispositionCreate,
			Access: vfs.Access{Write: true}, Share: shareNone, Attributes: vfs.AttributeReadOnly}, true, true},
		{"creates a folder", vfs.OpenRequest{Path: []string{"Docs", "Sub"}, Disposition: vfs.DispositionCreate, Want: vfs.WantFolder,
			Share: vfs.ShareAll}, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir())
			// As WinFsp's GetSecurityByName does before every open.
			_, _ = fsys.Resolve(t.Context(), tt.req.Path)
			_, before := s.stats()
			e, h, err := fsys.Open(t.Context(), tt.req)
			if err != nil {
				t.Fatal(err)
			}
			_, opens := s.stats()
			opens = opens[len(before):]
			if got := len(opens) > 0; got != tt.call {
				t.Fatalf("sent to the server: %t, want %t", got, tt.call)
			}
			if _, _, handles := s.counts(); (handles > 0) != tt.registered {
				t.Errorf("%d Handles registered: want any: %t", handles, tt.registered)
			}
			if tt.call {
				o := opens[0]
				if o.GetPosix() || !slices.Equal(o.GetPath(), tt.req.Path) ||
					int(o.GetDisposition()) != int(tt.req.Disposition) || int(o.GetWant()) != int(tt.req.Want) ||
					!sameAccess(o.GetAccess(), tt.req.Access) || !sameAccess(o.GetShare(), tt.req.Share) ||
					o.GetAttributes() != tt.req.Attributes {
					t.Errorf("Open = %v: want a classic open as asked", o)
				}
			}
			if want := tt.req.Want == vfs.WantFolder || slices.Equal(tt.req.Path, []string{"Docs"}); e.Folder != want {
				t.Errorf("entry %+v: want a folder: %t", e, want)
			}
			if err := h.Close(); err != nil {
				t.Fatal(err)
			}
			if _, _, handles := s.counts(); handles != 0 {
				t.Errorf("%d Handles left after Close", handles)
			}
		})
	}
}

func TestClassicOpenFromTheCacheRefuses(t *testing.T) {
	tests := []struct {
		name    string
		path    []string
		want    vfs.Want
		pending bool
		wantErr error
	}{
		{"a name not found", []string{"Docs", "nope.txt"}, vfs.WantAny, false, fs.ErrNotExist},
		{"a folder not found", []string{"Nope", "x.txt"}, vfs.WantAny, false, vfs.ErrPathNotFound},
		{"a file as a folder", aPath, vfs.WantFolder, false, vfs.ErrNotFolder},
		{"a folder as a file", []string{"Docs"}, vfs.WantFile, false, vfs.ErrIsFolder},
		{"Delete pending", aPath, vfs.WantAny, true, vfs.ErrDeletePending},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			s.files[3].deletePending = tt.pending
			fsys := newWriteFS(t, s, t.TempDir())
			_, before := s.stats()
			_, _, err := fsys.Open(t.Context(), vfs.OpenRequest{
				Path: tt.path, Disposition: vfs.DispositionOpen, Want: tt.want, Access: readOnly, Share: vfs.ShareAll,
			})
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if _, opens := s.stats(); len(opens) != len(before) {
				t.Error("sent an Open: want it answered from the cache")
			}
		})
	}
}

// TestClassicOpenOfAFolderTheCacheDoesntHold checks that an open that
// writes is sent when the cache can't say the path is a folder: only the
// server knows then whether a file would be opened.
func TestClassicOpenOfAFolderTheCacheDoesntHold(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	fsys.StaleFolder(nil)
	_, before := s.stats()
	_, h := mustOpen(t, fsys, vfs.OpenRequest{
		Path: []string{"Docs"}, Disposition: vfs.DispositionOpen, Access: vfs.Access{Write: true}, Share: vfs.ShareAll,
	})
	if _, opens := s.stats(); len(opens) != len(before)+1 {
		t.Errorf("sent %d Opens, want 1", len(opens)-len(before))
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestClassicOpenNeedsADisposition(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	if _, _, err := fsys.Open(t.Context(), vfs.OpenRequest{Path: aPath, Access: vfs.Access{Write: true}}); err == nil {
		t.Error("Open with no disposition succeeded")
	}
}

func TestSharingViolationDropsTheFolder(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	owner := []string{"Docs", "~$a.txt"}
	if _, err := fsys.Resolve(ctx, owner); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Resolve before = %v, want not found", err)
	}
	// Another Session creates the owner file, and has it open; the push
	// saying so hasn't come yet.
	s.mu.Lock()
	s.files[50] = &sfile{parent: 2, name: "~$a.txt"}
	s.put(50, []byte("someone else"))
	s.mu.Unlock()
	s.setOnOpen(func(*flarefsv1.Open) error { return refusal(flarefsv1.Code_CODE_SHARING_VIOLATION) })

	_, _, err := fsys.Open(ctx, vfs.OpenRequest{
		Path: owner, Disposition: vfs.DispositionOpenIf, Access: vfs.Access{Read: true, Write: true}, Share: shareRead,
	})
	if code(err) != flarefsv1.Code_CODE_SHARING_VIOLATION {
		t.Fatalf("Open = %v, want a Sharing violation", err)
	}
	if e, err := fsys.Resolve(ctx, owner); err != nil || e.ID != 50 || e.Size != 12 {
		t.Errorf("Resolve after = %+v, %v: want the folder listed again, with the owner file in it", e, err)
	}
}

func TestClassicOverwriteStartsEmpty(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	r, err := fsys.OpenRead(ctx, 3)
	if err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, r); got != "original" {
		t.Fatalf("read %q before", got)
	}
	_ = r.Close()

	e, h := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOverwrite, Access: vfs.Access{Write: true}, Share: shareRead})
	if e.Size != 0 || e.Generation != 2 {
		t.Errorf("entry %+v: want the overwritten file", e)
	}
	_, reader := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: readOnly, Share: vfs.ShareAll})
	if got := readAll(t, reader); got != "" {
		t.Errorf("another open reads %q: want the overwritten file, empty", got)
	}
	mustWrite(t, h, "new", 0)
	if err := h.Cleanup(ctx, false); err != nil {
		t.Fatal(err)
	}
	if got, gen := s.content(3); got != "new" || gen != 3 {
		t.Errorf("server has %q at generation %d", got, gen)
	}
}

func TestCleanup(t *testing.T) {
	writer := vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: vfs.Access{Read: true, Write: true}, Share: shareRead}
	t.Run("commits and releases", func(t *testing.T) {
		s := newServer()
		fsys := newWriteFS(t, s, t.TempDir())
		_, h := mustOpen(t, fsys, writer)
		mustWrite(t, h, "mine", 0)
		if err := h.Cleanup(t.Context(), false); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.content(3); got != "mineinal" {
			t.Errorf("server has %q", got)
		}
		if _, _, handles := s.counts(); handles != 0 {
			t.Errorf("%d Handles left after Cleanup: want it released", handles)
		}
		if err := h.Close(); err != nil {
			t.Fatal(err)
		}
		if s.releases != 1 {
			t.Errorf("%d releases, want 1", s.releases)
		}
	})
	t.Run("close with no cleanup releases", func(t *testing.T) {
		s := newServer()
		fsys := newWriteFS(t, s, t.TempDir())
		_, h := mustOpen(t, fsys, writer)
		if err := h.Close(); err != nil {
			t.Fatal(err)
		}
		if _, _, handles := s.counts(); handles != 0 {
			t.Errorf("%d Handles left after Close", handles)
		}
	})
	t.Run("a failed commit keeps the Handle", func(t *testing.T) {
		s := newServer()
		fsys := newWriteFS(t, s, t.TempDir())
		_, h := mustOpen(t, fsys, writer)
		mustWrite(t, h, "mine", 0)
		s.mu.Lock()
		s.uploadErr = errors.New("no network")
		s.mu.Unlock()
		if err := h.Cleanup(t.Context(), false); err == nil {
			t.Fatal("Cleanup succeeded with uploads failing")
		}
		if _, _, handles := s.counts(); handles != 1 {
			t.Fatalf("%d Handles after a failed Cleanup: want it kept", handles)
		}
		s.mu.Lock()
		s.uploadErr = nil
		s.mu.Unlock()
		if err := h.Flush(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := h.Close(); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.content(3); got != "mineinal" {
			t.Errorf("server has %q", got)
		}
		if _, _, handles := s.counts(); handles != 0 {
			t.Errorf("%d Handles left after Close", handles)
		}
	})
}

// TestCleanupDoesntWaitForTheRelease checks that Cleanup sends the Release
// and returns without its reply (#125), and what it does when the Release
// fails or can't be sent.
func TestCleanupDoesntWaitForTheRelease(t *testing.T) {
	writer := vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: vfs.Access{Read: true, Write: true}, Share: shareRead}
	tests := []struct {
		name string
		// sendErr and replyErr fail the Release.
		sendErr, replyErr error
		// wantReleases is how many Releases reach the server, and wantLog
		// what's logged, at what level.
		wantReleases int
		wantLog      string
		// later is whether the Release is sent once the connection is
		// back, rather than before Cleanup returns, as a resumed Session
		// keeps the Handle (ADR 0040).
		later bool
	}{
		{"released", nil, nil, 1, "", false},
		{"a failed Release is logged", nil, errors.New("the server failed"), 1,
			`level=WARN msg="releasing a Handle"`, false},
		{"a dropped connection is logged quietly", nil, session.ErrConnectionLost, 1,
			`level=DEBUG msg="releasing a Handle"`, false},
		{"sent once reconnected", fmt.Errorf("sending: %w", session.ErrDisconnected), nil, 1,
			`level=DEBUG msg="releasing a Handle"`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			var logs logBuffer
			fsys := newWriteFS(t, s, t.TempDir(), func(o *Options) {
				o.Logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			})
			_, h := mustOpen(t, fsys, writer)
			mustWrite(t, h, "mine", 0)
			hold := make(chan struct{})
			s.mu.Lock()
			s.holdReplies, s.sendErr, s.replyErr = hold, tt.sendErr, tt.replyErr
			s.mu.Unlock()

			done := make(chan error, 1)
			go func() { done <- h.Cleanup(t.Context(), false) }()
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("Cleanup = %v, want success: the changes are saved", err)
				}
			case <-time.After(5 * time.Second):
				close(hold)
				t.Fatal("Cleanup waited for the Release's reply")
			}
			if got, _ := s.content(3); got != "mineinal" {
				t.Errorf("server has %q", got)
			}
			// The Release was sent before Cleanup returned, so this
			// Session's next call reaches the server after it.
			atCleanup := s.callKinds()
			fsys.Stale(3)
			if _, err := fsys.GetInfo(t.Context(), 3); err != nil {
				t.Fatal(err)
			}
			kinds := s.callKinds()
			releases := func() int { return strings.Count(strings.Join(s.callKinds(), " "), "release") }
			if tt.later {
				waitFor(t, func() bool { return releases() == tt.wantReleases }, "the Release to be sent once reconnected")
			} else if n := releases(); n != tt.wantReleases {
				t.Errorf("%d Releases reached the server, want %d (calls %q)", n, tt.wantReleases, kinds)
			}
			if !tt.later && tt.wantReleases > 0 && !slices.Contains(atCleanup, "release") {
				t.Errorf("calls %q when Cleanup returned: want the Release sent before it returns", atCleanup)
			}
			if !slices.Contains(kinds[len(atCleanup):], "read_dir") {
				t.Errorf("calls %q: want the next call after the ones made by Cleanup", kinds)
			}

			close(hold)
			waitFor(t, func() bool { return tt.wantLog == "" || strings.Contains(logs.String(), tt.wantLog) },
				"the log to hold "+tt.wantLog)
			if tt.wantLog == "" && strings.Contains(logs.String(), "releasing a Handle") {
				t.Errorf("logged %s", logs.String())
			}
			if err := h.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestCleanupForgetsADeletePendingFileAtOnce checks that Cleanup drops a
// file another Session marked Delete pending from the cache as soon as it
// sends the Release, which removes it, rather than once the reply comes:
// the next lookup then reaches the server after the Release.
func TestCleanupForgetsADeletePendingFileAtOnce(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	_, h := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: vfs.Access{Write: true}, Share: vfs.ShareAll})
	// Another Session marks it, and the cache hears of it.
	s.mu.Lock()
	s.files[3].deletePending = true
	s.mu.Unlock()
	fsys.Stale(3)
	if e, err := fsys.GetInfo(ctx, 3); err != nil || !e.DeletePending {
		t.Fatalf("GetInfo = %+v, %v: want it Delete pending", e, err)
	}
	hold := make(chan struct{})
	defer close(hold)
	s.mu.Lock()
	s.holdReplies = hold
	s.mu.Unlock()
	if err := h.Cleanup(ctx, false); err != nil {
		t.Fatal(err)
	}
	if e, err := fsys.Lookup(ctx, 2, "a.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Lookup with the Release's reply held = %+v, %v: want not found", e, err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
}

// logBuffer is a log destination that's safe to read while it's written.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// waitFor polls cond for up to 5 s.
func waitFor(t *testing.T, cond func() bool, what string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !cond(); {
		if time.Now().After(deadline) {
			t.Fatalf("waited 5 s for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestReadOnlyHandle(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	w, err := fsys.OpenWrite(ctx, 3, false)
	if err != nil {
		t.Fatal(err)
	}
	// Committed at the end, so Windows can remove the Working copy.
	t.Cleanup(func() {
		_ = w.Flush(context.Background())
		_ = w.Close()
	})
	mustWrite(t, w, "mine", 0)

	_, r := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: readOnly, Share: vfs.ShareAll})
	if got := readAll(t, r); got != "mineinal" {
		t.Errorf("reads %q: want the Working copy", got)
	}
	if _, err := r.WriteAt(ctx, []byte("x"), 0); !errors.Is(err, vfs.ErrNotWritable) {
		t.Errorf("WriteAt = %v, want ErrNotWritable", err)
	}
	if err := r.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.Cleanup(ctx, false); err != nil {
		t.Fatal(err)
	}
	if commits, _, _ := s.counts(); commits != 0 {
		t.Errorf("%d commits: a read-only open mustn't commit another's writes", commits)
	}

	_, folder := mustOpen(t, fsys, vfs.OpenRequest{Path: []string{"Docs"}, Disposition: vfs.DispositionOpen, Want: vfs.WantFolder,
		Access: readOnly, Share: vfs.ShareAll})
	if _, err := folder.ReadAt(ctx, make([]byte, 1), 0); !errors.Is(err, vfs.ErrIsFolder) {
		t.Errorf("reading a folder = %v, want ErrIsFolder", err)
	}
}

func TestClassicDelete(t *testing.T) {
	deleter := vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: vfs.Access{Write: true, Delete: true}, Share: shareRead}
	t.Run("marked, then deleted", func(t *testing.T) {
		s := newServer()
		fsys := newWriteFS(t, s, t.TempDir())
		ctx := t.Context()
		_, h := mustOpen(t, fsys, deleter)
		e, err := h.SetDelete(ctx, true)
		if err != nil || !e.DeletePending {
			t.Fatalf("SetDelete = %+v, %v", e, err)
		}
		if e, err := fsys.GetInfo(ctx, 3); err != nil || !e.DeletePending {
			t.Errorf("GetInfo = %+v, %v: want it Delete pending", e, err)
		}
		if err := h.Cleanup(ctx, true); err != nil {
			t.Fatal(err)
		}
		if _, ok := s.named(2, "a.txt"); ok {
			t.Error("the file is still on the server")
		}
		if _, err := fsys.Resolve(ctx, aPath); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Resolve = %v, want not found", err)
		}
	})
	t.Run("deleted at Cleanup, dropping what was written", func(t *testing.T) {
		s := newServer()
		fsys := newWriteFS(t, s, t.TempDir())
		_, h := mustOpen(t, fsys, deleter)
		mustWrite(t, h, "mine", 0)
		if _, err := h.SetDelete(t.Context(), true); err != nil {
			t.Fatal(err)
		}
		if err := h.Cleanup(t.Context(), true); err != nil {
			t.Fatal(err)
		}
		if _, ok := s.named(2, "a.txt"); ok {
			t.Error("the file is still on the server")
		}
		if commits, _, _ := s.counts(); commits != 0 {
			t.Errorf("%d commits of a file being deleted", commits)
		}
	})
	t.Run("unmarked", func(t *testing.T) {
		s := newServer()
		fsys := newWriteFS(t, s, t.TempDir())
		ctx := t.Context()
		_, h := mustOpen(t, fsys, deleter)
		if _, err := h.SetDelete(ctx, true); err != nil {
			t.Fatal(err)
		}
		if _, err := h.SetDelete(ctx, false); err != nil {
			t.Fatal(err)
		}
		if err := h.Cleanup(ctx, false); err != nil {
			t.Fatal(err)
		}
		if e, err := fsys.Resolve(ctx, aPath); err != nil || e.DeletePending {
			t.Errorf("Resolve = %+v, %v: want it there", e, err)
		}
	})
	t.Run("kept while another Session has it open", func(t *testing.T) {
		s := newServer()
		fsys := newWriteFS(t, s, t.TempDir())
		ctx := t.Context()
		s.holdElsewhere(3)
		_, h := mustOpen(t, fsys, deleter)
		if _, err := h.SetDelete(ctx, true); err != nil {
			t.Fatal(err)
		}
		if err := h.Cleanup(ctx, true); err != nil {
			t.Fatal(err)
		}
		if e, err := fsys.Resolve(ctx, aPath); err != nil || !e.DeletePending {
			t.Errorf("Resolve = %+v, %v: want it there, Delete pending", e, err)
		}
	})
	t.Run("gone once this Session's Handle, the last, is released", func(t *testing.T) {
		s := newServer()
		fsys := newWriteFS(t, s, t.TempDir())
		ctx := t.Context()
		_, h := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: vfs.Access{Write: true}, Share: vfs.ShareAll})
		// Another Session marks it, and the cache hears of it.
		s.mu.Lock()
		s.files[3].deletePending = true
		s.mu.Unlock()
		fsys.Stale(3)
		if e, err := fsys.GetInfo(ctx, 3); err != nil || !e.DeletePending {
			t.Fatalf("GetInfo = %+v, %v: want it Delete pending", e, err)
		}
		// The server removes it at this release, and tells only the others.
		if err := h.Cleanup(ctx, false); err != nil {
			t.Fatal(err)
		}
		if _, ok := s.named(2, "a.txt"); ok {
			t.Fatal("the file is still on the server")
		}
		if e, err := fsys.Resolve(ctx, aPath); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Resolve = %+v, %v: want not found", e, err)
		}
	})
	t.Run("not without delete access", func(t *testing.T) {
		s := newServer()
		fsys := newWriteFS(t, s, t.TempDir())
		ctx := t.Context()
		for _, share := range []vfs.Access{shareRead, vfs.ShareAll} {
			_, h := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: readOnly, Share: share})
			if _, err := h.SetDelete(ctx, true); code(err) != flarefsv1.Code_CODE_ACCESS_DENIED {
				t.Errorf("SetDelete sharing %+v = %v, want access denied", share, err)
			}
		}
	})
}

func TestClassicRename(t *testing.T) {
	renamer := vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: vfs.Access{Write: true, Delete: true}, Share: shareRead}
	addB := func(s *server) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.files[50] = &sfile{parent: 2, name: "b.txt"}
	}
	tests := []struct {
		name    string
		setUp   func(s *server)
		req     vfs.OpenRequest
		to      []string
		replace bool
		wantErr flarefsv1.Code
		// path is where a.txt is after, and gone the paths now not found.
		path []string
		gone [][]string
	}{
		{"in its folder", nil, renamer, []string{"Docs", "b.txt"}, false, 0, []string{"Docs", "b.txt"}, [][]string{aPath}},
		{"to another folder", nil, renamer, []string{"a.txt"}, false, 0, []string{"a.txt"}, [][]string{aPath}},
		{"onto a file", addB, renamer, []string{"Docs", "b.txt"}, false, flarefsv1.Code_CODE_EXISTS, aPath, nil},
		{"replacing a file", addB, renamer, []string{"Docs", "b.txt"}, true, 0, []string{"Docs", "b.txt"}, [][]string{aPath}},
		{"a folder", nil, vfs.OpenRequest{Path: []string{"Docs"}, Disposition: vfs.DispositionOpen, Want: vfs.WantFolder,
			Access: vfs.Access{Delete: true}, Share: vfs.ShareAll}, []string{"Papers"}, false, 0,
			[]string{"Papers", "a.txt"}, [][]string{aPath}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			if tt.setUp != nil {
				tt.setUp(s)
			}
			fsys := newWriteFS(t, s, t.TempDir())
			ctx := t.Context()
			if _, err := fsys.Resolve(ctx, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := fsys.ReadDir(ctx, 1); err != nil {
				t.Fatal(err)
			}
			if _, err := fsys.ReadDir(ctx, 2); err != nil {
				t.Fatal(err)
			}
			_, h := mustOpen(t, fsys, tt.req)
			_, err := h.Rename(ctx, tt.to, tt.replace)
			if code(err) != tt.wantErr || (err != nil) != (tt.wantErr != 0) {
				t.Fatalf("Rename = %v, want %v", err, tt.wantErr)
			}
			calls, _ := s.stats()
			if e, err := fsys.Resolve(ctx, tt.path); err != nil || e.ID != 3 {
				t.Errorf("Resolve(%q) = %+v, %v: want a.txt", tt.path, e, err)
			}
			for _, p := range tt.gone {
				if _, err := fsys.Resolve(ctx, p); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("Resolve(%q) = %v, want not found", p, err)
				}
			}
			if after, _ := s.stats(); after != calls {
				t.Errorf("%d calls to find the renamed file: want the cache updated", after-calls)
			}
		})
	}
}

func TestWritesFollowARename(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	_, h := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: vfs.Access{Write: true, Delete: true},
		Share: shareRead})
	mustWrite(t, h, "mine", 0)
	if _, err := h.Rename(ctx, []string{"Docs", "b.txt"}, false); err != nil {
		t.Fatal(err)
	}
	if err := h.Cleanup(ctx, false); err != nil {
		t.Fatal(err)
	}
	if got, ok := s.named(2, "b.txt"); !ok || got != "mineinal" {
		t.Errorf("b.txt has %q (%t)", got, ok)
	}
}

func TestReconnectRegistersClassicHandlesAgain(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	_, file := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOverwrite, Access: vfs.Access{Write: true},
		Share: shareRead})
	_, folder := mustOpen(t, fsys, vfs.OpenRequest{Path: []string{"Docs"}, Disposition: vfs.DispositionOpen, Want: vfs.WantFolder,
		Access: vfs.Access{Delete: true}, Share: vfs.ShareAll})
	// Neither of these is registered again: the first has no Handle, and
	// Cleanup released the second's.
	mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: readOnly, Share: vfs.ShareAll})
	_, cleaned := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: readOnly,
		Share: vfs.Access{Read: true, Write: true}})
	if err := cleaned.Cleanup(ctx, false); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, file, "new", 0)
	_, before := s.stats()

	s.dropSession()
	fsys.Reconnected(false)
	if err := file.Flush(ctx); err != nil {
		t.Fatalf("Flush after a reconnect: %v", err)
	}
	if _, err := folder.Rename(ctx, []string{"Papers"}, false); err != nil {
		t.Fatalf("Rename after a reconnect: %v", err)
	}
	if got, gen := s.content(3); got != "new" || gen != 3 {
		t.Errorf("server has %q at generation %d: want the write committed once, not overwritten again", got, gen)
	}
	_, opens := s.stats()
	opens = opens[len(before):]
	if len(opens) != 2 {
		t.Fatalf("%d Opens to register again, want 2: %v", len(opens), opens)
	}
	for _, o := range opens {
		if o.GetPosix() || o.GetDisposition() != flarefsv1.Disposition_DISPOSITION_OPEN {
			t.Errorf("registered again with %v: want a classic open of what's there", o)
		}
		switch o.GetWant() {
		case flarefsv1.Want_WANT_FILE:
			if !sameAccess(o.GetAccess(), vfs.Access{Write: true}) || !sameAccess(o.GetShare(), shareRead) {
				t.Errorf("the file registered again with %v: want its own access and Share mode", o)
			}
		case flarefsv1.Want_WANT_FOLDER:
			if !sameAccess(o.GetAccess(), vfs.Access{Delete: true}) || !sameAccess(o.GetShare(), vfs.ShareAll) {
				t.Errorf("the folder registered again with %v: want its own access and Share mode", o)
			}
		default:
			t.Errorf("registered again with %v", o)
		}
	}
}

// attributesOf returns the attributes the server has for a file.
func (s *server) attributesOf(id uint64) uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.files[id].attributes
}

// TestOverwriteWaitsForTheCommit checks that an overwrite is made here alone:
// it makes no call and keeps the open's Handle, other Sessions have the file
// as it was until Cleanup, and the one Commit then takes the attributes too,
// whether or not the program wrote anything (#557).
func TestOverwriteWaitsForTheCommit(t *testing.T) {
	const hidden, directory = 0x2, 0x10
	for _, supersede := range []bool{false, true} {
		for _, wrote := range []string{"", "new"} {
			t.Run(fmt.Sprintf("supersede=%t, wrote %q", supersede, wrote), func(t *testing.T) {
				s := newServer()
				s.files[3].attributes = 0x1 | 0x100
				fsys := newWriteFS(t, s, t.TempDir())
				ctx := t.Context()
				_, h := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen,
					Access: vfs.Access{Read: true, Write: true}, Share: vfs.ShareAll})
				if got := readAll(t, h); got != "original" {
					t.Fatalf("read %q before", got)
				}
				_, other := mustOpen(t, fsys, classicRead)
				if got := readAll(t, other); got != "original" {
					t.Fatalf("read %q before", got)
				}
				calls := len(s.callKinds())
				e, err := h.Overwrite(ctx, supersede, hidden|directory)
				if err != nil {
					t.Fatal(err)
				}
				if e.Size != 0 || e.Attributes != hidden|archive || !e.Written.After(time.Unix(0, serverNow)) {
					t.Errorf("entry %+v: want it empty, with the new attributes, written now", e)
				}
				if got, err := fsys.GetInfo(ctx, 3); err != nil || got.Size != 0 || got.Attributes != hidden|archive {
					t.Errorf("GetInfo = %+v, %v: want what the overwrite left", got, err)
				}
				for name, f := range map[string]vfs.File{"the open": h, "another here": other} {
					if got := readAll(t, f); got != "" {
						t.Errorf("%s reads %q after: want it empty", name, got)
					}
				}
				if wrote != "" {
					mustWrite(t, h, wrote, 0)
				}
				if made := s.callKinds()[calls:]; len(made) != 0 {
					t.Errorf("calls %q before Cleanup, want none", made)
				}
				if got, gen := s.content(3); got != "original" || gen != 1 || s.attributesOf(3) != 0x1|0x100 {
					t.Errorf("before Cleanup the server has %q at Generation %d, attributes %#x: want the file as it was", got, gen, s.attributesOf(3))
				}
				if err := errors.Join(h.Cleanup(ctx, false), h.Close()); err != nil {
					t.Fatal(err)
				}
				if made := s.callKinds()[calls:]; !slices.Equal(made, []string{"commit", "release"}) {
					t.Errorf("calls %q, want one Commit and one Release", made)
				}
				if got, gen := s.content(3); got != wrote || gen != 2 || s.attributesOf(3) != hidden|archive {
					t.Errorf("the server has %q at Generation %d, attributes %#x: want %q at 2, with the overwrite's", got, gen, s.attributesOf(3), wrote)
				}
				if got, err := fsys.GetInfo(ctx, 3); err != nil || got.Size != uint64(len(wrote)) || got.Attributes != hidden|archive {
					t.Errorf("once saved, GetInfo = %+v, %v", got, err)
				}
			})
		}
	}
}

// TestOverwriteThatCantWaitForTheCommit checks that an overwrite the Commit
// can't make is still made on the server at once: by an open that supersedes
// the file with only delete access, whose Handle can't commit, and by one of
// a file another Session has changed since, without a Conflicted copy.
func TestOverwriteThatCantWaitForTheCommit(t *testing.T) {
	const hidden = 0x2
	t.Run("only delete access", func(t *testing.T) {
		s := newServer()
		fsys := newWriteFS(t, s, t.TempDir())
		_, h := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: vfs.Access{Delete: true}, Share: vfs.ShareAll})
		if _, err := h.Overwrite(t.Context(), true, hidden); err != nil {
			t.Fatal(err)
		}
		if got, gen := s.content(3); got != "" || gen != 2 || s.attributesOf(3) != hidden {
			t.Errorf("the server has %q at Generation %d, attributes %#x: want it overwritten", got, gen, s.attributesOf(3))
		}
	})
	for _, told := range []bool{false, true} {
		t.Run(fmt.Sprintf("changed elsewhere while disconnected, told=%t", told), func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir())
			_, h := mustOpen(t, fsys, classicWrite)
			s.dropSession()
			s.commitElsewhere(3, []byte("theirs"))
			if told {
				pushContent(s, fsys, 3)
			}
			// The Handle is being registered again as the overwrite is made.
			fsys.Reconnected(false)
			if _, err := h.Overwrite(t.Context(), false, hidden); err != nil {
				t.Fatal(err)
			}
			mustWrite(t, h, "new", 0)
			if err := h.Cleanup(t.Context(), false); err != nil {
				t.Fatal(err)
			}
			if got, _ := s.content(3); got != "new" {
				t.Errorf("the server has %q", got)
			}
			if got, ok := s.named(2, conflictedA); ok {
				t.Errorf("a Conflicted copy has %q", got)
			}
		})
	}
}

// TestOverwriteDuringASave checks an overwrite made while another open here
// saves the file. The save lands, as it was made first, and the overwrite
// goes on from it, with its attributes, which the save didn't have.
func TestOverwriteDuringASave(t *testing.T) {
	const hidden = 0x2
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	a, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, a, "mine", 0)
	var b vfs.Handle
	s.onUpload = func() {
		_, b = mustOpen(t, fsys, classicWrite)
		if _, err := b.Overwrite(ctx, false, hidden); err != nil {
			t.Error(err)
		}
	}
	if err := a.Flush(ctx); err != nil {
		t.Fatalf("a's Flush = %v", err)
	}
	if got, gen := s.content(3); got != "mineinal" || gen != 2 || s.attributesOf(3) != archive {
		t.Errorf("after a's save the server has %q at Generation %d, attributes %#x", got, gen, s.attributesOf(3))
	}
	mustWrite(t, b, "new", 0)
	if err := errors.Join(b.Cleanup(ctx, false), b.Close(), a.Close()); err != nil {
		t.Fatal(err)
	}
	if got, gen := s.content(3); got != "new" || gen != 3 || s.attributesOf(3) != hidden|archive {
		t.Errorf("the server has %q at Generation %d, attributes %#x", got, gen, s.attributesOf(3))
	}
	if n := fsys.work.Len(); n != 0 {
		t.Errorf("%d Working copies left", n)
	}
}

// TestAttributesSetAfterAnOverwrite checks that attributes set on a file whose
// overwrite isn't committed yet replace the overwrite's in its Commit, which
// would otherwise undo them, and that those set while it's being committed
// are sent once it has been.
func TestAttributesSetAfterAnOverwrite(t *testing.T) {
	const readOnly, hidden = uint32(0x1), uint32(0x2)
	for _, during := range []bool{false, true} {
		t.Run(fmt.Sprintf("during the Commit=%t", during), func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir())
			ctx := t.Context()
			_, h := mustOpen(t, fsys, classicWrite)
			if _, err := h.Overwrite(ctx, false, hidden); err != nil {
				t.Fatal(err)
			}
			mustWrite(t, h, "new", 0)
			attributes := readOnly | archive
			set := func() {
				e, err := fsys.SetInfo(ctx, 3, vfs.Info{Attributes: &attributes})
				if err != nil || e.Attributes != attributes || e.Size != 3 {
					t.Errorf("SetInfo = %+v, %v", e, err)
				}
			}
			want := []string{"commit", "release"}
			calls := len(s.callKinds())
			if during {
				s.onUpload = set
				want = []string{"commit", "set_info", "release"}
			} else {
				set()
			}
			if err := h.Cleanup(ctx, false); err != nil {
				t.Fatal(err)
			}
			if made := s.callKinds()[calls:]; !slices.Equal(made, want) {
				t.Errorf("calls %q, want %q", made, want)
			}
			if got := s.attributesOf(3); got != attributes {
				t.Errorf("the server has attributes %#x, want %#x", got, attributes)
			}
		})
	}
}

// TestOverwriteWhoseCommitLosesItsReply checks that the attributes arrive once
// a Commit whose reply was lost is found to have landed, or is sent again.
func TestOverwriteWhoseCommitLosesItsReply(t *testing.T) {
	const hidden = 0x2
	for _, landed := range []bool{false, true} {
		for _, wrote := range []string{"", "new"} {
			t.Run(fmt.Sprintf("landed=%t, wrote %q", landed, wrote), func(t *testing.T) {
				s := newServer()
				fsys := newWriteFS(t, s, t.TempDir())
				ctx := t.Context()
				_, h := mustOpen(t, fsys, classicWrite)
				if _, err := h.Overwrite(ctx, false, hidden); err != nil {
					t.Fatal(err)
				}
				if wrote != "" {
					mustWrite(t, h, wrote, 0)
				}
				losing(fsys, s, lose{"commit", landed, nil}, lose{"get_extents", false, errPastReconnect})
				if err := h.Flush(ctx); err == nil {
					t.Fatal("the first save succeeded, though its reply was lost")
				}
				if err := h.Cleanup(ctx, false); err != nil {
					t.Fatal(err)
				}
				if got, gen := s.content(3); got != wrote || gen != 2 || s.attributesOf(3) != hidden|archive {
					t.Errorf("the server has %q at Generation %d, attributes %#x", got, gen, s.attributesOf(3))
				}
				if got, ok := s.named(2, conflictedA); ok {
					t.Errorf("a Conflicted copy has %q", got)
				}
				if e, err := fsys.GetInfo(ctx, 3); err != nil || e.Attributes != hidden|archive {
					t.Errorf("GetInfo = %+v, %v", e, err)
				}
			})
		}
	}
}

// TestOverwriteCommittedToAnOlderServer checks that an overwrite made on a
// connection to a server that applies a Commit's attributes keeps them if a
// reconnect reaches one that doesn't before the Commit.
func TestOverwriteCommittedToAnOlderServer(t *testing.T) {
	const hidden = 0x2
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	_, h := mustOpen(t, fsys, classicWrite)
	if _, err := h.Overwrite(t.Context(), false, hidden); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, h, "new", 0)
	s.mu.Lock()
	s.ignoreAttributes = true
	s.mu.Unlock()
	if err := h.Cleanup(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if got, gen := s.content(3); got != "new" || gen != 2 || s.attributesOf(3) != hidden|archive {
		t.Errorf("the server has %q at Generation %d, attributes %#x", got, gen, s.attributesOf(3))
	}
}

// TestHandleOverwriteOnAnOlderServer checks the overwrite made on a server
// that doesn't apply a Commit's attributes: an Open that overwrites the file.
func TestHandleOverwriteOnAnOlderServer(t *testing.T) {
	const hidden = 0x2
	tests := []struct {
		name      string
		supersede bool
		want      flarefsv1.Disposition
	}{
		{"overwrite", false, flarefsv1.Disposition_DISPOSITION_OVERWRITE},
		{"supersede", true, flarefsv1.Disposition_DISPOSITION_SUPERSEDE},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			s.ignoreAttributes = true
			fsys := newWriteFS(t, s, t.TempDir())
			ctx := t.Context()
			_, h := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen,
				Access: vfs.Access{Read: true, Write: true}, Share: shareRead})
			if got := readAll(t, h); got != "original" {
				t.Fatalf("read %q before", got)
			}
			_, before := s.stats()
			e, err := h.Overwrite(ctx, tt.supersede, hidden)
			if err != nil {
				t.Fatal(err)
			}
			if e.Size != 0 || e.Generation != 2 || e.Attributes != hidden {
				t.Errorf("entry %+v: want it overwritten, with the new attributes", e)
			}
			_, opens := s.stats()
			if opens = opens[len(before):]; len(opens) != 1 {
				t.Fatalf("%d Opens, want 1", len(opens))
			}
			if o := opens[0]; o.GetDisposition() != tt.want || o.GetAttributes() != hidden || o.GetPosix() ||
				!sameAccess(o.GetShare(), shareRead) || !slices.Equal(o.GetPath(), aPath) {
				t.Errorf("Open = %v: want the open's own, overwriting", o)
			}
			if _, _, handles := s.counts(); handles != 1 {
				t.Errorf("%d Handles: want the first released for the second", handles)
			}
			if got := readAll(t, h); got != "" {
				t.Errorf("reads %q after: want it empty", got)
			}
			mustWrite(t, h, "new", 0)
			if err := h.Cleanup(ctx, false); err != nil {
				t.Fatal(err)
			}
			if got, gen := s.content(3); got != "new" || gen != 3 {
				t.Errorf("server has %q at generation %d", got, gen)
			}
			if _, _, handles := s.counts(); handles != 0 {
				t.Errorf("%d Handles left after Cleanup", handles)
			}
		})
	}
}

// TestOverwriteDoesntWaitForTheRelease checks that an Overwrite made on the
// server, here an older one, releases the first Handle without waiting for the reply, as that would add a round
// trip to every overwrite on Windows (#511), and that the Release is still
// sent before it returns, so this Session's next call reaches the server
// after it.
func TestOverwriteDoesntWaitForTheRelease(t *testing.T) {
	s := newServer()
	s.ignoreAttributes = true
	fsys := newWriteFS(t, s, t.TempDir())
	_, h := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen,
		Access: vfs.Access{Read: true, Write: true}, Share: shareRead})
	hold := make(chan struct{})
	defer close(hold)
	s.mu.Lock()
	s.holdReleases = hold
	s.mu.Unlock()

	done := make(chan error, 1)
	go func() { _, err := h.Overwrite(t.Context(), false, 0); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Overwrite = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Overwrite waited for the Release's reply")
	}
	kinds := s.callKinds()
	if n := len(kinds); n < 2 || kinds[n-2] != "open" || kinds[n-1] != "release" {
		t.Errorf("calls %q: want the Open, then the first Handle's Release, sent before Overwrite returns", kinds)
	}
	if _, _, handles := s.counts(); handles != 1 {
		t.Errorf("%d Handles: want the first released for the second", handles)
	}
}

// TestCloseDoesntWaitForTheRelease checks that a Close without Cleanup, as
// when the kernel refuses an open the server granted (#515), releases the
// Handle without waiting for the reply (#511), and that the Release is sent
// before Close returns, so this Session's next Open reaches the server after
// it.
func TestCloseDoesntWaitForTheRelease(t *testing.T) {
	writer := vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: vfs.Access{Read: true, Write: true}, Share: shareRead}
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	_, h, err := fsys.Open(t.Context(), writer)
	if err != nil {
		t.Fatal(err)
	}
	hold := make(chan struct{})
	defer close(hold)
	s.mu.Lock()
	s.holdReleases = hold
	s.mu.Unlock()

	done := make(chan error, 1)
	go func() { done <- h.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Close = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close waited for the Release's reply")
	}
	if _, _, handles := s.counts(); handles != 0 {
		t.Errorf("%d Handles left after Close: want the Release sent before it returns", handles)
	}
	mustOpen(t, fsys, writer)
	kinds := s.callKinds()
	release, open := slices.Index(kinds, "release"), len(kinds)-1
	if release < 0 || kinds[open] != "open" || release > open {
		t.Errorf("calls %q: want the Release, then the next Open", kinds)
	}
}

// TestCloseForgetsADeletePendingFileReleasedOnceReconnected checks that a
// Close whose Release goes once the connection is back drops the file's
// entry from the cache when that Release is answered, as it removes a file
// another Session marked. A lookup in between, after the Session was
// resumed, would otherwise leave the removed file cached.
func TestCloseForgetsADeletePendingFileReleasedOnceReconnected(t *testing.T) {
	defer func(d time.Duration) { releaseRetry = d }(releaseRetry)
	releaseRetry = 10 * time.Millisecond
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	_, h, err := fsys.Open(ctx, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: vfs.Access{Write: true}, Share: vfs.ShareAll})
	if err != nil {
		t.Fatal(err)
	}
	// Another Session marks it, and the cache hears of it.
	s.mu.Lock()
	s.files[3].deletePending = true
	s.sendErr = fmt.Errorf("sending: %w", session.ErrDisconnected)
	s.releaseErr = session.ErrDisconnected
	s.mu.Unlock()
	fsys.Stale(3)

	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	// Before the Release reaches the server, a lookup finds the file.
	if e, err := fsys.Lookup(ctx, 2, "a.txt"); err != nil || !e.DeletePending {
		t.Fatalf("Lookup before the Release = %+v, %v: want it Delete pending", e, err)
	}
	s.mu.Lock()
	s.sendErr, s.releaseErr = nil, nil
	s.mu.Unlock()
	waitFor(t, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		_, ok := s.files[3]
		return !ok
	}, "the Release to remove the file")
	waitFor(t, func() bool {
		_, err := fsys.Lookup(ctx, 2, "a.txt")
		return errors.Is(err, fs.ErrNotExist)
	}, "a lookup not to find the removed file")
}

// TestConflictedCopyLostAtCleanup makes the calls the WinFsp adapter makes
// for one save, a Cleanup and then, as it failed, a Flush and a Close at the
// final close, with the reply to the Conflicted copy's CreateFile lost at
// Cleanup, though it landed. One copy is left (#629).
func TestConflictedCopyLostAtCleanup(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	losing(fsys, s, lose{"create_file", true, nil}, lose{"create_file", true, nil})
	_, h := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen,
		Access: vfs.Access{Read: true, Write: true}, Share: shareRead})
	mustWrite(t, h, "mine", 0)
	s.commitElsewhere(3, []byte("theirs"))
	if err := h.Cleanup(t.Context(), false); err == nil {
		t.Fatal("Cleanup succeeded, though the copy's replies were lost")
	}
	if err := h.Flush(t.Context()); !errors.Is(err, vfs.ErrChangedElsewhere) {
		t.Errorf("Flush at the final close = %v, want vfs.ErrChangedElsewhere", err)
	}
	if err := h.Close(); err != nil {
		t.Error(err)
	}
	wantOneCopy(t, s, "conflicted copy", "mineinal")
}

// TestCommitInDoubtAtCleanup makes the calls the WinFsp adapter makes for
// one save, a Cleanup and then, as it failed, a Flush and a Close at the
// final close, with the reply to the Commit at Cleanup lost, though it
// landed. The save is in the file, with no Conflicted copy (#605).
func TestCommitInDoubtAtCleanup(t *testing.T) {
	tests := []struct {
		name string
		lose []lose
		// pushed has a push report the Commit's Generation before the
		// final close.
		pushed bool
	}{
		{"as it is", []lose{{"commit", true, session.ErrNoReply}}, false},
		{"after a push", []lose{{"commit", true, session.ErrNoReply}}, true},
		{"after a push, with the check at the final close failing", []lose{{"commit", true, session.ErrNoReply}, {"get_extents", false, errPastReconnect}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir())
			losing(fsys, s, tt.lose...)
			_, h := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen,
				Access: vfs.Access{Read: true, Write: true}, Share: shareRead})
			mustWrite(t, h, "mine", 0)
			if err := h.Cleanup(t.Context(), false); err == nil {
				t.Fatal("Cleanup succeeded, though the Commit's reply was lost")
			}
			if tt.pushed {
				fsys.Apply([]*flarefsv1.Change{s.contentChange(3)})
			}
			// With the check failing, the save may fail too, but isn't taken
			// for another machine's change.
			if err := h.Flush(t.Context()); err != nil && (len(tt.lose) == 1 || errors.Is(err, vfs.ErrChangedElsewhere)) {
				t.Errorf("Flush at the final close = %v", err)
			}
			if err := h.Close(); err != nil {
				t.Error(err)
			}
			if got, _ := s.content(3); got != "mineinal" {
				t.Errorf("the file has %q", got)
			}
			if copies := s.copies("conflicted copy"); len(copies) > 0 {
				t.Errorf("Conflicted copies %q", copies)
			}
		})
	}
}

// TestOverwriteWhoseOlderServerIsOutOfTouch checks that an overwrite's
// attributes aren't taken for saved when the Commit went to an older server
// than the overwrite was made on: with its reply lost, or reached only as the
// Commit was sent.
func TestOverwriteWhoseOlderServerIsOutOfTouch(t *testing.T) {
	const hidden = 0x2
	overwritten := func(t *testing.T) (*server, *FS, vfs.Handle) {
		t.Helper()
		s := newServer()
		fsys := newWriteFS(t, s, t.TempDir())
		_, h := mustOpen(t, fsys, classicWrite)
		if _, err := h.Overwrite(t.Context(), false, hidden); err != nil {
			t.Fatal(err)
		}
		mustWrite(t, h, "new", 0)
		return s, fsys, h
	}
	check := func(t *testing.T, s *server) {
		t.Helper()
		if got, gen := s.content(3); got != "new" || gen != 2 || s.attributesOf(3) != hidden|archive {
			t.Errorf("the server has %q at Generation %d, attributes %#x", got, gen, s.attributesOf(3))
		}
	}
	t.Run("settled by an open", func(t *testing.T) {
		s, fsys, h := overwritten(t)
		s.mu.Lock()
		s.ignoreAttributes = true
		s.mu.Unlock()
		losing(fsys, s, lose{"commit", true, nil}, lose{"get_extents", false, errPastReconnect})
		if err := h.Flush(t.Context()); err == nil {
			t.Fatal("the save succeeded, though its reply was lost")
		}
		if ok, err := fsys.settleDoubts(t.Context(), 3, 2, h.(*handle).copy); !ok || err != nil {
			t.Fatalf("settleDoubts = %t, %v", ok, err)
		}
		if err := h.Cleanup(t.Context(), false); err != nil {
			t.Fatal(err)
		}
		check(t, s)
	})
	t.Run("reached while the Commit waits for a reconnect", func(t *testing.T) {
		s, fsys, h := overwritten(t)
		// Built for the newer server, and sent to the older one.
		first := true
		fsys.acceptsAttributes = func() bool {
			if first {
				first = false
				s.mu.Lock()
				s.ignoreAttributes = true
				s.mu.Unlock()
			}
			return true
		}
		if err := h.Cleanup(t.Context(), false); err != nil {
			t.Fatal(err)
		}
		check(t, s)
	})
	t.Run("after a reconnect to a newer server", func(t *testing.T) {
		s, fsys, h := overwritten(t)
		asked := 0
		fsys.acceptsAttributes = func() bool { asked++; return asked > 1 }
		losing(fsys, s, lose{"commit", true, nil})
		if err := h.Cleanup(t.Context(), false); err != nil {
			t.Fatal(err)
		}
		check(t, s)
	})
}

// TestAttributesSetDuringASaveThatConflicts checks that attributes set on the
// file while an overwrite's Commit runs reach the file, though the Commit's
// content goes to a Conflicted copy.
func TestAttributesSetDuringASaveThatConflicts(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	_, h := mustOpen(t, fsys, classicWrite)
	if _, err := h.Overwrite(ctx, false, 0x2); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, h, "mine", 0)
	s.commitElsewhere(3, []byte("theirs"))
	const attributes = 0x1 | archive
	set := false
	s.onUpload = func() {
		if set {
			return
		}
		set = true
		if _, err := fsys.SetInfo(ctx, 3, vfs.Info{Attributes: new(uint32(attributes))}); err != nil {
			t.Error(err)
		}
	}
	if err := h.Flush(ctx); !errors.Is(err, vfs.ErrChangedElsewhere) {
		t.Fatalf("Flush = %v, want ErrChangedElsewhere", err)
	}
	if got, ok := s.named(2, conflictedA); !ok || got != "mine" {
		t.Errorf("the Conflicted copy has %q, %t", got, ok)
	}
	if got, _ := s.content(3); got != "theirs" || s.attributesOf(3) != attributes {
		t.Errorf("the file has %q, attributes %#x, want %#x", got, s.attributesOf(3), attributes)
	}
}
