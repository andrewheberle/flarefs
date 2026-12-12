package winfsp

import (
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// TestNewRefusesAFileInfoTimeout checks that New refuses a timeout below
// zero or past MaxFileInfoTimeout before it mounts anything: WinFsp would
// cache file data with an infinite one.
func TestNewRefusesAFileInfoTimeout(t *testing.T) {
	for _, d := range []time.Duration{-time.Second, MaxFileInfoTimeout + time.Millisecond} {
		t.Run(d.String(), func(t *testing.T) {
			m, err := New(t.Context(), "Q:", newFakeFS(), Options{FileInfoTimeout: d})
			if err == nil {
				m.Unmount()
				t.Fatal("New mounted, want a refusal of the timeout")
			}
			if !strings.Contains(err.Error(), "file info timeout") {
				t.Errorf("New = %v, want a refusal of the timeout", err)
			}
		})
	}
}

// TestSecurityDescriptorAllowsOnlyTheUser checks that the descriptor every
// file has is owned by the mounting user, and allows full access to that
// user, SYSTEM and Administrators, and to no one else (#254).
func TestSecurityDescriptorAllowsOnlyTheUser(t *testing.T) {
	// FILE_ALL_ACCESS, SDDL's FA, which x/sys doesn't name.
	const fileAllAccess = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1ff
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		t.Fatal(err)
	}
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		t.Fatal(err)
	}
	sd, err := securityDescriptor()
	if err != nil {
		t.Fatal(err)
	}

	owner, _, err := sd.Owner()
	if err != nil {
		t.Fatal(err)
	}
	if !owner.Equals(user.User.Sid) {
		t.Errorf("owner = %v, want the mounting user %v", owner, user.User.Sid)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		name string
		sid  *windows.SID
	}{
		{"the mounting user", user.User.Sid},
		{"SYSTEM", system},
		{"Administrators", admins},
	}
	if int(dacl.AceCount) != len(want) {
		t.Fatalf("the DACL has %d entries, want %d: %v", dacl.AceCount, len(want), sd)
	}
	for i, w := range want {
		t.Run(w.name, func(t *testing.T) {
			var ace *windows.ACCESS_ALLOWED_ACE
			if err := windows.GetAce(dacl, uint32(i), &ace); err != nil {
				t.Fatal(err)
			}
			// The SID starts at SidStart and runs past the struct, as
			// Windows lays an ACE out.
			sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
			if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || !sid.Equals(w.sid) || ace.Mask != fileAllAccess {
				t.Errorf("entry %d = type %d, %v, mask %#x; want an allow of %#x for %v", i, ace.Header.AceType, sid, ace.Mask, fileAllAccess, w.sid)
			}
		})
	}
}
