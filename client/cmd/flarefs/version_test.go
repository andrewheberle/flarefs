package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/buildinfo"
)

// wantNotice is what the client shows of WinFsp's notice on this platform.
func wantNotice() string {
	if runtime.GOOS == "windows" {
		return winfspNotice + "\n"
	}
	return ""
}

func TestRunVersion(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		want    string
		wantErr string
	}{
		{name: "prints the build", args: []string{"version"}, want: buildinfo.Get().String() + "\n" + wantNotice()},
		{name: "takes no arguments", args: []string{"version", "extra"}, wantErr: "unknown command"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			env := fakeEnv(false, &stderr)
			env.stdout = &stdout
			err := run(t.Context(), tt.args, env)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("run: %v", err)
			}
			if got := stdout.String(); got != tt.want {
				t.Errorf("printed %q, want %q", got, tt.want)
			}
		})
	}
}

// TestHelpNotice checks that flarefs --help ends with WinFsp's notice on
// Windows, and doesn't show it elsewhere.
func TestHelpNotice(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"help"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			// Cobra writes help to the process's standard output.
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			stdout := os.Stdout
			os.Stdout = w
			err = run(t.Context(), args, fakeEnv(false, &bytes.Buffer{}))
			os.Stdout = stdout
			_ = w.Close()
			help, _ := io.ReadAll(r)
			if err != nil {
				t.Fatalf("run: %v", err)
			}
			if !strings.Contains(string(help), "Available Commands:") {
				t.Fatalf("the help lists no commands:\n%s", help)
			}
			if want := wantNotice(); want == "" {
				if strings.Contains(string(help), "Bill Zissimopoulos") {
					t.Errorf("the help shows WinFsp's notice:\n%s", help)
				}
			} else if !strings.HasSuffix(string(help), "\n\n"+want) {
				t.Errorf("the help doesn't end with WinFsp's notice:\n%s", help)
			}
		})
	}
}

// TestNoticeWordForWord checks the notice against WinFsp's licence, and that
// the file the MSI and the zip hold, and each page on installing or running
// the Windows client, have the same.
func TestNoticeWordForWord(t *testing.T) {
	const (
		// From https://github.com/winfsp/winfsp/blob/master/License.txt.
		copyright = "WinFsp - Windows File System Proxy, Copyright (C) Bill Zissimopoulos"
		link      = "https://github.com/winfsp/winfsp"
	)
	if want := copyright + "\n" + link; winfspNotice != want {
		t.Errorf("the client's notice is %q, want %q", winfspNotice, want)
	}

	root := filepath.Join("..", "..", "..")
	read := func(t *testing.T, name string) string {
		t.Helper()
		text, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		// A checkout on Windows may have CRLF line endings.
		return strings.ReplaceAll(string(text), "\r\n", "\n")
	}
	if got, want := read(t, "client/packaging/windows/NOTICE.txt"), winfspNotice+"\n"; got != want {
		t.Errorf("NOTICE.txt holds %q, want %q", got, want)
	}

	pages := []struct {
		name string
		// times is how often the page has the notice, at least.
		times int
	}{
		{name: "README.md", times: 2},
		{name: "docs/using.md", times: 1},
		{name: "docs/operating.md", times: 1},
		{name: "docs/manual-tests/linux-and-windows.md", times: 1},
		{name: "client/README.md", times: 1},
		{name: "client/contrib/windows/README.md", times: 1},
	}
	for _, page := range pages {
		t.Run(page.name, func(t *testing.T) {
			if got := strings.Count(read(t, page.name), copyright+", "+link); got < page.times {
				t.Errorf("has the notice and its link %d times, want at least %d", got, page.times)
			}
		})
	}
}
