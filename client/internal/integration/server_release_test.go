//go:build integration

package integration

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The server the tests run against is this checkout's, unless these name
// another release's, as packaging/linux/get-previous-server.sh gets it: its
// server/ folder, with its packages installed, and its tag.
const (
	serverDirEnv     = "FLAREFS_SERVER_DIR"
	serverReleaseEnv = "FLAREFS_SERVER_RELEASE"
)

// serverCheckout is a server that can be started.
type serverCheckout struct {
	// dir is its checkout's server/ folder.
	dir string
	// release is its tag, or empty for this checkout's own.
	release string
}

func (s serverCheckout) String() string {
	if s.release == "" {
		return "this checkout's"
	}
	return s.release + "'s, from " + s.dir
}

// serverToTest returns the server that getenv's variables name, or this
// checkout's own without them.
func serverToTest(getenv func(string) string) (serverCheckout, error) {
	dir, release := getenv(serverDirEnv), getenv(serverReleaseEnv)
	if dir == "" && release == "" {
		own, err := filepath.Abs("../../../server")
		if err != nil {
			return serverCheckout{}, fmt.Errorf("finding this checkout's server: %w", err)
		}
		return serverCheckout{dir: own}, nil
	}
	if dir == "" || release == "" {
		return serverCheckout{}, fmt.Errorf("%s and %s go together: one of them is unset", serverDirEnv, serverReleaseEnv)
	}
	if _, err := parseRelease(release); err != nil {
		return serverCheckout{}, fmt.Errorf("%s: %w", serverReleaseEnv, err)
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return serverCheckout{}, fmt.Errorf("%s: %w", serverDirEnv, err)
	}
	for _, name := range []string{"wrangler.jsonc", filepath.Join("node_modules", "wrangler")} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			return serverCheckout{}, fmt.Errorf("%s has no server with its packages installed: %w", serverDirEnv, err)
		}
	}
	return serverCheckout{dir: dir, release: release}, nil
}

var releaseTag = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)$`)

// parseRelease returns the numbers in a release's tag, which slices.Compare
// puts in order.
func parseRelease(tag string) ([]int, error) {
	m := releaseTag.FindStringSubmatch(tag)
	if m == nil {
		return nil, fmt.Errorf("%q isn't a release's tag, such as v0.11.2", tag)
	}
	var numbers []int
	for _, s := range m[1:] {
		n, err := strconv.Atoi(s)
		if err != nil {
			return nil, fmt.Errorf("reading the release %s: %w", tag, err)
		}
		numbers = append(numbers, n)
	}
	return numbers, nil
}

// needsServerAfter skips a test of something the server can only do since the
// release after last, when the tests run against last's server or an older
// one. It names the last release without the feature, as the number of the
// first one with it isn't known while it's being built. It never skips on
// this checkout's own server.
//
// It's only for something new that an older server can't do. What worked with
// that server before has to go on working (ADR 0055), so when a test of that
// fails, fix the client. Where the client does something else with an older
// server, check that instead if it's simple. Take the mark out once both of
// the last two releases have the feature.
func needsServerAfter(t *testing.T, last string) {
	t.Helper()
	without, err := parseRelease(last)
	if err != nil {
		t.Fatal(err)
	}
	if env.checkout.release == "" {
		return
	}
	release, err := parseRelease(env.checkout.release)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Compare(release, without) <= 0 {
		t.Skipf("the server is %s, and this needs one newer than %s", env.checkout.release, last)
	}
}

// TestServerToTest checks which server the variables pick, and that a folder
// without one fails rather than leaving the tests on this checkout's own.
func TestServerToTest(t *testing.T) {
	installed, empty, noPackages := t.TempDir(), t.TempDir(), t.TempDir()
	for _, dir := range []string{installed, noPackages} {
		if err := os.WriteFile(filepath.Join(dir, "wrangler.jsonc"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(installed, "node_modules", "wrangler"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, dir, release string
		want               serverCheckout
		fails              string
	}{
		{"a release's", installed, "v0.11.2", serverCheckout{installed, "v0.11.2"}, ""},
		{"only the folder", installed, "", serverCheckout{}, serverReleaseEnv},
		{"only the release", "", "v0.11.2", serverCheckout{}, serverDirEnv},
		{"a release that isn't a tag", installed, "0.11.2", serverCheckout{}, "isn't a release's tag"},
		{"no such folder", filepath.Join(empty, "none"), "v0.11.2", serverCheckout{}, "no server"},
		{"an empty folder", empty, "v0.11.2", serverCheckout{}, "no server"},
		{"no packages", noPackages, "v0.11.2", serverCheckout{}, "packages"},
	} {
		t.Run(test.name, func(t *testing.T) {
			vars := map[string]string{serverDirEnv: test.dir, serverReleaseEnv: test.release}
			got, err := serverToTest(func(k string) string { return vars[k] })
			if got != test.want {
				t.Errorf("got %+v, want %+v", got, test.want)
			}
			if test.fails == "" && err != nil || test.fails != "" && (err == nil || !strings.Contains(err.Error(), test.fails)) {
				t.Errorf("got the error %v, want one with %q", err, test.fails)
			}
		})
	}
	t.Run("this checkout's own", func(t *testing.T) {
		got, err := serverToTest(func(string) string { return "" })
		if err != nil || got.release != "" {
			t.Fatalf("got %+v, %v", got, err)
		}
		if _, err := os.Stat(filepath.Join(got.dir, "wrangler.jsonc")); err != nil {
			t.Error(err)
		}
	})
}

// TestNeedsServerAfter checks which servers a marked test is skipped on.
func TestNeedsServerAfter(t *testing.T) {
	for _, test := range []struct {
		release, last string
		skips         bool
	}{
		{"", "v0.11.2", false},
		{"v0.11.1", "v0.11.2", true},
		{"v0.11.2", "v0.11.2", true},
		{"v0.11.3", "v0.11.2", false},
		{"v0.9.0", "v0.10.0", true},
		{"v0.10.0", "v0.9.0", false},
		{"v1.0.0", "v0.11.2", false},
	} {
		t.Run(fmt.Sprintf("%s after %s", cmp.Or(test.release, "own"), test.last), func(t *testing.T) {
			current := env.checkout
			env.checkout = serverCheckout{release: test.release}
			defer func() { env.checkout = current }()
			var skipped bool
			t.Run("marked", func(t *testing.T) {
				defer func() { skipped = t.Skipped() }()
				needsServerAfter(t, test.last)
			})
			if skipped != test.skips {
				t.Errorf("skipped %v, want %v", skipped, test.skips)
			}
		})
	}
}

// TestReplayQuotesTheServer checks that the command that replays a run names
// its server in a way that a shell reads back whole.
func TestReplayQuotesTheServer(t *testing.T) {
	for _, k := range proxyEnv {
		t.Setenv(k, "")
	}
	t.Setenv(serverDirEnv, "/tmp/it's an old server/server")
	t.Setenv(serverReleaseEnv, "v0.11.2")
	want := `FLAREFS_SERVER_DIR='/tmp/it'\''s an old server/server' FLAREFS_SERVER_RELEASE='v0.11.2' FLAREFS_PROXY_SEED=`
	if got := replay(); !strings.HasPrefix(got, want) {
		t.Errorf("got %s\nwant it to start with %s", got, want)
	}
}
