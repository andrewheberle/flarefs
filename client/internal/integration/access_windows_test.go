//go:build integration && windows

package integration

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// TestOtherAccountsAreRefused checks that a mount opens only to the user
// who made it (#254). Its UNC path is machine-wide while it runs, so
// another local account could otherwise reach the files with the first
// user's Session. It goes through the UNC path, as a drive letter belongs
// to one sign-in.
func TestOtherAccountsAreRefused(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("creating a local user needs an elevated test")
	}
	m := startMount(t, "")
	root := `\\flarefs\` + m.uncName() + `\`
	if err := openDir(root); err != nil {
		t.Fatalf("opening %s as the mounting user = %v, want success", root, err)
	}

	other := newLocalUser(t)
	err := as(t, other, func() error { return openDir(root) })
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Errorf("opening %s as another local user = %v, want access denied", root, err)
	}
}

// uncName returns the name m is served as, in \\flarefs\<name>.
func (m *mount) uncName() string {
	m.t.Helper()
	for i, f := range m.extra {
		if f == "--unc-name" && i+1 < len(m.extra) {
			return m.extra[i+1]
		}
	}
	m.t.Fatal("the mount has no --unc-name")
	return ""
}

// openDir opens the folder at path for listing, and closes it.
func openDir(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return fmt.Errorf("opening %s: %w", path, err)
	}
	return windows.CloseHandle(h)
}

// newLocalUser creates a local user, an ordinary member of Users, signs it
// in, and deletes it when the test ends. It returns the sign-in's token.
func newLocalUser(t *testing.T) windows.Token {
	t.Helper()
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	name := "flarefs-" + hex.EncodeToString(b)
	_, _ = rand.Read(b)
	// 14 characters at most, or net user asks whether to go on; with every
	// class of character, for the password policy.
	password := "Aa1!" + hex.EncodeToString(b)
	if out, err := exec.Command("net", "user", name, password, "/add").CombinedOutput(); err != nil {
		t.Fatalf("creating the local user %s: %v\n%s", name, err, out)
	}
	t.Cleanup(func() {
		if out, err := exec.Command("net", "user", name, "/delete").CombinedOutput(); err != nil {
			t.Errorf("deleting the local user %s: %v\n%s", name, err, out)
		}
	})
	tok, err := logonUser(name, password)
	if err != nil {
		t.Fatalf("signing in as %s: %v", name, err)
	}
	t.Cleanup(func() { _ = tok.Close() })
	return tok
}

// procLogonUserW is advapi32's LogonUserW, which x/sys doesn't wrap.
var procLogonUserW = windows.NewLazySystemDLL("advapi32.dll").NewProc("LogonUserW")

// logonUser signs a local user in over the network, which needs no profile
// and no right to sign in at the machine, and returns the token.
func logonUser(name, password string) (windows.Token, error) {
	const logonNetwork, providerDefault = 3, 0 // LOGON32_LOGON_NETWORK, LOGON32_PROVIDER_DEFAULT
	u, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	d, err := windows.UTF16PtrFromString(".")
	if err != nil {
		return 0, err
	}
	p, err := windows.UTF16PtrFromString(password)
	if err != nil {
		return 0, err
	}
	var tok windows.Token
	r, _, err := procLogonUserW.Call(uintptr(unsafe.Pointer(u)), uintptr(unsafe.Pointer(d)), uintptr(unsafe.Pointer(p)),
		logonNetwork, providerDefault, uintptr(unsafe.Pointer(&tok)))
	if r == 0 {
		return 0, fmt.Errorf("LogonUserW: %w", err)
	}
	return tok, nil
}

// as runs f on one OS thread, impersonating the user tok signed in.
func as(t *testing.T, tok windows.Token, f func() error) error {
	t.Helper()
	var imp windows.Token
	if err := windows.DuplicateTokenEx(tok, windows.TOKEN_IMPERSONATE|windows.TOKEN_QUERY, nil,
		windows.SecurityImpersonation, windows.TokenImpersonation, &imp); err != nil {
		t.Fatalf("duplicating the token: %v", err)
	}
	defer func() { _ = imp.Close() }()
	runtime.LockOSThread()
	if err := windows.SetThreadToken(nil, imp); err != nil {
		runtime.UnlockOSThread()
		t.Fatalf("impersonating: %v", err)
	}
	err := f()
	if revertErr := windows.RevertToSelf(); revertErr != nil {
		// The thread stays locked, so it ends with the goroutine rather
		// than run other code as the other user.
		t.Fatalf("reverting to self: %v", revertErr)
	}
	runtime.UnlockOSThread()
	return err
}
