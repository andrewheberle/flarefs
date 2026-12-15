package volume

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

func TestSpace(t *testing.T) {
	tests := []struct {
		name  string
		usage *session.Usage
		want  vfs.Space
	}{
		{"before the Hello", nil, vfs.Space{Total: 1 << 50, Free: 1 << 50}},
		{"unlimited", &session.Usage{Used: 400}, vfs.Space{Total: 1 << 50, Free: 1<<50 - 400}},
		{"with a size", &session.Usage{Limited: true, Size: 1000, Used: 400}, vfs.Space{Total: 1000, Free: 600}},
		{"full", &session.Usage{Limited: true, Size: 1000, Used: 1000}, vfs.Space{Total: 1000}},
		{"over the size", &session.Usage{Limited: true, Size: 1000, Used: 1500}, vfs.Space{Total: 1000}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fsys := newWriteFS(t, newServer(), t.TempDir())
			if tt.usage != nil {
				fsys.SetUsage(*tt.usage)
			}
			if got := fsys.Space(); got != tt.want {
				t.Errorf("Space() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestGrowthPastTheSizeIsRefused checks that a write or size change that
// would take the Used space and this machine's unsaved growth past the
// Volume size fails at once, while shrinks and writes within the file's
// size go on (ADR 0037).
func TestGrowthPastTheSizeIsRefused(t *testing.T) {
	s := newServer() // a.txt holds "original", 8 bytes
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	fsys.SetUsage(session.Usage{Limited: true, Size: 20, Used: 8})
	h, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	mustWrite(t, h, "0123456789ab", 8) // to 20 bytes: exactly full
	if got := fsys.Space(); got != (vfs.Space{Total: 20}) {
		t.Errorf("after growing to the size, Space() = %+v", got)
	}
	if _, err := h.WriteAt(ctx, []byte("!"), 20); !errors.Is(err, vfs.ErrNoSpace) {
		t.Errorf("a write past the size: %v, want ErrNoSpace", err)
	}
	if err := h.Truncate(ctx, 21); !errors.Is(err, vfs.ErrNoSpace) {
		t.Errorf("extending past the size: %v, want ErrNoSpace", err)
	}
	mustWrite(t, h, "O", 0) // within the file's size
	if err := h.Truncate(ctx, 10); err != nil {
		t.Errorf("a shrink: %v", err)
	}
	if got := fsys.Space(); got != (vfs.Space{Total: 20, Free: 10}) {
		t.Errorf("after shrinking to 10 bytes, Space() = %+v", got)
	}
	// A second file's growth counts with the first's.
	_, other, err := fsys.Create(ctx, 2, "b.txt", vfs.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	mustWrite(t, other, "0123456789", 0)
	if _, err := other.WriteAt(ctx, []byte("!"), 10); !errors.Is(err, vfs.ErrNoSpace) {
		t.Errorf("a second file's write past the size: %v, want ErrNoSpace", err)
	}
	if got := readAll(t, h); got != "Original01" {
		t.Errorf("a.txt reads %q", got)
	}
	if commits, _, _ := s.counts(); commits != 0 {
		t.Errorf("%d Commits: the refusals should need no call", commits)
	}
}

// TestCommitSettlesGrowth checks that a Commit stops counting the file's
// growth, which the server's Used space now has.
func TestCommitSettlesGrowth(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	ctx := t.Context()
	fsys.SetUsage(session.Usage{Limited: true, Size: 20, Used: 8})
	h, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	mustWrite(t, h, "0123456789ab", 8)
	if err := h.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	// The push that follows the Commit.
	fsys.SetUsage(session.Usage{Limited: true, Size: 20, Used: 20})
	if got := fsys.Space(); got != (vfs.Space{Total: 20}) {
		t.Errorf("after the Commit, Space() = %+v: the growth is counted twice or not at all", got)
	}
	fsys.SetUsage(session.Usage{Limited: true, Size: 30, Used: 20})
	mustWrite(t, h, "0123456789", 20)
	if _, err := h.WriteAt(ctx, []byte("!"), 30); !errors.Is(err, vfs.ErrNoSpace) {
		t.Errorf("a write past the new size: %v, want ErrNoSpace", err)
	}
}

func TestUnlimitedVolumeRefusesNothing(t *testing.T) {
	fsys := newWriteFS(t, newServer(), t.TempDir())
	fsys.SetUsage(session.Usage{Used: 1 << 40})
	h, err := fsys.OpenWrite(t.Context(), 3, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	mustWrite(t, h, strings.Repeat("x", 1000), 0)
	if err := h.Truncate(t.Context(), 1<<20); err != nil {
		t.Errorf("extending on an unlimited Volume: %v", err)
	}
}

// TestFullVolumeRefusalKeepsTheWorkingCopy checks that a save the server
// refuses because the Volume is full fails with ErrNoSpace, keeps the
// changes in the Working copy, and logs that the Volume is full.
func TestFullVolumeRefusalKeepsTheWorkingCopy(t *testing.T) {
	s := newServer()
	var logged bytes.Buffer
	fsys := newWriteFS(t, s, t.TempDir(), func(o *Options) { o.Logger = slog.New(slog.NewTextHandler(&logged, nil)) })
	ctx := t.Context()
	h, err := fsys.OpenWrite(ctx, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	mustWrite(t, h, " and more", 8)
	s.mu.Lock()
	s.refuseCommits = flarefsv1.Code_CODE_NO_SPACE
	s.mu.Unlock()
	if err := h.Flush(ctx); !errors.Is(err, vfs.ErrNoSpace) {
		t.Fatalf("Flush: %v, want ErrNoSpace", err)
	}
	if !strings.Contains(logged.String(), "the Volume is full") {
		t.Errorf("logged %q: want a line saying the Volume is full", logged.String())
	}
	if e, err := fsys.GetInfo(ctx, 3); err != nil || e.Size != 17 {
		t.Errorf("GetInfo = %v, %v: want the Working copy's 17 bytes", e, err)
	}
	// Once there's room, the next save commits the changes kept.
	s.mu.Lock()
	s.refuseCommits = flarefsv1.Code_CODE_UNSPECIFIED
	s.mu.Unlock()
	if err := h.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.content(3); got != "original and more" {
		t.Errorf("server has %q", got)
	}
}
