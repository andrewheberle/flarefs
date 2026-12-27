package volume

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// TestWritesAfterCleanupAreCommitted writes through an open Cleanup has
// released, as Windows does for a view that outlived the close, then
// flushes it, as Close does (ADR 0047). The file is opened again to commit
// them, or if it can't be, they go to a Conflicted copy.
func TestWritesAfterCleanupAreCommitted(t *testing.T) {
	const late = "late"
	sharing := func(o *flarefsv1.Open) error {
		if o.GetDisposition() == flarefsv1.Disposition_DISPOSITION_OPEN {
			return refusal(flarefsv1.Code_CODE_SHARING_VIOLATION)
		}
		return nil
	}
	tests := []struct {
		name string
		// before is written before Cleanup, and noLate writes nothing
		// after it.
		before string
		noLate bool
		// since happens between Cleanup and the late write, and during
		// while the late write's Commit uploads.
		since, during func(t *testing.T, s *server, fsys *FS)
		opens         int    // of the file after Cleanup, that setOnOpen's hook let through
		content       string // of the file; "" if it's gone
		conflicted    string
		wantErr       error
	}{
		{name: "nothing written after", before: "mine", noLate: true, content: "mineinal"},
		{name: "first written after", opens: 1, content: "lateinal"},
		{name: "written before and after", before: "minemine", opens: 1, content: "latemine"},
		{
			name: "renamed since", before: "mine",
			since: func(t *testing.T, _ *server, fsys *FS) {
				_, h := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: vfs.Access{Delete: true}, Share: vfs.ShareAll})
				if _, err := h.Rename(t.Context(), []string{"Docs", "b.txt"}, false); err != nil {
					t.Fatal(err)
				}
				if err := errors.Join(h.Cleanup(t.Context(), false), h.Close()); err != nil {
					t.Fatal(err)
				}
			},
			opens: 2, content: "lateinal",
		},
		{
			name: "another Session is writing it", before: "mine",
			since:   func(_ *testing.T, s *server, _ *FS) { s.setOnOpen(sharing) },
			content: "mineinal", conflicted: "lateinal", wantErr: vfs.ErrChangedElsewhere,
		},
		{
			name: "another Session changed it", before: "mine",
			since: func(_ *testing.T, s *server, _ *FS) { s.commitElsewhere(3, []byte("theirs")) },
			opens: 1, content: "theirs", conflicted: "lateinal", wantErr: vfs.ErrChangedElsewhere,
		},
		{
			name: "another file has its name", before: "mine",
			since: func(_ *testing.T, s *server, _ *FS) {
				s.mu.Lock()
				defer s.mu.Unlock()
				s.files[3].name = "a-old.txt"
				s.files[50] = &sfile{parent: 2, name: "a.txt", gen: 1}
			},
			opens: 1, content: "mineinal", conflicted: "lateinal", wantErr: vfs.ErrChangedElsewhere,
		},
		{
			name: "deleted since", before: "mine",
			since: func(_ *testing.T, s *server, _ *FS) {
				s.mu.Lock()
				defer s.mu.Unlock()
				delete(s.files, 3)
			},
			opens: 1, conflicted: "lateinal", wantErr: vfs.ErrChangedElsewhere,
		},
		{
			name: "reconnected since", before: "mine",
			since: func(_ *testing.T, s *server, fsys *FS) {
				s.dropSession()
				fsys.Reconnected(false)
			},
			opens: 1, content: "lateinal",
		},
		{
			name: "reconnected during the Commit", before: "mine",
			during: func(_ *testing.T, s *server, fsys *FS) {
				s.dropSession()
				fsys.Reconnected(false)
			},
			opens: 2, content: "lateinal",
		},
		{
			// It shares writing, so it stands in the way of the open the
			// application made, which didn't, but not of the late save's.
			name: "reconnected during the Commit, with another Session reading it", before: "mine",
			during: func(_ *testing.T, s *server, fsys *FS) {
				s.setOnOpen(func(o *flarefsv1.Open) error {
					if o.GetDisposition() == flarefsv1.Disposition_DISPOSITION_OPEN && !sameAccess(o.GetShare(), vfs.ShareAll) {
						return refusal(flarefsv1.Code_CODE_SHARING_VIOLATION)
					}
					return nil
				})
				s.dropSession()
				fsys.Reconnected(false)
			},
			opens: 2, content: "lateinal",
		},
		{
			name: "the open doesn't reach the server", before: "mine",
			since: func(_ *testing.T, s *server, _ *FS) {
				s.setOnOpen(func(*flarefsv1.Open) error { return fmt.Errorf("sending: %w", session.ErrDisconnected) })
			},
			content: "mineinal", wantErr: session.ErrDisconnected,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir())
			// It shares reading alone, so opening it again as it was opened
			// would clash with another Session's readers.
			_, h := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: vfs.Access{Read: true, Write: true}, Share: shareRead})
			if tt.before != "" {
				mustWrite(t, h, tt.before, 0)
			}
			if err := h.Cleanup(t.Context(), false); err != nil {
				t.Fatal(err)
			}
			_, opened := s.stats()
			if tt.since != nil {
				tt.since(t, s, fsys)
			}
			if !tt.noLate {
				mustWrite(t, h, late, 0)
			}
			if tt.during != nil {
				s.mu.Lock()
				s.onUpload = func() { tt.during(t, s, fsys) }
				s.mu.Unlock()
			}

			if err := h.Flush(t.Context()); !errors.Is(err, tt.wantErr) {
				t.Errorf("Flush = %v, want %v", err, tt.wantErr)
			}
			if err := h.Close(); err != nil {
				t.Errorf("Close: %v", err)
			}

			if tt.content != "" {
				if got, _ := s.content(3); got != tt.content {
					t.Errorf("the file has %q, want %q", got, tt.content)
				}
			}
			if got, _ := s.named(2, conflictedA); got != tt.conflicted {
				t.Errorf("the Conflicted copy has %q, want %q", got, tt.conflicted)
			}
			_, after := s.stats()
			after = slices.DeleteFunc(after[len(opened):], func(o *flarefsv1.Open) bool {
				return o.GetDisposition() != flarefsv1.Disposition_DISPOSITION_OPEN
			})
			if len(after) != tt.opens {
				t.Errorf("%d opens of the file after Cleanup, want %d: %v", len(after), tt.opens, after)
			}
			waitFor(t, func() bool { _, _, handles := s.counts(); return handles == 0 }, "every Handle to be released")
		})
	}
}

// TestWritesAfterCleanupOpenToWriteAlone checks the open that commits late
// writes: it asks only to write, and shares everything, so it's refused
// only by another Session that writes the file or keeps writers out.
func TestWritesAfterCleanupOpenToWriteAlone(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	_, h := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: vfs.Access{Read: true, Write: true, Delete: true}, Share: vfs.Access{}})
	if err := h.Cleanup(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, h, "late", 0)
	if err := errors.Join(h.Flush(t.Context()), h.Close()); err != nil {
		t.Fatal(err)
	}
	_, opens := s.stats()
	o := opens[len(opens)-1]
	if !sameAccess(o.GetAccess(), vfs.Access{Write: true}) || !sameAccess(o.GetShare(), vfs.ShareAll) || o.GetDisposition() != flarefsv1.Disposition_DISPOSITION_OPEN {
		t.Errorf("opened again with %v, want write access alone, sharing everything", o)
	}
}

// TestWritesAfterCleanupRefusedNamesTheWriter checks that a refusal logs
// who has the file, as other refused opens for writing do.
func TestWritesAfterCleanupRefusedNamesTheWriter(t *testing.T) {
	s := newServer()
	var logged logBuffer
	fsys := newWriteFS(t, s, t.TempDir(), func(o *Options) { o.Logger = slog.New(slog.NewTextHandler(&logged, nil)) })
	_, h := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: vfs.Access{Read: true, Write: true}, Share: shareRead})
	if err := h.Cleanup(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, h, "late", 0)
	s.mu.Lock()
	s.holders = map[uint64][]*flarefsv1.Holder{3: {
		{Principal: "writer@example.com", Machine: "WRITER", Access: &flarefsv1.Access{Read: true, Write: true}},
	}}
	s.mu.Unlock()
	s.setOnOpen(func(o *flarefsv1.Open) error {
		if o.GetDisposition() == flarefsv1.Disposition_DISPOSITION_OPEN {
			return refusal(flarefsv1.Code_CODE_SHARING_VIOLATION)
		}
		return nil
	})
	if err := h.Flush(t.Context()); !errors.Is(err, vfs.ErrChangedElsewhere) {
		t.Errorf("Flush = %v, want vfs.ErrChangedElsewhere", err)
	}
	if err := h.Close(); err != nil {
		t.Error(err)
	}
	waitFor(t, func() bool {
		out := logged.String()
		return strings.Contains(out, "level=ERROR") && strings.Contains(out, "machine=WRITER")
	}, "an error, and the writer's machine, to be logged")
}

// TestFirstWriteAfterCleanupAndAnotherSessionsChange checks that an open that
// never read or wrote its file can't be written once this Session knows that
// another has changed it: there's no telling which version its view shows
// (#434). Windows reads a page before it changes part of it, so it shouldn't
// happen.
func TestFirstWriteAfterCleanupAndAnotherSessionsChange(t *testing.T) {
	s := newServer()
	var logged logBuffer
	fsys := newWriteFS(t, s, t.TempDir(), func(o *Options) { o.Logger = slog.New(slog.NewTextHandler(&logged, nil)) })
	_, h := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: vfs.Access{Read: true, Write: true}, Share: shareRead})
	if err := h.Cleanup(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	s.commitElsewhere(3, []byte("theirs"))
	fsys.Apply([]*flarefsv1.Change{s.contentChange(3)})
	// The kernel writes a view back in pieces, each of which is refused.
	for range 3 {
		if _, err := h.WriteAt(t.Context(), []byte("late"), 0); !errors.Is(err, vfs.ErrChangedElsewhere) {
			t.Errorf("WriteAt = %v, want vfs.ErrChangedElsewhere", err)
		}
	}
	// A program that doesn't flush its view isn't told, so the log is.
	if n := strings.Count(logged.String(), "level=WARN"); n != 1 || !strings.Contains(logged.String(), "that's lost") {
		t.Errorf("logged %d warnings, want one that the write is lost: %s", n, logged.String())
	}
	if err := errors.Join(h.Flush(t.Context()), h.Close()); err != nil {
		t.Error(err)
	}
	if got, _ := s.content(3); got != "theirs" {
		t.Errorf("the file has %q, want the other Session's change", got)
	}
}

// TestFirstWriteAfterCleanupBeforeThePush checks that such a write that comes
// before the push of the other Session's change goes on the version opened,
// whose extents came with the Open (#512), and so to a Conflicted copy.
func TestFirstWriteAfterCleanupBeforeThePush(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	_, h := mustOpen(t, fsys, vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: vfs.Access{Read: true, Write: true}, Share: shareRead})
	if err := h.Cleanup(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	s.commitElsewhere(3, []byte("theirs"))
	mustWrite(t, h, "late", 0)
	if err := h.Flush(t.Context()); !errors.Is(err, vfs.ErrChangedElsewhere) {
		t.Errorf("Flush = %v, want vfs.ErrChangedElsewhere", err)
	}
	if err := h.Close(); err != nil {
		t.Error(err)
	}
	if got, _ := s.content(3); got != "theirs" {
		t.Errorf("the file has %q, want the other Session's change", got)
	}
	names := s.copies("conflicted copy")
	if len(names) != 1 {
		t.Fatalf("Conflicted copies %q, want one", names)
	}
	if got, _ := s.named(2, names[0]); got != "lateinal" {
		t.Errorf("the Conflicted copy has %q, want the write on the version opened", got)
	}
}
