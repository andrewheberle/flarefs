package volume

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/work"
)

// TestErrorsQuoteNamesOnlyWithNames checks that a failed operation's error,
// and the spans that record it, name files only by their extensions unless
// names are allowed (#185). The server's refusal quotes the name too, as
// the Worker's refusals do.
func TestErrorsQuoteNamesOnlyWithNames(t *testing.T) {
	refused := func(name string) error {
		return &session.RefusalError{Code: flarefsv1.Code_CODE_EXISTS, Detail: `"` + name + `" already exists`}
	}
	writer := vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: vfs.Access{Read: true, Write: true, Delete: true},
		Share: shareRead}
	tests := []struct {
		name string
		// secret is a name that mustn't appear without names, and ext the
		// extension that appears instead.
		secret, ext string
		// fail is the kind of call the server refuses, once open has
		// opened writer if it's set.
		fail string
		open bool
		do   func(ctx context.Context, f *FS, h vfs.Handle) error
	}{
		{name: "an open", secret: "Q3 report.docx", ext: ".docx", fail: "open",
			do: func(ctx context.Context, f *FS, _ vfs.Handle) error {
				_, _, err := f.Open(ctx, vfs.OpenRequest{Path: []string{"Docs", "Q3 report.docx"}, Disposition: vfs.DispositionCreate,
					Access: vfs.Access{Write: true}, Share: shareRead})
				return err
			}},
		{name: "a rename through a Handle", secret: "Q3 report.docx", ext: ".docx", fail: "rename", open: true,
			do: func(ctx context.Context, _ *FS, h vfs.Handle) error {
				_, err := h.Rename(ctx, []string{"Docs", "Q3 report.docx"}, false)
				return err
			}},
		{name: "an overwrite", secret: "a.txt", ext: ".txt", fail: "open", open: true,
			do: func(ctx context.Context, _ *FS, h vfs.Handle) error {
				_, err := h.Overwrite(ctx, false, 0)
				return err
			}},
		{name: "a create", secret: "Q3 report.docx", ext: ".docx", fail: "open",
			do: func(ctx context.Context, f *FS, _ vfs.Handle) error {
				_, _, err := f.Create(ctx, 2, "Q3 report.docx", vfs.CreateOptions{})
				return err
			}},
		{name: "a new folder", secret: "Q3 reports", ext: "", fail: "open",
			do: func(ctx context.Context, f *FS, _ vfs.Handle) error {
				_, err := f.Mkdir(ctx, 2, "Q3 reports")
				return err
			}},
		{name: "a remove", secret: "a.txt", ext: ".txt", fail: "unlink",
			do: func(ctx context.Context, f *FS, _ vfs.Handle) error {
				return f.Unlink(ctx, 2, "a.txt", false)
			}},
		{name: "a rename", secret: "Q3 report.docx", ext: ".docx", fail: "posix_rename",
			do: func(ctx context.Context, f *FS, _ vfs.Handle) error {
				_, err := f.Rename(ctx, 2, "a.txt", 2, "Q3 report.docx")
				return err
			}},
		{name: "creating a Conflicted copy", secret: "Q3 report", ext: ".docx", fail: "open",
			do: func(ctx context.Context, f *FS, _ vfs.Handle) error {
				_, err := f.saveBeside(ctx, work.State{ID: 3, Path: []string{"Docs", "Q3 report.docx"}}, work.ConflictName,
					strings.NewReader(""), 0, nil, nil)
				return err
			}},
		{name: "committing a Conflicted copy", secret: "Q3 report", ext: ".docx", fail: "commit",
			do: func(ctx context.Context, f *FS, _ vfs.Handle) error {
				_, err := f.saveBeside(ctx, work.State{ID: 3, Path: []string{"Docs", "Q3 report.docx"}}, work.ConflictName,
					strings.NewReader(""), 0, nil, nil)
				return err
			}},
	}
	for _, tt := range tests {
		for _, names := range []bool{false, true} {
			name := tt.name + ", without names"
			if names {
				name = tt.name + ", with names"
			}
			t.Run(name, func(t *testing.T) {
				withNames(t, names)
				s := &recordingSession{
					replies: map[string]*flarefsv1.Reply{
						"open":    openReply(&flarefsv1.Entry{Id: 9, Parent: 2, Name: tt.secret, Kind: flarefsv1.Kind_KIND_FILE}, 7, true),
						"release": released,
					},
					errs: map[string]error{},
				}
				var h vfs.Handle
				f := newNamespaceFS(t, s)
				if tt.open {
					s.replies["open"] = openReply(aTxt, 7, false)
					_, h = mustOpen(t, f, writer)
				}
				s.mu.Lock()
				s.errs[tt.fail] = refused(tt.secret)
				s.mu.Unlock()

				var err error
				spans := traced(t, func(ctx context.Context) error {
					err = tt.do(ctx, f, h)
					return err
				})
				if err == nil {
					t.Fatal("the operation succeeded, want it refused")
				}
				for what, text := range map[string]string{"the error": err.Error(), "the spans": spans} {
					if got := strings.Contains(text, tt.secret); got != names {
						t.Errorf("%s has the name %v, want %v: %s", what, got, names, text)
					}
				}
				if want := `"*` + tt.ext + `"`; !names && !strings.Contains(err.Error(), want) {
					t.Errorf("the error %q doesn't have %s", err, want)
				}
				if !strings.Contains(spans, `"Code":"Error"`) {
					t.Errorf("no span recorded the error: %s", spans)
				}
			})
		}
	}
}

// withNames allows names, or not, for the rest of the test.
func withNames(t *testing.T, on bool) {
	t.Helper()
	was := tracing.Names()
	tracing.SetNames(on)
	t.Cleanup(func() { tracing.SetNames(was) })
}

// traced runs do inside a span, with tracing on, and returns every span
// exported, as JSON.
func traced(t *testing.T, do func(ctx context.Context) error) string {
	t.Helper()
	var out bytes.Buffer
	shutdown, err := tracing.Setup(t.Context(), tracing.Options{File: "-", Stdout: &out})
	if err != nil {
		t.Fatal(err)
	}
	ctx, span := tracing.Start(t.Context(), "test")
	err = do(ctx)
	tracing.End(span, &err)
	if err := shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// TestLogsNameFilesOnlyWithNames checks that a warning naming a file, here
// the one a Recovered copy logs, gives only the file's extension unless
// names are allowed (ADR 0024).
func TestLogsNameFilesOnlyWithNames(t *testing.T) {
	for _, names := range []bool{false, true} {
		t.Run(map[bool]string{false: "without names", true: "with names"}[names], func(t *testing.T) {
			withNames(t, names)
			root := t.TempDir()
			// A Working copy left by a crash: written, never committed.
			wd, err := work.OpenDir(root)
			if err != nil {
				t.Fatal(err)
			}
			if err := wd.SetKey(make([]byte, work.KeyLength)); err != nil {
				t.Fatal(err)
			}
			c := wd.Acquire(3)
			if err := c.Fill(work.State{Generation: 1, Path: []string{"Docs", "Q3 report.docx"}}, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := c.WriteAt(t.Context(), []byte("unsaved"), 0); err != nil {
				t.Fatal(err)
			}
			wd.Close()

			var out bytes.Buffer
			fsys := newWriteFS(t, newServer(), root, func(o *Options) {
				o.Logger = slog.New(slog.NewTextHandler(&out, nil))
			})
			if err := fsys.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			logged := out.String()
			if !strings.Contains(logged, "Recovered copy") {
				t.Fatalf("no Recovered copy warning: %s", logged)
			}
			if got := strings.Contains(logged, "Q3 report"); got != names {
				t.Errorf("the log has the name %v, want %v: %s", got, names, logged)
			}
			if !names && !strings.Contains(logged, "file=*.docx recovered_copy=*.docx") {
				t.Errorf("the log doesn't give the extensions: %s", logged)
			}
			if names && !strings.Contains(logged, `file="Docs/Q3 report.docx"`) {
				t.Errorf("the log doesn't give the path: %s", logged)
			}
		})
	}
}
