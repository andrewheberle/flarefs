//go:build integration

package integration

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
)

// historyRunner returns a function that runs flarefs history on the test's
// Volume, signed in, and returns what it printed.
func historyRunner(t *testing.T) func(args ...string) (string, error) {
	t.Helper()
	server := "http://" + env.server
	signIn := storeSignIn(t, env.server, signedIn(t))
	return func(args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, env.bin, append([]string{"history", server, volume}, args...)...)
		cmd.Env = append(os.Environ(), signIn...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
}

// TestHistoryRestoresDeletedFolders deletes a tree through a mount, whose empty
// folder is hidden and has times of its own, then restores the empty folder
// with flarefs history --deleted --restore. It comes back with its attributes
// and times, and so does the folder above it, once the command has finished.
// Restoring a file does the same for the folder it was in.
func TestHistoryRestoresDeletedFolders(t *testing.T) {
	const hidden = 0x2
	root := fmt.Sprintf("folders-%d", time.Now().UnixNano())
	history := historyRunner(t)
	s := openTestSession(t, "folder-restorer")
	call := func(msg *flarefsv1.ClientMessage) *flarefsv1.Reply {
		t.Helper()
		reply, err := s.Call(t.Context(), msg)
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	lookup := func(names ...string) *flarefsv1.Entry {
		t.Helper()
		return call(&flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Lookup{Lookup: &flarefsv1.Lookup{Path: append([]string{root}, names...)}}}).GetLookup().GetEntry()
	}
	// deleted returns what's recorded of each deleted file and folder, by its path below root.
	deleted := func() map[string]*flarefsv1.DeletedFile {
		t.Helper()
		found := map[string]*flarefsv1.DeletedFile{}
		reply := call(&flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_ListDeleted{ListDeleted: &flarefsv1.ListDeleted{Path: []string{root}, Folders: true}}})
		for _, f := range reply.GetListDeleted().GetFiles() {
			found[strings.Join(f.GetPath()[1:], "/")] = f
		}
		return found
	}
	same := func(name string, got *flarefsv1.Entry, want *flarefsv1.DeletedFolder) {
		t.Helper()
		if got.GetKind() != flarefsv1.Kind_KIND_FOLDER || got.GetAttributes() != want.GetAttributes() || got.GetCreatedNs() != want.GetCreatedNs() || got.GetWrittenNs() != want.GetWrittenNs() {
			t.Errorf("%s came back as %v, want a folder with %v", name, got, want)
		}
	}

	m := startMount(t, "")
	for _, name := range []string{"Template/Empty", "Papers"} {
		if err := os.MkdirAll(m.path(root+"/"+name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	content := []byte("in a folder that goes")
	if err := writeFile(m.path(root+"/Papers/note.txt"), content); err != nil {
		t.Fatal(err)
	}
	eventually(t, 10*time.Second, "the save reaches the server", func() bool {
		return lookup("Papers", "note.txt").GetSize() == uint64(len(content))
	})
	created, written, attributes := int64(1_600_000_000e9), int64(1_700_000_000e9), uint32(hidden)
	call(&flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_SetInfo{SetInfo: &flarefsv1.SetInfo{
		Id: lookup("Template", "Empty").GetId(), Attributes: &attributes, CreatedNs: &created, WrittenNs: &written,
	}}})
	for _, name := range []string{"Template", "Papers"} {
		if err := os.RemoveAll(m.path(root + "/" + name)); err != nil {
			t.Fatal(err)
		}
	}

	// On Windows, a delete returns once the call that makes it is sent (#125),
	// so this Session, which has a connection of its own, can ask first.
	var records map[string]*flarefsv1.DeletedFile
	defer func() {
		if t.Failed() {
			t.Logf("recorded as deleted: %v", records)
		}
	}()
	eventually(t, 10*time.Second, "three folders and a file are recorded as deleted", func() bool {
		records = deleted()
		return records["Template/Empty"].GetFolder() != nil && records["Template"].GetFolder() != nil &&
			records["Papers"].GetFolder() != nil && records["Papers/note.txt"].GetNewest() != nil
	})
	empty, template, papers, note := records["Template/Empty"], records["Template"], records["Papers"], records["Papers/note.txt"]
	if f := empty.GetFolder(); f.GetAttributes() != hidden || f.GetCreatedNs() != created || f.GetWrittenNs() != written {
		t.Errorf("Empty is recorded as %v, want it hidden, created %d and written %d", f, created, written)
	}
	listed, err := history("--deleted", "/"+root)
	if err != nil {
		t.Fatalf("listing: %v\n%s", err, listed)
	}
	if !regexp.MustCompile(fmt.Sprintf(`(?m)^%d .* folder .* %s/Template/Empty$`, empty.GetId(), root)).MatchString(listed) {
		t.Errorf("Empty isn't listed as a deleted folder:\n%s", listed)
	}

	restore := func(id uint64) (string, error) {
		return history("--deleted", "/"+root, "--restore", strconv.FormatUint(id, 10))
	}
	if out, err := restore(empty.GetId()); err != nil || !strings.Contains(out, "without anything that was in it") {
		t.Fatalf("restoring Empty: %v\n%s", err, out)
	}
	same("Template/Empty", lookup("Template", "Empty"), empty.GetFolder())
	same("Template", lookup("Template"), template.GetFolder())
	if out, err := restore(note.GetId()); err != nil {
		t.Fatalf("restoring the file: %v\n%s", err, out)
	}
	same("Papers", lookup("Papers"), papers.GetFolder())
	if left := deleted(); len(left) != 0 {
		t.Errorf("still recorded as deleted after the restores: %v", left)
	}
	eventually(t, 10*time.Second, "the mount sees the restored folders", func() bool {
		info, err := os.Stat(m.path(root + "/Template/Empty"))
		return err == nil && info.IsDir() && contentIs(m.path(root+"/Papers/note.txt"), content)
	})
	eventually(t, 10*time.Second, "the mount shows a folder's time as it was", func() bool {
		info, err := os.Stat(m.path(root + "/Papers"))
		return err == nil && info.ModTime().UnixNano() == papers.GetFolder().GetWrittenNs()
	})
}

// TestHistoryRestoresDeletedHiddenAndEmptyFiles deletes a hidden file, written
// long ago, and an empty one through a mount, then restores each with
// flarefs history --deleted --restore. The hidden file comes back with its
// content, its attribute and the time it was written, and the empty one comes
// back at all. A Session without a mount sets the attribute, which Linux has
// no call for.
func TestHistoryRestoresDeletedHiddenAndEmptyFiles(t *testing.T) {
	const hidden = 0x2
	folder := fmt.Sprintf("history-%d", time.Now().UnixNano())
	run := historyRunner(t)
	history := func(args ...string) string {
		t.Helper()
		out, err := run(args...)
		if err != nil {
			t.Fatalf("flarefs history %q: %v\n%s", args, err, out)
		}
		return out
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

	ids := map[string]string{}
	// As above, the server may not have the deletes yet on Windows.
	eventually(t, 10*time.Second, "both files are listed as deleted", func() bool {
		listed := history("--deleted", "/"+folder)
		for _, name := range []string{"desktop.ini", "__init__.py"} {
			match := regexp.MustCompile(`(?m)^(\d+) .* /?` + regexp.QuoteMeta(folder+"/"+name) + `$`).FindStringSubmatch(listed)
			if match == nil {
				return false
			}
			ids[name] = match[1]
		}
		return true
	})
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
