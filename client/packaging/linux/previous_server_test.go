//go:build linux

package linux

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// addServer gives the release tag a checkout whose server holds its own tag.
func addServer(t *testing.T, fake, tag string) {
	t.Helper()
	write(t, filepath.Join(fake, tag, "server", "release"), []byte(tag))
}

// getPreviousServer runs the script for a checkout whose manifest has version,
// for the release at place, and returns the tag it printed, the servers it
// left, and what it said on stderr.
func getPreviousServer(t *testing.T, fake, version, place string) (tag string, left []string, said string, err error) {
	t.Helper()
	manifest := filepath.Join(fake, "manifest.json")
	write(t, manifest, fmt.Appendf(nil, `{".": %q}`, version))
	out := filepath.Join(t.TempDir(), "server")
	cmd := exec.Command("./get-previous-server.sh", "owner/repo", manifest, place, out)
	cmd.Env = append(os.Environ(), "FAKE="+fake, "PATH="+filepath.Join(fake, "bin")+":"+os.Getenv("PATH"), "RETRY_WAIT=0")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	b, err := cmd.Output()
	found, globErr := filepath.Glob(filepath.Join(out, "*", "server", "release"))
	if globErr != nil {
		t.Fatal(globErr)
	}
	for _, path := range found {
		folder := filepath.Base(filepath.Dir(filepath.Dir(path)))
		if content, err := os.ReadFile(path); err != nil || string(content) != folder {
			t.Errorf("the server in %s is %q, %v", folder, content, err)
		}
		left = append(left, folder)
	}
	return strings.TrimSuffix(string(b), "\n"), left, stderr.String(), err
}

// TestPreviousServerChoice checks that the two places between them get the
// servers of the same releases as the client script gets the clients of, and
// that a place with no release passes with a notice.
func TestPreviousServerChoice(t *testing.T) {
	for _, test := range releaseChoices {
		t.Run(test.name, func(t *testing.T) {
			fake := fakeGitHub(t, test.pages...)
			// Only what's wanted can be checked out.
			for _, tag := range test.want {
				addServer(t, fake, tag)
			}
			var got []string
			for i, place := range []string{"1", "2"} {
				tag, left, said, err := getPreviousServer(t, fake, test.manifest, place)
				if err != nil {
					t.Fatalf("place %s: %v:\n%s", place, err, said)
				}
				missing := i >= len(test.want)
				if missing != (tag == "") || missing != strings.Contains(said, "::notice::") {
					t.Errorf("place %s of %d printed %q and said:\n%s", place, len(test.want), tag, said)
				}
				if missing {
					if len(left) != 0 {
						t.Errorf("place %s left the servers of %q, want none", place, left)
					}
					continue
				}
				if !slices.Equal(left, []string{tag}) {
					t.Errorf("place %s printed %q and left the servers of %q", place, tag, left)
				}
				got = append(got, tag)
			}
			slices.Sort(got)
			if !slices.Equal(got, test.want) {
				t.Errorf("got the servers of %q, want %q", got, test.want)
			}
		})
	}
	t.Run("the newest is first", func(t *testing.T) {
		fake := fakeGitHub(t, []string{published("v0.9.0"), published("v0.10.0")})
		addServer(t, fake, "v0.10.0")
		if tag, _, said, err := getPreviousServer(t, fake, "0.10.0", "1"); err != nil || tag != "v0.10.0" {
			t.Errorf("got %q, %v, want v0.10.0:\n%s", tag, err, said)
		}
	})
}

// TestPreviousServerCheckout checks that a checkout is tried again, and that
// one that keeps failing fails and prints no release.
func TestPreviousServerCheckout(t *testing.T) {
	for _, test := range []struct {
		name, what, failures, place string
		ok                          bool
	}{
		{"the list fails twice", "list", "1\n2\n", "1", true},
		{"the checkout fails twice", "v0.11.0", "1\n2\n", "1", true},
		{"the list keeps failing", "list", "1\n2\n3\n", "1", false},
		{"the checkout keeps failing", "v0.11.0", "1\n2\n3\n", "1", false},
		{"a place that isn't 1 or 2", "list", "", "3", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			fake := fakeGitHub(t, []string{published("v0.11.0"), published("v0.10.0")})
			addServer(t, fake, "v0.11.0")
			write(t, filepath.Join(fake, test.what+".failures"), []byte(test.failures))
			tag, _, said, err := getPreviousServer(t, fake, "0.11.0", test.place)
			if test.ok && (err != nil || tag != "v0.11.0") {
				t.Errorf("got %q, %v:\n%s", tag, err, said)
			}
			if !test.ok && (err == nil || tag != "") {
				t.Errorf("it passed, with %q:\n%s", tag, said)
			}
		})
	}
}
