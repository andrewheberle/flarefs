//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// setAccessList gives file the access list in sddl, such as "D:P(A;;FA;;;SY)",
// and nothing from its folder's.
func setAccessList(t *testing.T, file, sddl string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(file, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
}

// applyFix runs the commands the warning gives on file.
func applyFix(t *testing.T, file string) {
	t.Helper()
	for _, line := range strings.Split(keyFileFix, ", then ") {
		command := strings.Fields(line)
		if command[0] != "icacls" || command[1] != "<file>" {
			t.Fatalf("the fix is %q, want icacls <file> ...", keyFileFix)
		}
		icacls(t, append([]string{file}, command[2:]...)...)
	}
}

// inherit gives file no access list but its folder's, which lets Everyone,
// Authenticated Users and Users read it, as a new file in one is given.
func inherit(t *testing.T, file string) {
	t.Helper()
	folder := filepath.Dir(file)
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	setAccessList(t, folder, "D:P(A;OICI;FR;;;WD)(A;OICI;FR;;;AU)(A;OICI;FRFX;;;BU)"+strings.Replace(ownerAccess(t), "(A;;", "(A;OICI;", 1))
	if err := os.WriteFile(file, content, 0o600); err != nil {
		t.Fatal(err)
	}
}

func icacls(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.CommandContext(t.Context(), "icacls", args...).CombinedOutput(); err != nil { //nolint:gosec // the test's own arguments.
		t.Fatalf("icacls %q: %v\n%s", args, err, out)
	}
}

// ownerAccess is the SDDL of full access for the user the test runs as, so
// that it can read the file and its folder can be deleted.
func ownerAccess(t *testing.T) string {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	return "(A;;FA;;;" + user.User.Sid.String() + ")"
}

// TestKeyFileAccessLists checks that each command warns once of a key file
// whose access list lets everyone on the machine read it, and goes on, and
// says nothing of one set up as docs/operating.md says.
func TestKeyFileAccessLists(t *testing.T) {
	list := func(aces string) func(*testing.T, string) {
		return func(t *testing.T, file string) { setAccessList(t, file, "D:P"+aces+ownerAccess(t)) }
	}
	tests := []struct {
		name    string
		prepare func(t *testing.T, file string)
		warns   bool
	}{
		{"Everyone", list("(A;;FR;;;WD)"), true},
		{"Authenticated Users", list("(A;;FR;;;AU)"), true},
		{"Users", list("(A;;FRFX;;;BU)"), true},
		{"as docs/operating.md says", func(t *testing.T, file string) {
			inherit(t, file) // which the step takes away
			// SYSTEM and Administrators, whose names differ between languages.
			icacls(t, file, "/inheritance:r", "/grant", "*S-1-5-18:R", "*S-1-5-32-544:F")
			// The test's user may not be an administrator.
			user, err := windows.GetCurrentProcessToken().GetTokenUser()
			if err != nil {
				t.Fatal(err)
			}
			icacls(t, file, "/grant", "*"+user.User.Sid.String()+":F")
		}, false},
		{"from the folder", inherit, true},
		{"after the fix the warning gives", func(t *testing.T, file string) {
			list("(A;;FR;;;WD)(A;;FR;;;AU)(A;;FRFX;;;BU)")(t, file)
			applyFix(t, file)
		}, false},
		{"from the folder, after the fix", func(t *testing.T, file string) {
			inherit(t, file)
			applyFix(t, file)
		}, false},
	}
	for _, u := range keyFileUses() {
		for _, tt := range tests {
			t.Run(u.name+"/"+tt.name, func(t *testing.T) { u.check(t, tt.prepare, tt.warns) })
		}
	}
}

// TestAllowsEveryone checks which access lists count as letting everyone
// read a file.
func TestAllowsEveryone(t *testing.T) {
	tests := []struct {
		name, sddl string
		want       bool
	}{
		{"no list", "O:SY", true},
		{"a null list", "D:NO_ACCESS_CONTROL", true},
		{"an empty list", "D:P", false},
		{"SYSTEM and Administrators", "D:P(A;;FA;;;SY)(A;;FA;;;BA)", false},
		{"one user", "D:P(A;;FR;;;S-1-5-21-1-2-3-1001)", false},
		{"Everyone, all rights", "D:P(A;;FA;;;WD)", true},
		{"Everyone, by a generic right", "D:P(A;;GR;;;WD)", true},
		{"Users, all generic rights", "D:P(A;;GA;;;BU)", true},
		{"Users, from the folder", "D:AI(A;ID;0x1200a9;;;BU)", true},
		{"Everyone, only the attributes", "D:P(A;;0x80;;;WD)", false},
		{"Everyone, only for what's inside", "D:P(A;OICIIO;FA;;;WD)", false},
		{"Everyone, denied first", "D:P(D;;FR;;;WD)(A;;FR;;;BU)", false},
		{"Everyone, denied later", "D:P(A;;FR;;;BU)(D;;FR;;;WD)", true},
		{"one user denied first", "D:P(D;;FR;;;S-1-5-21-1-2-3-1001)(A;;FR;;;WD)", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sd, err := windows.SecurityDescriptorFromString(tt.sddl)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := allowsEveryone(sd); err != nil || got != tt.want {
				t.Errorf("allowsEveryone(%s) = %v, %v; want %v", tt.sddl, got, err, tt.want)
			}
		})
	}
}
