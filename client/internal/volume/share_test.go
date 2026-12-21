package volume

import (
	"fmt"
	"strings"
	"testing"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// acc is the access or Share mode bits names: some of "rwd".
func acc(bits string) vfs.Access {
	return vfs.Access{Read: strings.Contains(bits, "r"), Write: strings.Contains(bits, "w"), Delete: strings.Contains(bits, "d")}
}

func mode(access, share string) shareMode {
	return shareMode{access: acc(access), share: acc(share)}
}

// accessOf is the i-th of the 8 sets of read, write and delete.
func accessOf(i int) vfs.Access {
	return vfs.Access{Read: i&1 != 0, Write: i&2 != 0, Delete: i&4 != 0}
}

func TestConflicts(t *testing.T) {
	tests := []struct {
		name             string
		existing, wanted shareMode
		want             bool
	}{
		{"Word's second open of the document it has open", mode("rw", "r"), mode("r", "rd"), true},
		{"Word's third open, sharing everything", mode("rw", "r"), mode("r", "rwd"), false},
		{"each shares what the other asks for", mode("rw", "rw"), mode("rw", "rw"), false},
		{"read denied", mode("r", "wd"), mode("r", "rwd"), true},
		{"write denied", mode("r", "r"), mode("w", "rwd"), true},
		{"delete denied", mode("r", "rw"), mode("d", "rwd"), true},
		{"the new open denies the existing one's read", mode("r", "rwd"), mode("w", "wd"), true},
		{"the new open denies the existing one's delete", mode("d", "rwd"), mode("r", "rw"), true},
		{"a new open with no data access takes no part", mode("rwd", ""), mode("", ""), false},
		{"an existing open with no data access takes no part", mode("", ""), mode("rwd", ""), false},
		{"denying what the other doesn't ask for", mode("r", "r"), mode("r", "r"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := conflicts(tt.existing, tt.wanted); got != tt.want {
				t.Errorf("conflicts(%+v, %+v) = %t, want %t", tt.existing, tt.wanted, got, tt.want)
			}
		})
	}
}

// shareCounts is Windows' SHARE_ACCESS: the kernel's counts of a file's
// opens, which IoCheckShareAccess checks a new open against.
type shareCounts struct {
	open, readers, writers, deleters, sharedRead, sharedWrite, sharedDelete int
}

// check is IoCheckShareAccess, with update set to count the open as
// IoSetShareAccess does if it's let through. It reports whether it is.
func (c *shareCounts) check(o shareMode, update bool) bool {
	a, s := o.access, o.share
	if !a.Read && !a.Write && !a.Delete {
		return true
	}
	if a.Read && c.sharedRead < c.open || a.Write && c.sharedWrite < c.open || a.Delete && c.sharedDelete < c.open ||
		c.readers > 0 && !s.Read || c.writers > 0 && !s.Write || c.deleters > 0 && !s.Delete {
		return false
	}
	if update {
		c.open++
		for _, n := range []struct {
			on bool
			to *int
		}{
			{a.Read, &c.readers}, {a.Write, &c.writers}, {a.Delete, &c.deleters},
			{s.Read, &c.sharedRead}, {s.Write, &c.sharedWrite}, {s.Delete, &c.sharedDelete},
		} {
			if n.on {
				*n.to++
			}
		}
	}
	return true
}

// TestConflictsIsTheKernelsRule checks conflicts, taken over each open of a
// file, against the kernel's own form of the rule, which keeps counts of a
// file's opens: for every access × Share mode of a new open, against every
// one of an existing open, and of two.
func TestConflictsIsTheKernelsRule(t *testing.T) {
	var modes []shareMode
	for a := range 8 {
		for s := range 8 {
			modes = append(modes, shareMode{access: accessOf(a), share: accessOf(s)})
		}
	}
	var mismatches int
	for _, first := range modes {
		for _, second := range modes {
			var c shareCounts
			c.check(first, true)
			if !c.check(second, true) {
				continue // the second can't be open alongside the first
			}
			for _, wanted := range modes {
				pair := c
				want := !pair.check(wanted, false)
				single := shareCounts{}
				single.check(first, true)
				if got := conflicts(first, wanted); got != !single.check(wanted, false) {
					mismatches++
					t.Errorf("existing %+v, wanted %+v: conflicts = %t, the kernel's rule %t", first, wanted, got, !got)
				}
				if got := conflicts(first, wanted) || conflicts(second, wanted); got != want {
					mismatches++
					t.Errorf("existing %+v and %+v, wanted %+v: conflicts = %t, the kernel's rule %t", first, second, wanted, got, want)
				}
				if mismatches > 20 {
					t.FailNow()
				}
			}
		}
	}
}

func TestKeptShareMode(t *testing.T) {
	tests := []struct {
		name string
		req  vfs.OpenRequest
		want shareMode
	}{
		{"an open", vfs.OpenRequest{Access: acc("rw"), Share: acc("r")}, mode("rw", "r")},
		{"an overwrite not granted write", vfs.OpenRequest{Access: acc("rw"), Implied: acc("w"), Share: acc("r")}, mode("r", "r")},
		{"a supersede not granted delete", vfs.OpenRequest{Access: acc("wd"), Implied: acc("d"), Share: acc("")}, mode("w", "")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := keptShareMode(tt.req); got != tt.want {
				t.Errorf("keptShareMode(%+v) = %+v, want %+v", tt.req, got, tt.want)
			}
		})
	}
}

// classicOpen is a classic open of path, opening what's there.
func classicOpen(path []string, access, share string) vfs.OpenRequest {
	return vfs.OpenRequest{Path: path, Disposition: vfs.DispositionOpen, Access: acc(access), Share: acc(share)}
}

// TestOpenRefusesAClashWithOwnOpens checks that an open that only reads and
// clashes with this Session's own opens of the file is refused with a
// Sharing violation and no call, as the kernel would refuse it once the
// server had answered (#515). An open the kernel wouldn't refuse, that the
// server would refuse for something else first, or that writes, deletes or
// replaces, is still sent.
func TestOpenRefusesAClashWithOwnOpens(t *testing.T) {
	word := classicOpen(aPath, "rw", "r")
	tests := []struct {
		name string
		// first opens the file for this Session, and does what else the
		// case needs to it.
		first  func(t *testing.T, fsys *FS)
		second vfs.OpenRequest
		// refused is whether second is refused at once; otherwise it's
		// sent, and the server answers with code.
		refused bool
		code    flarefsv1.Code
	}{
		{name: "Word's second open of the document it has open",
			first: opens(word), second: classicOpen(aPath, "r", "rd"), refused: true},
		{name: "sharing what Word's open asks for",
			first: opens(word), second: classicOpen(aPath, "r", "rw")},
		{name: "asking for what the open's Share mode denies",
			first: opens(classicOpen(aPath, "w", "")), second: classicOpen(aPath, "r", "rw"), refused: true},
		{name: "an open with no Handle counts",
			first: opens(classicOpen(aPath, "r", "rwd")), second: classicOpen(aPath, "r", "w"), refused: true},
		{name: "an open with no data access doesn't count",
			first: opens(classicOpen(aPath, "", "")), second: classicOpen(aPath, "r", "")},
		{name: "an open of another file doesn't count",
			first: opens(classicOpen([]string{"Docs"}, "rw", "")), second: classicOpen(aPath, "r", "")},
		// An open that writes, deletes or replaces is sent, even when it
		// clashes.
		{name: "opening to write",
			first: opens(classicOpen(aPath, "r", "r")), second: classicOpen(aPath, "rw", "rwd")},
		{name: "opening to delete",
			first: opens(classicOpen(aPath, "r", "rw")), second: classicOpen(aPath, "d", "rwd")},
		{name: "overwriting",
			first:  opens(classicOpen(aPath, "r", "r")),
			second: vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOverwrite, Access: acc("w"), Implied: acc("w"), Share: acc("rwd")}},
		{name: "superseding, granted read",
			first:  opens(classicOpen(aPath, "r", "r")),
			second: vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionSupersede, Access: acc("rd"), Implied: acc("d"), Share: acc("rwd")}},
		{name: "an overwrite's implied write isn't kept",
			first:  opens(vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionOpen, Access: acc("rw"), Implied: acc("w"), Share: acc("r")}),
			second: classicOpen(aPath, "r", "r")},
		{name: "a POSIX open doesn't count",
			first: func(t *testing.T, fsys *FS) {
				h, err := fsys.OpenWrite(t.Context(), 3, true)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = h.Close() })
			},
			second: classicOpen(aPath, "r", "")},
		{name: "once its Cleanup begins",
			first: func(t *testing.T, fsys *FS) {
				_, h := mustOpen(t, fsys, word)
				if err := h.Cleanup(t.Context(), false); err != nil {
					t.Fatal(err)
				}
			},
			second: classicOpen(aPath, "r", "rd")},
		{name: "after a Cleanup whose commit failed",
			first: func(t *testing.T, fsys *FS) {
				_, h := mustOpen(t, fsys, word)
				mustWrite(t, h, "mine", 0)
				s := fsys.call.(*server)
				s.mu.Lock()
				s.uploadErr = fmt.Errorf("no network")
				s.mu.Unlock()
				if err := h.Cleanup(t.Context(), false); err == nil {
					t.Fatal("Cleanup succeeded with uploads failing")
				}
				s.mu.Lock()
				s.uploadErr = nil
				s.mu.Unlock()
			},
			second: classicOpen(aPath, "r", "rd")},
		{name: "a file the cache doesn't hold",
			first: func(t *testing.T, fsys *FS) {
				mustOpen(t, fsys, word)
				fsys.StaleFolder([]string{"Docs"})
			},
			second: classicOpen(aPath, "r", "rd")},
		{name: "Delete pending",
			first: func(t *testing.T, fsys *FS) {
				_, h := mustOpen(t, fsys, classicOpen(aPath, "rwd", "r"))
				if _, err := h.SetDelete(t.Context(), true); err != nil {
					t.Fatal(err)
				}
			},
			second: classicOpen(aPath, "r", "rd"), code: flarefsv1.Code_CODE_DELETE_PENDING},
		{name: "a folder opened as a file",
			first:  opens(vfs.OpenRequest{Path: []string{"Docs"}, Disposition: vfs.DispositionOpen, Want: vfs.WantFolder, Access: acc("d")}),
			second: vfs.OpenRequest{Path: []string{"Docs"}, Disposition: vfs.DispositionOpen, Want: vfs.WantFile, Access: acc("r"), Share: acc("r")},
			code:   flarefsv1.Code_CODE_IS_A_FOLDER},
		{name: "creating a file that exists",
			first:  opens(word),
			second: vfs.OpenRequest{Path: aPath, Disposition: vfs.DispositionCreate, Access: acc("r"), Share: acc("rd")},
			code:   flarefsv1.Code_CODE_EXISTS},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newServer()
			fsys := newWriteFS(t, s, t.TempDir())
			tt.first(t, fsys)
			before := len(s.callKinds())
			_, h, err := fsys.Open(t.Context(), tt.second)
			if err == nil {
				t.Cleanup(func() { _ = h.Close() })
			}
			sent := s.callKinds()[before:]
			switch {
			case tt.refused:
				if code(err) != flarefsv1.Code_CODE_SHARING_VIOLATION {
					t.Errorf("Open = %v, want a Sharing violation", err)
				}
				if len(sent) > 0 {
					t.Errorf("made %v: want no call", sent)
				}
			case tt.code != flarefsv1.Code_CODE_UNSPECIFIED:
				// Only the server refuses with these.
				if code(err) != tt.code {
					t.Errorf("Open = %v, want the server's refusal, %s", err, tt.code)
				}
			case err != nil:
				t.Errorf("Open = %v, want it let through", err)
			case len(sent) != 1 || sent[0] != "open":
				t.Errorf("made %v: want only the Open", sent)
			}
		})
	}
}

// An open that writes is sent even when it clashes with this Session's own
// opens, so that when another Session's open clashes with it too, the
// server's refusal drops the folder's listing: Office then looks for the
// owner file the other machine made, which this machine may not have heard
// of yet.
func TestOpenSendsAWriteThatClashesWithOwnOpens(t *testing.T) {
	s := newServer()
	fsys := newWriteFS(t, s, t.TempDir())
	mustOpen(t, fsys, classicOpen(aPath, "r", "r"))
	s.setOnOpen(func(*flarefsv1.Open) error { return refusal(flarefsv1.Code_CODE_SHARING_VIOLATION) })

	_, _, err := fsys.Open(t.Context(), classicOpen(aPath, "rw", "r"))
	if code(err) != flarefsv1.Code_CODE_SHARING_VIOLATION {
		t.Fatalf("Open = %v, want the server's Sharing violation", err)
	}
	if _, ok := fsys.Cached(aPath); ok {
		t.Error("the folder's listing is still cached: want the server's refusal to drop it")
	}
}

// opens returns a first open of a case that opens req.
func opens(req vfs.OpenRequest) func(t *testing.T, fsys *FS) {
	return func(t *testing.T, fsys *FS) { mustOpen(t, fsys, req) }
}
