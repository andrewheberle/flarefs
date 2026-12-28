package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"github.com/andrewheberle/flarefs/client/internal/backup"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/oauth"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
)

// TestOutsideTextIsMadePrintable checks what each command prints of text from
// a server that means harm, or from a Backup's folder someone changed: none of
// it moves the cursor, reorders the line or starts another line or column.
func TestOutsideTextIsMadePrintable(t *testing.T) {
	tracing.SetNames(true)
	t.Cleanup(func() { tracing.SetNames(false) })
	// It clears the screen in two ways, turns text round, and forges a line.
	const nasty = "a\x1b[2J\u009b2J\u202e\r\nroot\tb"
	const shown = "a\ufffd[2J\ufffd2J\ufffd\ufffd\ufffdroot\ufffdb"
	who := nasty
	history := func(cfg historyConfig, s *historyServer) func(io.Writer) error {
		return func(out io.Writer) error { return runHistory(t.Context(), s, cfg, out) }
	}
	deleted := func() *historyServer {
		return &historyServer{deleted: []*flarefsv1.DeletedFile{{
			Id: 30, Path: []string{"Docs", nasty}, Principal: &who, Machine: &who, Newest: &flarefsv1.HistoricGeneration{Id: 30, Generation: 2},
		}}}
	}
	tests := []struct {
		name  string
		print func(out io.Writer) error
		// times is how often the text is there, and lines how many are printed.
		times, lines int
	}{
		{"history", history(historyConfig{path: []string{"a"}}, &historyServer{
			file:        &flarefsv1.Entry{Id: 12, Name: nasty, Kind: flarefsv1.Kind_KIND_FILE, Generation: 5},
			current:     &flarefsv1.HistoricGeneration{Id: 12, Generation: 5, Principal: &who, Machine: &who},
			generations: []*flarefsv1.HistoricGeneration{{Id: 12, Generation: 4, Principal: &who, Machine: &who, Name: nasty}},
		}), 6, 3},
		{"history --deleted", history(historyConfig{deleted: &deletedConfig{}}, deleted()), 3, 2},
		{"history --deleted --restore", history(historyConfig{deleted: &deletedConfig{restore: 30}}, deleted()), 1, 1},
		{"holders", func(out io.Writer) error {
			return printHolders(out, "a", []*flarefsv1.Holder{{Principal: nasty, Machine: nasty}})
		}, 2, 2},
		{"backup list", func(out io.Writer) error {
			dir := t.TempDir()
			identity := fmt.Sprintf(`{"format": 1, "server": %s, "volume": %[1]s}`, `"a\u001b[2J\u009b2J\u202e\r\nroot\tb"`)
			if err := errors.Join(os.Mkdir(filepath.Join(dir, "snapshots"), 0o700), os.WriteFile(filepath.Join(dir, "backup.json"), []byte(identity), 0o600)); err != nil {
				return err
			}
			env := keyEnv(nil, nil, &bytes.Buffer{})
			env.stdout, env.stderr = out, io.Discard
			return run(t.Context(), []string{"backup", "list", dir}, env)
		}, 2, 2},
		{"a restore's dry run", func(out io.Writer) error {
			o := newRestoreOutput(restoreConfig{toFolder: "/out", dryRun: true}, out, out)
			o.each([]string{nasty}, backup.Entry{}, backup.Created, nil)
			return o.flush()
		}, 1, 2},
		{"a file a restore skipped", func(out io.Writer) error {
			o := newRestoreOutput(restoreConfig{}, io.Discard, out)
			o.each([]string{nasty}, backup.Entry{}, backup.Created, &session.RefusalError{Code: flarefsv1.Code_CODE_EXISTS, Detail: nasty})
			return o.flush()
		}, 2, 1},
		{"a file whose name a restore couldn't use", func(out io.Writer) error {
			o := newRestoreOutput(restoreConfig{}, io.Discard, out)
			o.each([]string{nasty}, backup.Entry{}, backup.Created, fmt.Errorf("this machine can't have it: %w", &fs.PathError{Op: "lstat", Path: nasty, Err: errors.New("too long")}))
			return o.flush()
		}, 2, 1},
		{"a file of a Backup that can't be read", func(out io.Writer) error {
			err := fmt.Errorf("deleting it: %w", &os.LinkError{Op: "rename", Old: nasty, New: "/tmp/" + nasty, Err: errors.New("no")})
			printError(out, errors.Join(err, fmt.Errorf("reading it: %w", &fs.PathError{Op: "open", Path: "snapshots/" + nasty, Err: errors.New("no")})))
			return nil
		}, 3, 2},
		{"backup verify", func(out io.Writer) error {
			return errors.Join(printProblem(out, backup.Problem{Snapshot: nasty, Text: nasty}), printVerified(out, nasty, backupVerifyConfig{}, backup.Verified{}))
		}, 3, 2},
		{"backup prune", func(out io.Writer) error {
			return printPlanned(out, backup.Planned{SnapshotInfo: backup.SnapshotInfo{ID: nasty}, Keep: nasty}, false)
		}, 2, 1},
		{"a refusal", func(out io.Writer) error {
			printError(out, fmt.Errorf("opening it: %w", &session.RefusalError{Code: flarefsv1.Code_CODE_EXISTS, Detail: nasty}))
			return nil
		}, 1, 1},
		{"a refused sign-in", func(out io.Writer) error {
			printError(out, &oauth.Error{Code: nasty, Description: nasty})
			return nil
		}, 2, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := tt.print(&out); err != nil {
				t.Fatal(err)
			}
			if got := strings.Count(out.String(), shown); got != tt.times {
				t.Errorf("the text is there %d times, want %d, in\n%q", got, tt.times, out.String())
			}
			if got := strings.Count(out.String(), "\n"); got != tt.lines {
				t.Errorf("printed %d lines, want %d:\n%q", got, tt.lines, out.String())
			}
			if strings.ContainsFunc(out.String(), func(r rune) bool { return r != '\n' && unicode.IsControl(r) || r == '\u202e' }) {
				t.Errorf("printed a character that isn't fit to: %q", out.String())
			}
		})
	}
}

// TestJSONKeepsOutsideText checks that --json gives a script the text as the
// server sent it, with what a terminal shouldn't be sent escaped.
func TestJSONKeepsOutsideText(t *testing.T) {
	const nasty = "a\x1b\u009b\u202e\n\x7fb"
	var out bytes.Buffer
	if err := printJSON(&out, generationLine{Name: nasty}); err != nil {
		t.Fatal(err)
	}
	if want := `"name":"a\u001b\u009b\u202e\n\u007fb"`; !strings.Contains(out.String(), want) {
		t.Errorf("printed %q, want %s in it", out.String(), want)
	}
	var got generationLine
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.Name != nasty {
		t.Errorf("it reads back as %q, %v", got.Name, err)
	}
}

// TestPrintErrorKeepsItsLines checks that an error made of several still has a
// line for each, and nothing else that isn't fit to print.
func TestPrintErrorKeepsItsLines(t *testing.T) {
	var out bytes.Buffer
	printError(&out, errors.Join(errors.New("one \x1b[2J"), errors.New("two")))
	if want := "flarefs: one \ufffd[2J\ntwo\n"; out.String() != want {
		t.Errorf("printed %q, want %q", out.String(), want)
	}
}
