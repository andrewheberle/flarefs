//go:build integration

package integration

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
)

// TestHistoryRestoresDeletedHiddenAndEmptyFiles deletes a hidden file, written
// long ago, and an empty one through a mount, then restores each with
// flarefs history --deleted --restore. The hidden file comes back with its
// content, its attribute and the time it was written, and the empty one comes
// back at all. A Session without a mount sets the attribute, which Linux has
// no call for.
func TestHistoryRestoresDeletedHiddenAndEmptyFiles(t *testing.T) {
	const hidden = 0x2
	folder := fmt.Sprintf("history-%d", time.Now().UnixNano())
	server := "http://" + env.server
	signIn := storeSignIn(t, env.server, signedIn(t))
	history := func(args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, env.bin, append([]string{"history", server, volume}, args...)...)
		cmd.Env = append(os.Environ(), signIn...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("flarefs history %q: %v\n%s", args, err, out)
		}
		return string(out)
	}
	s := openTestSession(t, "history-restorer")
	lookup := func(name string) *flarefsv1.Entry {
		t.Helper()
		reply, err := s.Call(t.Context(), &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Lookup{Lookup: &flarefsv1.Lookup{Path: []string{folder, name}}}})
		if err != nil {
			t.Fatalf("looking up %s: %v", name, err)
		}
		return reply.GetLookup().GetEntry()
	}

	m := startMount(t, "")
	if err := os.Mkdir(m.path(folder), 0o700); err != nil {
		t.Fatal(err)
	}
	content := []byte("kept out of sight")
	if err := writeFile(m.path(folder+"/desktop.ini"), content); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(m.path(folder+"/__init__.py"), nil); err != nil {
		t.Fatal(err)
	}
	eventually(t, 10*time.Second, "the save reaches the server", func() bool {
		return lookup("desktop.ini").GetSize() == uint64(len(content))
	})
	written := time.Date(2025, time.March, 14, 9, 26, 53, 0, time.UTC)
	if err := os.Chtimes(m.path(folder+"/desktop.ini"), time.Time{}, written); err != nil {
		t.Fatal(err)
	}
	eventually(t, 10*time.Second, "the time reaches the server", func() bool {
		return lookup("desktop.ini").GetWrittenNs() == written.UnixNano()
	})
	ini := lookup("desktop.ini")
	attributes := ini.GetAttributes() | hidden
	if _, err := s.Call(t.Context(), &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_SetInfo{SetInfo: &flarefsv1.SetInfo{Id: ini.GetId(), Attributes: &attributes}}}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"desktop.ini", "__init__.py"} {
		if err := os.Remove(m.path(folder + "/" + name)); err != nil {
			t.Fatal(err)
		}
	}

	listed := history("--deleted", "/"+folder)
	ids := map[string]string{}
	for _, name := range []string{"desktop.ini", "__init__.py"} {
		match := regexp.MustCompile(`(?m)^(\d+) .* /?` + regexp.QuoteMeta(folder+"/"+name) + `$`).FindStringSubmatch(listed)
		if match == nil {
			t.Fatalf("%s isn't listed as deleted:\n%s", name, listed)
		}
		ids[name] = match[1]
	}
	for _, name := range []string{"desktop.ini", "__init__.py"} {
		if out := history("--deleted", "/"+folder, "--restore", ids[name]); !strings.Contains(out, "Restored deleted file "+ids[name]) {
			t.Errorf("restoring %s printed\n%s", name, out)
		}
	}

	back := lookup("desktop.ini")
	if back.GetAttributes()&hidden == 0 || back.GetWrittenNs() != written.UnixNano() {
		t.Errorf("desktop.ini came back with attributes %#x, written %v; want it hidden, written %v",
			back.GetAttributes(), time.Unix(0, back.GetWrittenNs()).UTC(), written)
	}
	eventually(t, 10*time.Second, "the mount reads the restored content", func() bool {
		return contentIs(m.path(folder+"/desktop.ini"), content)
	})
	if empty := lookup("__init__.py"); empty.GetKind() != flarefsv1.Kind_KIND_FILE || empty.GetSize() != 0 {
		t.Errorf("__init__.py came back as %v", empty)
	}
	eventually(t, 10*time.Second, "the mount sees the restored empty file", func() bool {
		info, err := os.Stat(m.path(folder + "/__init__.py"))
		return err == nil && info.Size() == 0
	})
}
