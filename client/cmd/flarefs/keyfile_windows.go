//go:build windows

package main

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// keyFileFix is the commands that take everyone's access to a key file away.
// The first makes what the file has from its folder its own, and the second
// removes what's given to Everyone, Authenticated Users and Users. Given both
// options at once, icacls leaves what came from the folder. Their names differ
// between languages, so it has their SIDs.
const keyFileFix = "icacls <file> /inheritance:d, then icacls <file> /remove:g *S-1-1-0 *S-1-5-11 *S-1-5-32-545"

// everyoneCanRead reports whether file's access list lets Everyone,
// Authenticated Users or Users read it. Go's file modes don't say.
func everyoneCanRead(file string) (bool, error) {
	sd, err := windows.GetNamedSecurityInfo(file, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return false, fmt.Errorf("reading the file's access list: %w", err)
	}
	if sd == nil {
		return false, errors.New("the file has no access list to read")
	}
	return allowsEveryone(sd)
}

// allowsEveryone reports whether sd lets an account that's in Everyone,
// Authenticated Users and Users, as nearly all are, read the file. As Windows
// does, it goes by the first entry that allows or denies it.
func allowsEveryone(sd *windows.SECURITY_DESCRIPTOR) (bool, error) {
	dacl, _, err := sd.DACL()
	if errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND) || err == nil && dacl == nil {
		return true, nil // with no list, there's no limit
	}
	if err != nil {
		return false, fmt.Errorf("reading the file's access list: %w", err)
	}
	for i := range uint32(dacl.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return false, fmt.Errorf("reading the file's access list: %w", err)
		}
		// An entry that denies has the same layout as one that allows.
		kind := ace.Header.AceType
		if kind != windows.ACCESS_ALLOWED_ACE_TYPE && kind != windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		const read = windows.FILE_READ_DATA | windows.GENERIC_READ | windows.GENERIC_ALL
		if ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 || ace.Mask&read == 0 {
			continue
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart)) //nolint:gosec // the SID starts there, inside the entry.
		if sid.IsWellKnown(windows.WinWorldSid) || sid.IsWellKnown(windows.WinAuthenticatedUserSid) || sid.IsWellKnown(windows.WinBuiltinUsersSid) {
			return kind == windows.ACCESS_ALLOWED_ACE_TYPE, nil
		}
	}
	return false, nil
}
