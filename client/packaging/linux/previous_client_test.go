//go:build linux

// Package linux holds the scripts that build, check and publish the Linux
// packages, and those that get earlier releases' clients, on Linux and on
// Windows, and servers. It has no Go code, only tests of those scripts.
package linux

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// fakeGH answers as gh does, from files in $FAKE: releases.json, in pages as
// gh api --paginate prints them, and each release's assets under its tag. The
// list fails while $FAKE/list.failures holds a line, and takes one off each
// time, and so does a download or a clone with <tag>.failures. A clone that
// fails leaves part of its folder behind, and one into a folder that's there
// already fails, as git's does.
const fakeGH = `#!/bin/sh
case "$1 $2" in
"api "*) failures=$FAKE/list.failures ;;
"repo clone")
	dir=$4
	while [ "$1" != --branch ]; do shift; done
	tag=$2
	failures=$FAKE/$tag.failures
	mkdir "$dir" || exit 128
	set -- repo clone
	;;
*) failures=$FAKE/$3.failures ;;
esac
if [ -s "$failures" ]; then
	sed -i 1d "$failures"
	echo "HTTP 502" >&2
	exit 1
fi
case "$1 $2" in
"api --paginate") cat "$FAKE/releases.json" ;;
"release download")
	tag=$3
	while [ "$1" != --dir ]; do shift; done
	cp "$FAKE/$tag"/* "$2"
	;;
"repo clone") cp -r "$FAKE/$tag"/* "$dir" ;;
*) echo "unexpected: gh $*" >&2; exit 2 ;;
esac
`

// gitBash is what the script finds in the shell that Git for Windows has: an
// uname that names Windows, a jq that ends its lines with CRLF, no unzip, and
// Windows' own tar, which reads a zip.
var gitBash = map[string]string{
	"bin/uname": `#!/bin/sh
case $1 in
-s) echo MINGW64_NT-10.0-26100 ;;
-m) echo x86_64 ;;
esac
`,
	"bin/unzip": "#!/bin/sh\nexit 127\n",
	"System32/tar.exe": `#!/bin/sh
PATH=${PATH#*:}
[ "$1" = -xf ] && exec unzip -q "$2" "$3"
`,
	"bin/jq": `#!/bin/bash
set -o pipefail
PATH=${PATH#*:} jq "$@" | sed 's/$/\r/'
`,
}

// published is a release as GitHub's API lists it.
func published(tag string) string {
	return fmt.Sprintf(`{"tag_name":%q,"draft":false,"prerelease":true}`, tag)
}

func draft(tag string) string {
	return fmt.Sprintf(`{"tag_name":%q,"draft":true,"prerelease":true}`, tag)
}

// fakeGitHub serves releases, in pages, each with a client that holds its own
// tag, and returns its folder.
func fakeGitHub(t *testing.T, pages ...[]string) string {
	t.Helper()
	if _, err := exec.LookPath("jq"); err != nil && os.Getenv("CI") == "" {
		t.Skip("jq isn't installed")
	}
	fake := t.TempDir()
	write(t, filepath.Join(fake, "bin", "gh"), []byte(fakeGH))
	var list strings.Builder
	for _, page := range pages {
		list.WriteString("[" + strings.Join(page, ",") + "]")
	}
	write(t, filepath.Join(fake, "releases.json"), []byte(list.String()))
	return fake
}

// addClient gives the release tag its client's archive and checksums.txt.
func addClient(t *testing.T, fake, tag string) (archive string) {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "flarefs", Mode: 0o755, Size: int64(len(tag))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(tag)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return addAsset(t, fake, tag, "linux_"+runtime.GOARCH+".tar.gz", b.Bytes())
}

// addWindowsClient gives the release tag its Windows client's archive and
// checksums.txt.
func addWindowsClient(t *testing.T, fake, tag string) (archive string) {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	w, err := zw.Create("flarefs.exe")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(tag)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return addAsset(t, fake, tag, "windows_amd64.zip", b.Bytes())
}

// addAsset gives the release tag an archive, whose name ends in suffix, and
// its checksums.txt.
func addAsset(t *testing.T, fake, tag, suffix string, content []byte) (archive string) {
	t.Helper()
	name := fmt.Sprintf("flarefs_%s_%s", strings.TrimPrefix(tag, "v"), suffix)
	archive = filepath.Join(fake, tag, name)
	write(t, archive, content)
	write(t, filepath.Join(fake, tag, "checksums.txt"), fmt.Appendf(nil, "%x  %s\n%064d  %s.sbom.json\n", sha256.Sum256(content), name, 0, name))
	return archive
}

func write(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o700); err != nil {
		t.Fatal(err)
	}
}

// getPrevious runs the script for a checkout whose manifest has version, and
// returns the tags of the clients it left, oldest first, and what it printed.
func getPrevious(t *testing.T, fake, version string) (tags []string, output string, err error) {
	t.Helper()
	manifest := filepath.Join(fake, "manifest.json")
	write(t, manifest, fmt.Appendf(nil, `{".": %q}`, version))
	out := filepath.Join(t.TempDir(), "clients")
	cmd := exec.Command("./get-previous-client.sh", "owner/repo", manifest, out)
	cmd.Env = append(os.Environ(), "FAKE="+fake, "SYSTEMROOT="+fake, "PATH="+filepath.Join(fake, "bin")+":"+os.Getenv("PATH"), "RETRY_WAIT=0")
	b, err := cmd.CombinedOutput()
	found, globErr := filepath.Glob(filepath.Join(out, "*", "flarefs*"))
	if globErr != nil {
		t.Fatal(globErr)
	}
	for _, path := range found {
		if base := filepath.Base(path); base != "flarefs" && base != "flarefs.exe" {
			continue // the archive
		}
		tag := filepath.Base(filepath.Dir(path))
		if content, err := os.ReadFile(path); err != nil || string(content) != tag {
			t.Errorf("the client in %s is %q, %v", tag, content, err)
		}
		tags = append(tags, tag)
	}
	return tags, string(b), err
}

// releaseChoices is which releases the scripts that get earlier releases take: the two
// newest published ones that aren't newer than the checkout's. want has them
// in the order of their names, and notice says that there are fewer than two.
var releaseChoices = []struct {
	name     string
	manifest string
	pages    [][]string
	want     []string
	notice   bool
}{
	{"the last two", "0.11.0", [][]string{{published("v0.11.0"), published("v0.10.0"), published("v0.9.0")}}, []string{"v0.10.0", "v0.11.0"}, false},
	{"by version, not by date or as text", "0.11.0", [][]string{{published("v0.9.1"), published("v0.10.0"), published("v0.11.0"), published("v0.9.0")}}, []string{"v0.10.0", "v0.11.0"}, false},
	{"across pages", "0.11.0", [][]string{{published("v0.9.0")}, {published("v0.11.0")}, {published("v0.10.0")}}, []string{"v0.10.0", "v0.11.0"}, false},
	{"a draft", "0.11.0", [][]string{{draft("v0.11.0"), published("v0.10.0"), published("v0.9.0")}}, []string{"v0.10.0", "v0.9.0"}, false},
	{"a suffix", "0.11.0", [][]string{{published("v0.11.0-rc.1"), published("v0.10.0"), published("v0.10.0+x"), published("nightly"), published("v0.9.0")}}, []string{"v0.10.0", "v0.9.0"}, false},
	{"newer than the manifest", "0.10.0", [][]string{{published("v1.0.0"), published("v0.11.0"), published("v0.10.0"), published("v0.9.0")}}, []string{"v0.10.0", "v0.9.0"}, false},
	{"the manifest's isn't published yet", "0.11.1", [][]string{{published("v0.11.0"), published("v0.10.0")}}, []string{"v0.10.0", "v0.11.0"}, false},
	{"only one release", "0.1.0", [][]string{{published("v0.1.0")}}, []string{"v0.1.0"}, true},
	{"none", "0.1.0", [][]string{{}}, nil, true},
}

// TestPreviousClientChoice checks which releases' clients the upgrade test
// gets: the two newest published ones that aren't newer than the checkout's.
func TestPreviousClientChoice(t *testing.T) {
	for _, test := range releaseChoices {
		t.Run(test.name, func(t *testing.T) {
			fake := fakeGitHub(t, test.pages...)
			// Only what's wanted can be downloaded.
			for _, tag := range test.want {
				addClient(t, fake, tag)
			}
			got, output, err := getPrevious(t, fake, test.manifest)
			if err != nil {
				t.Fatalf("%v:\n%s", err, output)
			}
			if !slices.Equal(got, test.want) {
				t.Errorf("got the clients of %q, want %q:\n%s", got, test.want, output)
			}
			if strings.Contains(output, "::notice::") != test.notice {
				t.Errorf("a notice of a missing release: want %v:\n%s", test.notice, output)
			}
		})
	}
}

// TestPreviousClientDownload checks that a download is tried again, and that
// one that keeps failing, or isn't what the release's checksums.txt says,
// fails.
func TestPreviousClientDownload(t *testing.T) {
	setUp := func(t *testing.T) (fake, archive string) {
		t.Helper()
		fake = fakeGitHub(t, []string{published("v0.11.0"), published("v0.10.0")})
		addClient(t, fake, "v0.10.0")
		return fake, addClient(t, fake, "v0.11.0")
	}
	for _, what := range []string{"list", "v0.11.0"} {
		t.Run(what+" fails twice", func(t *testing.T) {
			fake, _ := setUp(t)
			write(t, filepath.Join(fake, what+".failures"), []byte("1\n2\n"))
			if got, output, err := getPrevious(t, fake, "0.11.0"); err != nil || len(got) != 2 {
				t.Errorf("got %q, %v:\n%s", got, err, output)
			}
		})
	}
	for _, test := range []struct {
		name    string
		breakIt func(t *testing.T, fake, archive string)
	}{
		{"the list keeps failing", func(t *testing.T, fake, _ string) {
			write(t, filepath.Join(fake, "list.failures"), []byte("1\n2\n3\n"))
		}},
		{"one download keeps failing", func(t *testing.T, fake, _ string) {
			write(t, filepath.Join(fake, "v0.11.0.failures"), []byte("1\n2\n3\n"))
		}},
		{"one release has no client", func(t *testing.T, _, archive string) {
			if err := os.Remove(archive); err != nil {
				t.Fatal(err)
			}
		}},
		{"changed", func(t *testing.T, fake, archive string) {
			b, err := os.ReadFile(addClient(t, fake, "v9.9.9"))
			if err != nil {
				t.Fatal(err)
			}
			write(t, archive, b)
		}},
		{"not in checksums.txt", func(t *testing.T, _, archive string) {
			write(t, filepath.Join(filepath.Dir(archive), "checksums.txt"), nil)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			fake, archive := setUp(t)
			test.breakIt(t, fake, archive)
			if _, output, err := getPrevious(t, fake, "0.11.0"); err == nil {
				t.Errorf("it passed:\n%s", output)
			}
		})
	}
}

// TestPreviousClientOnWindows checks that the script gets the Windows clients
// in Git for Windows' shell, and that one that isn't what the release's
// checksums.txt says fails.
func TestPreviousClientOnWindows(t *testing.T) {
	if _, err := exec.LookPath("unzip"); err != nil && os.Getenv("CI") == "" {
		t.Skip("unzip isn't installed, which stands in for Windows' tar")
	}
	setUp := func(t *testing.T) (fake, archive string) {
		t.Helper()
		fake = fakeGitHub(t, []string{published("v0.12.0"), published("v0.11.0"), published("v0.10.0"), published("v0.9.0")})
		for name, script := range gitBash {
			write(t, filepath.Join(fake, name), []byte(script))
		}
		addWindowsClient(t, fake, "v0.10.0")
		return fake, addWindowsClient(t, fake, "v0.11.0")
	}
	t.Run("the last two", func(t *testing.T) {
		fake, _ := setUp(t)
		got, output, err := getPrevious(t, fake, "0.11.0")
		if want := []string{"v0.10.0", "v0.11.0"}; err != nil || !slices.Equal(got, want) {
			t.Errorf("got the clients of %q, %v, want %q:\n%s", got, err, want, output)
		}
	})
	t.Run("changed", func(t *testing.T) {
		fake, archive := setUp(t)
		b, err := os.ReadFile(addWindowsClient(t, fake, "v9.9.9"))
		if err != nil {
			t.Fatal(err)
		}
		write(t, archive, b)
		if _, output, err := getPrevious(t, fake, "0.11.0"); err == nil {
			t.Errorf("it passed:\n%s", output)
		}
	})
}
