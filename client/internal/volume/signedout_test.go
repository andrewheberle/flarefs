package volume

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// signingOut is a Volume whose sign-in can end, and the server behind it.
type signingOut struct {
	*Volume
	s *server
	// ended is set while the Session is over, so every call fails.
	ended atomic.Bool
	// calls counts the calls that reach the Session, over or not.
	calls atomic.Int32
	// refused has end leave the mount with No access, rather than Signed out.
	refused bool
	// lapses has end leave the mount's sign-in lapsed instead, which lapsed
	// says it has.
	lapses bool
	lapsed atomic.Bool
}

// shutOuts are the ways a mount is shut out, and what its calls then fail
// with.
var shutOuts = []struct {
	name    string
	refused bool
	lapses  bool
	want    error
}{
	{"Signed out", false, false, vfs.ErrSignedOut},
	{"No access", true, false, vfs.ErrNoAccess},
	{"lapsed", false, true, vfs.ErrSignInLapsed},
}

// errNoVolume is a Session the server refused for good.
var errNoVolume = fmt.Errorf("connecting: %w: the server has no such Volume", session.ErrRejected)

func newSigningOut(t *testing.T) *signingOut {
	t.Helper()
	so := &signingOut{s: newServer()}
	so.Volume = testVolumeOn(t, &interceptor{so.s, func(context.Context, *flarefsv1.ClientMessage) (bool, error) {
		so.calls.Add(1)
		if so.ended.Load() {
			return true, fmt.Errorf("renewing the sign-in: %w", session.ErrRejected)
		}
		return false, nil
	}}, so.s, t.TempDir())
	so.opts.SignInLapsed = so.lapsed.Load
	return so
}

// end ends the sign-in, or has the server refuse the mount, and with it the
// Session, which releases its Handles.
func (so *signingOut) end() {
	switch {
	case so.lapses:
		so.lapsed.Store(true)
	case so.refused:
		so.LoseAccess(errNoVolume)
	default:
		so.SignOut()
	}
	so.ended.Store(true)
	so.s.dropSession()
}

// resume opens a Session for a new sign-in, whose caches start empty unless
// caughtUp is set.
func (so *signingOut) resume(t *testing.T, caughtUp bool) {
	t.Helper()
	n := so.SignOuts()
	info := hello("one")
	info.CaughtUp = caughtUp
	so.Hello(info)
	so.ended.Store(false)
	so.lapsed.Store(false)
	so.Reconnected(false)
	if !so.lapses && !so.SignIn(n) {
		t.Fatal("SignIn = false, want true")
	}
}

func (so *signingOut) open(t *testing.T, access vfs.Access) vfs.Handle {
	t.Helper()
	_, h, err := so.Open(t.Context(), vfs.OpenRequest{Path: []string{"Docs", "a.txt"}, Disposition: vfs.DispositionOpen, Access: access, Share: vfs.ShareAll})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// TestSignedOutRefusesEveryCall checks that every call fails while the mount
// is shut out, though the cache could answer some, and works again after.
func TestSignedOutRefusesEveryCall(t *testing.T) {
	for _, tt := range shutOuts {
		t.Run(tt.name, func(t *testing.T) { refusesEveryCall(t, tt.refused, tt.lapses, tt.want) })
	}
}

func refusesEveryCall(t *testing.T, refused, lapses bool, want error) {
	ctx := t.Context()
	so := newSigningOut(t)
	so.refused, so.lapses = refused, lapses
	id := find(t, so.Volume, "Docs", "a.txt").ID
	if _, err := so.ReadDir(ctx, 2); err != nil {
		t.Fatal(err)
	}
	r, err := so.OpenRead(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if got := readAll(t, r); got != "original" {
		t.Fatalf("read %q", got)
	}
	h := so.open(t, vfs.Access{Read: true, Write: true, Delete: true})
	defer func() { _ = h.Close() }()
	if got := readAll(t, h); got != "original" {
		t.Fatalf("read %q", got)
	}

	b := make([]byte, 4)
	calls := map[string]func() error{
		"Lookup":  func() error { _, err := so.Lookup(ctx, 2, "a.txt"); return err },
		"GetInfo": func() error { _, err := so.GetInfo(ctx, id); return err },
		"Resolve": func() error { _, err := so.Resolve(ctx, []string{"Docs"}); return err },
		"ReadDir": func() error { _, err := so.ReadDir(ctx, 2); return err },
		"Path":    func() error { _, err := so.Path(ctx, id); return err },
		"OpenRead": func() error {
			f, err := so.OpenRead(ctx, id)
			if err == nil {
				_ = f.Close()
			}
			return err
		},
		"SetInfo":             func() error { _, err := so.SetInfo(ctx, id, vfs.Info{Written: &testTime}); return err },
		"Touch":               func() error { _, err := so.Touch(ctx, id); return err },
		"Allocate":            func() error { return so.Allocate(ctx, id, 8) },
		"read":                func() error { _, err := h.ReadAt(ctx, b, 0); return err },
		"read-only":           func() error { _, err := r.ReadAt(ctx, b, 0); return err },
		"SetDelete":           func() error { _, err := h.SetDelete(ctx, false); return err },
		"ReadDir of the root": func() error { _, err := so.ReadDir(ctx, vfs.RootID); return err },
	}
	refusedOnly := map[string]func() error{
		"Open": func() error {
			_, _, err := so.Open(ctx, vfs.OpenRequest{Path: []string{"Docs"}, Disposition: vfs.DispositionOpen})
			return err
		},
		"OpenWrite": func() error { _, err := so.OpenWrite(ctx, id, true); return err },
		"Create":    func() error { _, _, err := so.Create(ctx, 2, "new.txt", vfs.CreateOptions{}); return err },
		"Mkdir":     func() error { _, err := so.Mkdir(ctx, 2, "new"); return err },
		"Unlink":    func() error { return so.Unlink(ctx, 2, "a.txt", false) },
		"Rename":    func() error { _, err := so.Rename(ctx, 2, "a.txt", 2, "b.txt"); return err },
		"Truncate":  func() error { return so.Truncate(ctx, id, 0) },
		"write":     func() error { _, err := h.WriteAt(ctx, b, 0); return err },
		"cut":       func() error { return h.Truncate(ctx, 1) },
		"overwrite": func() error { _, err := h.Overwrite(ctx, false, 0); return err },
		"move":      func() error { _, err := h.Rename(ctx, []string{"b.txt"}, false); return err },
	}
	so.end()
	before := so.calls.Load()
	for _, all := range []map[string]func() error{calls, refusedOnly} {
		for name, call := range all {
			if err := call(); !errors.Is(err, want) || errors.Is(err, session.ErrRejected) {
				t.Errorf("%s while shut out = %v, want %v alone", name, err, want)
			}
		}
	}
	if n := so.calls.Load() - before; n != 0 {
		t.Errorf("%d calls made while shut out, want none", n)
	}
	so.resume(t, false)
	for name, call := range calls {
		if err := call(); err != nil {
			t.Errorf("%s once let in again = %v", name, err)
		}
	}
	if got := readAll(t, h); got != "original" {
		t.Errorf("the open from before reads %q", got)
	}
}

// TestSignedOutRoot checks the exception for the root: its attributes are
// answered, by ID, by path and through an open, whether or not they're
// cached, without waiting for a look for a new sign-in.
func TestSignedOutRoot(t *testing.T) {
	type test struct {
		name    string
		refused bool
		lapses  bool
		want    error
		cached  bool
	}
	var tests []test
	for _, s := range shutOuts {
		tests = append(tests, test{s.name, s.refused, s.lapses, s.want, false}, test{s.name, s.refused, s.lapses, s.want, true})
	}
	for _, state := range tests {
		cached := state.cached
		t.Run(fmt.Sprintf("%s, cached %t", state.name, cached), func(t *testing.T) {
			ctx := t.Context()
			so := newSigningOut(t)
			so.refused, so.lapses = state.refused, state.lapses
			if cached {
				find(t, so.Volume)
			}
			looks, waited := 0, false
			so.opts.CheckSignIn = func(_ context.Context, wait bool) {
				looks++
				waited = waited || wait
			}
			so.end()
			before := so.calls.Load()
			byID, err := so.GetInfo(ctx, vfs.RootID)
			if err != nil || byID.ID != vfs.RootID || !byID.Folder {
				t.Errorf("GetInfo = %+v, %v; want the root", byID, err)
			}
			byPath, err := so.Resolve(ctx, nil)
			if err != nil || byPath != byID {
				t.Errorf("Resolve = %+v, %v; want %+v", byPath, err, byID)
			}
			e, h, err := so.Open(ctx, vfs.OpenRequest{Disposition: vfs.DispositionOpen, Want: vfs.WantFolder, Access: vfs.Access{Read: true}, Share: vfs.ShareAll})
			if err != nil || e != byID {
				t.Fatalf("Open = %+v, %v; want %+v", e, err, byID)
			}
			// A lapsed sign-in isn't ended, so there's no other to look for.
			if looks == 0 != state.lapses || waited {
				t.Errorf("%d looks for a new sign-in, waited for: %t; want some, and no wait", looks, waited)
			}
			// Nothing else is let through it.
			if _, err := h.SetDelete(ctx, true); !errors.Is(err, state.want) {
				t.Errorf("SetDelete = %v, want %v", err, state.want)
			}
			if err := errors.Join(h.Cleanup(ctx, false), h.Close()); err != nil {
				t.Errorf("closing the root = %v", err)
			}
			if _, _, err := so.Open(ctx, vfs.OpenRequest{Disposition: vfs.DispositionOpen, Want: vfs.WantFile}); !errors.Is(err, vfs.ErrIsFolder) {
				t.Errorf("opening the root as a file = %v, want vfs.ErrIsFolder", err)
			}
			if n := so.calls.Load() - before; n != 0 {
				t.Errorf("%d calls made, want none", n)
			}
		})
	}
}

// TestRootAsTheSignInEnds checks that the root's attributes are answered even
// if the sign-in ends during the call for them.
func TestRootAsTheSignInEnds(t *testing.T) {
	calls := map[string]func(v *Volume) (vfs.Entry, error){
		"GetInfo": func(v *Volume) (vfs.Entry, error) { return v.GetInfo(t.Context(), vfs.RootID) },
		"Resolve": func(v *Volume) (vfs.Entry, error) { return v.Resolve(t.Context(), nil) },
		"Open": func(v *Volume) (vfs.Entry, error) {
			e, h, err := v.Open(t.Context(), vfs.OpenRequest{Disposition: vfs.DispositionOpen, Want: vfs.WantFolder, Access: vfs.Access{Read: true, Delete: true}, Share: vfs.ShareAll})
			if err == nil {
				err = h.Close()
			}
			return e, err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			var v *Volume
			made := 0
			s := newServer()
			v = testVolumeOn(t, &interceptor{s, func(context.Context, *flarefsv1.ClientMessage) (bool, error) {
				made++
				v.SignOut()
				return true, session.ErrClosed
			}}, s, t.TempDir())
			if e, err := call(v); err != nil || e.ID != vfs.RootID || !e.Folder {
				t.Errorf("%s = %+v, %v; want the root", name, e, err)
			}
			if made == 0 {
				t.Error("no call made, so the sign-in didn't end during it")
			}
		})
	}
}

// TestReadAsTheSignInEnds checks that a read under way as the sign-in ends
// gives out no content, though it could be read.
func TestReadAsTheSignInEnds(t *testing.T) {
	for _, writes := range []bool{false, true} {
		t.Run(fmt.Sprintf("open for writing %t", writes), func(t *testing.T) {
			so := newSigningOut(t)
			id := find(t, so.Volume, "Docs", "a.txt").ID
			f, err := so.OpenRead(t.Context(), id)
			if writes {
				f, err = so.OpenWrite(t.Context(), id, true)
			}
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = f.Close() }()
			// The end comes once begin has let the read through: a read
			// made while Signed out goes on if there's a new sign-in, which
			// ends at once.
			so.SignOut()
			so.opts.CheckSignIn = func(context.Context, bool) {
				so.SignIn(so.SignOuts())
				so.signIn.ended.Add(1)
			}
			if n, err := f.ReadAt(t.Context(), make([]byte, 4), 0); n != 0 || !errors.Is(err, vfs.ErrSignedOut) {
				t.Errorf("ReadAt = %d, %v; want vfs.ErrSignedOut", n, err)
			}
		})
	}
}

// TestShutOutStates checks which state the mount is in as it's refused and its
// sign-in ends, in either order.
func TestShutOutStates(t *testing.T) {
	so := newSigningOut(t)
	state := func(when string, signedOut, noAccess bool) {
		t.Helper()
		if so.SignedOut() != signedOut || so.NoAccess() != noAccess || so.ShutOut() != (signedOut || noAccess) {
			t.Errorf("%s: Signed out %t, No access %t, shut out %t; want %t and %t", when, so.SignedOut(), so.NoAccess(), so.ShutOut(), signedOut, noAccess)
		}
	}
	state("at first", false, false)
	if !so.LoseAccess(errNoVolume) {
		t.Error("the first LoseAccess = false, want true")
	}
	if so.LoseAccess(errNoVolume) {
		t.Error("LoseAccess again = true, want false")
	}
	state("refused", false, true)
	if _, err := so.ReadDir(t.Context(), vfs.RootID); !strings.Contains(fmt.Sprint(err), "no such Volume") || strings.Contains(fmt.Sprint(err), "sign in") {
		t.Errorf("a call = %v, want the server's reason, and nothing about signing in", err)
	}
	so.SignOut()
	state("the sign-in ended", true, false)
	if !so.LoseAccess(errNoVolume) {
		t.Error("LoseAccess once Signed out = false, want true")
	}
	state("the next one refused", false, true)
	so.SignIn(so.SignOuts())
	state("let in", false, false)
}

// TestRefusedKeyIsFinal checks that a mount whose service key is refused
// refuses every call, saying why, and that nothing lets it in again: it
// doesn't look for a sign-in or call the server, and no other state replaces
// it.
func TestRefusedKeyIsFinal(t *testing.T) {
	ctx := t.Context()
	so := newSigningOut(t)
	id := find(t, so.Volume, "Docs", "a.txt").ID
	h := so.open(t, vfs.Access{Read: true, Write: true})
	defer func() { _ = h.Close() }()
	if got := readAll(t, h); got != "original" {
		t.Fatalf("read %q", got)
	}
	d := &dropper{Invalidator: &idRecorder{}}
	so.SetInvalidator(d)
	so.opts.CheckSignIn = func(context.Context, bool) { t.Error("looked for a sign-in") }
	so.RefuseKey()
	if d.drops != 1 {
		t.Errorf("told the kernel %d times to drop content, want once", d.drops)
	}
	before := so.calls.Load()
	refuses := func(when string) {
		t.Helper()
		for name, call := range map[string]func() error{
			"read":    func() error { _, err := h.ReadAt(ctx, make([]byte, 4), 0); return err },
			"GetInfo": func() error { _, err := so.GetInfo(ctx, id); return err },
			"ReadDir": func() error { _, err := so.ReadDir(ctx, 2); return err },
			"Create":  func() error { _, _, err := so.Create(ctx, 2, "new.txt", vfs.CreateOptions{}); return err },
		} {
			err := call()
			if !errors.Is(err, vfs.ErrKeyRefused) || !vfs.IsShutOut(err) {
				t.Errorf("%s %s = %v, want vfs.ErrKeyRefused", name, when, err)
			}
			if strings.Contains(fmt.Sprint(err), "sign in") {
				t.Errorf("%s %s says to sign in: %v", name, when, err)
			}
		}
		if _, err := so.GetInfo(ctx, vfs.RootID); err != nil {
			t.Errorf("the root's attributes %s = %v, want them answered", when, err)
		}
	}
	refuses("once refused")
	if so.LoseAccess(errNoVolume) {
		t.Error("LoseAccess = true, want false")
	}
	refuses("after LoseAccess")
	so.SignOut()
	refuses("after SignOut")
	if so.SignIn(so.SignOuts()) {
		t.Error("SignIn = true, want false")
	}
	refuses("after SignIn")
	if n := so.calls.Load() - before; n != 0 {
		t.Errorf("%d calls made, want none", n)
	}
}

// TestSignOutDropsContent checks that the kernel is told to forget what it
// has cached of open files, once per sign-out.
func TestSignOutDropsContent(t *testing.T) {
	so := newSigningOut(t)
	d := &dropper{Invalidator: &idRecorder{}}
	so.SetInvalidator(d)
	so.SignOut()
	if d.drops != 1 {
		t.Errorf("told %d times, want once", d.drops)
	}
	so.LoseAccess(errNoVolume)
	if d.drops != 2 {
		t.Errorf("told %d times once access is lost too, want twice", d.drops)
	}
}

// TestShutOutBeforeTheKernelsMount checks that a mount shut out before it
// knows how to tell the kernel to forget content tells it once it does, as a
// call could be answered in between.
func TestShutOutBeforeTheKernelsMount(t *testing.T) {
	for _, tt := range []struct {
		name  string
		out   func(v *Volume)
		drops int
	}{
		{"service key refused", (*Volume).RefuseKey, 1},
		{"Signed out", (*Volume).SignOut, 1},
		{"let in", func(*Volume) {}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			so := newSigningOut(t)
			tt.out(so.Volume)
			d := &dropper{Invalidator: &idRecorder{}}
			so.SetInvalidator(d)
			if d.drops != tt.drops {
				t.Errorf("told %d times, want %d", d.drops, tt.drops)
			}
		})
	}
}

type dropper struct {
	vfs.Invalidator
	drops int
}

func (d *dropper) DropContent() { d.drops++ }

// TestSignedOutLooksForASignIn checks that a call while Signed out looks for
// a new sign-in, and goes on if there is one.
func TestSignedOutLooksForASignIn(t *testing.T) {
	so := newSigningOut(t)
	so.end()
	found := false
	so.opts.CheckSignIn = func(context.Context, bool) {
		if found {
			so.resume(t, false)
		}
	}
	if _, err := so.Resolve(t.Context(), []string{"Docs"}); !errors.Is(err, vfs.ErrSignedOut) {
		t.Errorf("Resolve = %v, want vfs.ErrSignedOut", err)
	}
	found = true
	if _, err := so.Resolve(t.Context(), []string{"Docs"}); err != nil {
		t.Errorf("Resolve with a new sign-in stored = %v", err)
	}
}

// TestKeepsSignedIn checks that each call has an expired sign-in renewed
// first, that one the renewal ends the sign-in of is refused, as is one it's
// interrupted in, and that a mount that's shut out doesn't try.
func TestKeepsSignedIn(t *testing.T) {
	so := newSigningOut(t)
	ctx := t.Context()
	tries := 0
	var renew func() error
	so.opts.KeepSignedIn = func(context.Context) error {
		tries++
		return renew()
	}
	resolve := func() error { _, err := so.Resolve(ctx, []string{"Docs"}); return err }

	renew = func() error { return nil }
	if err := resolve(); err != nil || tries != 1 {
		t.Errorf("Resolve = %v after %d tries, want it answered after one", err, tries)
	}
	renew = func() error { return context.Canceled }
	if err := resolve(); !errors.Is(err, context.Canceled) {
		t.Errorf("Resolve, interrupted = %v, want context.Canceled", err)
	}
	renew = func() error { so.SignOut(); return nil }
	if err := resolve(); !errors.Is(err, vfs.ErrSignedOut) {
		t.Errorf("Resolve as the sign-in is refused = %v, want vfs.ErrSignedOut", err)
	}
	tries = 0
	if err := resolve(); !errors.Is(err, vfs.ErrSignedOut) || tries != 0 {
		t.Errorf("Resolve while Signed out = %v after %d tries, want none", err, tries)
	}
}

// TestLapse checks that a mount whose sign-in lapsed is offline, not shut out
// by the server, doesn't look for another sign-in, goes on at the call that
// has it renewed, and can still be Signed out.
func TestLapse(t *testing.T) {
	so := newSigningOut(t)
	ctx := t.Context()
	var log logBuffer
	so.log = slog.New(slog.NewTextHandler(&log, nil))
	d := &dropper{Invalidator: &idRecorder{}}
	so.SetInvalidator(d)
	so.opts.CheckSignIn = func(context.Context, bool) { t.Error("looked for another sign-in") }
	renewed := false
	so.opts.KeepSignedIn = func(context.Context) error {
		if renewed {
			so.lapsed.Store(false)
		}
		return nil
	}
	resolve := func() error { _, err := so.Resolve(ctx, []string{"Docs"}); return err }

	so.lapsed.Store(true)
	for range 2 {
		if err := resolve(); !errors.Is(err, vfs.ErrSignInLapsed) {
			t.Errorf("Resolve = %v, want vfs.ErrSignInLapsed", err)
		}
	}
	if so.ShutOut() || so.SignedOut() || so.NoAccess() {
		t.Error("a mount that's only offline says the server shut it out")
	}
	if _, err := so.GetInfo(ctx, vfs.RootID); err != nil {
		t.Errorf("the root's attributes = %v, want them answered", err)
	}
	if n := strings.Count(log.String(), "level=ERROR"); n != 1 || d.drops != 1 {
		t.Errorf("logged %d times and dropped the kernel's content %d times, want once each:\n%s", n, d.drops, log.String())
	}
	renewed = true
	if err := resolve(); err != nil {
		t.Errorf("Resolve once renewed = %v", err)
	}
	renewed = false
	so.lapsed.Store(true)
	_ = resolve()
	so.opts.CheckSignIn = nil
	if !so.LoseAccess(errNoVolume) {
		t.Error("LoseAccess = false, want it to say that the state begins")
	}
	so.SignOut()
	so.lapsed.Store(false)
	if err := resolve(); !errors.Is(err, vfs.ErrSignedOut) {
		t.Errorf("Resolve once Signed out = %v, want vfs.ErrSignedOut", err)
	}
}

// TestSignInThatEndedMeanwhile checks that the mount stays Signed out if the
// new sign-in is refused before SignIn.
func TestSignInThatEndedMeanwhile(t *testing.T) {
	so := newSigningOut(t)
	so.SignOut()
	n := so.SignOuts()
	so.SignOut()
	if so.SignIn(n) || !so.SignedOut() {
		t.Error("signed in with a sign-in that has ended")
	}
}

// TestCallCutShortByTheSignInsEnd checks that a call under way as the
// sign-in ends fails for that, though the mount is signed in again by then,
// and that what the server refused stays its refusal.
func TestCallCutShortByTheSignInsEnd(t *testing.T) {
	for _, tt := range []struct {
		name string
		// lost says the mount loses access, rather than its sign-in ending.
		lost bool
		err  error
		want error
	}{
		{"the Session ended", false, session.ErrClosed, vfs.ErrSignedOut},
		{"a chunk transfer failed", false, data.ErrTransferFailed, vfs.ErrSignedOut},
		{"refused", false, refusal(flarefsv1.Code_CODE_NOT_EMPTY), refusal(flarefsv1.Code_CODE_NOT_EMPTY)},
		{"the reconnect refused", true, errNoVolume, vfs.ErrNoAccess},
		{"the reconnect refused as the server is too old", true, refusal(flarefsv1.Code_CODE_UNSUPPORTED_PROTOCOL), vfs.ErrNoAccess},
		{"refused as access is lost", true, refusal(flarefsv1.Code_CODE_NOT_EMPTY), refusal(flarefsv1.Code_CODE_NOT_EMPTY)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var v *Volume
			s := newServer()
			v = testVolumeOn(t, &interceptor{s, func(_ context.Context, m *flarefsv1.ClientMessage) (bool, error) {
				if m.GetUnlink() == nil {
					return false, nil
				}
				if tt.lost {
					v.LoseAccess(tt.err)
				} else {
					v.SignOut()
				}
				v.SignIn(v.SignOuts())
				return true, tt.err
			}}, s, t.TempDir())
			find(t, v, "Docs", "a.txt")
			err := v.Unlink(t.Context(), 2, "a.txt", false)
			var r *session.RefusalError
			if errors.As(tt.want, &r) {
				if code(err) != r.Code || vfs.IsShutOut(err) {
					t.Errorf("Unlink = %v, want %v", err, tt.want)
				}
			} else if !errors.Is(err, tt.want) || errors.Is(err, tt.err) || code(err) != flarefsv1.Code_CODE_UNSPECIFIED {
				t.Errorf("Unlink = %v, want %v alone", err, tt.want)
			}
		})
	}
}

// TestSignedOutSaves checks that what couldn't be saved while Signed out is
// saved once signed in again, with no other call, whether or not its file is
// still open.
func TestSignedOutSaves(t *testing.T) {
	tests := []struct {
		name string
		// close closes the file, or tries to save it, while Signed out.
		close func(t *testing.T, h vfs.Handle)
		// meanwhile is what happens before the mount is signed in again.
		meanwhile func(s *server)
		caughtUp  bool
		// refused has the mount lose access, rather than be Signed out.
		refused bool
		// lapses has the sign-in lapse instead.
		lapses bool
		// original is what the file then holds, and copied whether the
		// changes are in a Conflicted copy.
		original string
		copied   bool
	}{
		{name: "flushed, and still open", close: func(*testing.T, vfs.Handle) {}, original: "mineinal"},
		{name: "closed", close: closeHandle, original: "mineinal"},
		{name: "closed with No access", close: closeHandle, refused: true, original: "mineinal"},
		{name: "closed once the sign-in lapsed", close: closeHandle, lapses: true, original: "mineinal"},
		{name: "closed, with the caches kept", close: closeHandle, caughtUp: true, original: "mineinal"},
		{
			name: "closed, and changed elsewhere", close: closeHandle,
			meanwhile: func(s *server) { s.commitElsewhere(3, []byte("theirs")) },
			original:  "theirs", copied: true,
		},
		{
			name: "closed, and open elsewhere", close: closeHandle,
			meanwhile: func(s *server) {
				s.setOnOpen(func(*flarefsv1.Open) error { return refusal(flarefsv1.Code_CODE_SHARING_VIOLATION) })
			},
			original: "original", copied: true,
		},
		{
			name: "closed, and deleted elsewhere", close: closeHandle,
			meanwhile: func(s *server) {
				s.mu.Lock()
				defer s.mu.Unlock()
				delete(s.files, 3)
			},
			copied: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			so := newSigningOut(t)
			so.refused, so.lapses = tt.refused, tt.lapses
			find(t, so.Volume, "Docs", "a.txt")
			h := so.open(t, vfs.Access{Read: true, Write: true})
			mustWrite(t, h, "mine", 0)
			so.end()
			if err := h.Flush(ctx); !vfs.IsShutOut(err) {
				t.Fatalf("Flush = %v, want it shut out", err)
			}
			tt.close(t, h)
			if tt.meanwhile != nil {
				tt.meanwhile(so.s)
			}
			so.resume(t, tt.caughtUp)
			so.wg.Wait()
			if tt.original != "" {
				if got, _ := so.s.content(3); got != tt.original {
					t.Errorf("the file holds %q, want %q", got, tt.original)
				}
			}
			if got, ok := so.s.named(2, conflictedA); ok != tt.copied || ok && got != "mineinal" {
				t.Errorf("the Conflicted copy holds %q, %t; want one: %t", got, ok, tt.copied)
			}
			_ = h.Close()
			if n := so.WorkingCopies(); n != 0 {
				t.Errorf("%d Working copies left", n)
			}
		})
	}
}

// closeHandle closes h as WinFsp does: Cleanup, whose failure keeps the
// Handle, then Close.
func closeHandle(t *testing.T, h vfs.Handle) {
	t.Helper()
	if err := h.Cleanup(t.Context(), false); !vfs.IsShutOut(err) {
		t.Errorf("Cleanup = %v, want it shut out", err)
	}
	if err := h.Close(); err != nil {
		t.Errorf("Close = %v", err)
	}
}

// TestRenewedAfterALapse checks that a mount whose sign-in lapsed goes on once
// told that it was renewed, and makes the save that failed, with no call.
func TestRenewedAfterALapse(t *testing.T) {
	so := newSigningOut(t)
	find(t, so.Volume, "Docs", "a.txt")
	h := so.open(t, vfs.Access{Read: true, Write: true})
	mustWrite(t, h, "mine", 0)
	so.lapsed.Store(true)
	closeHandle(t, h)
	so.Renewed()
	if err := so.shutOutBy(); !errors.Is(err, vfs.ErrSignInLapsed) {
		t.Errorf("refused with %v while still lapsed, want vfs.ErrSignInLapsed", err)
	}
	so.lapsed.Store(false)
	so.Renewed()
	so.wg.Wait()
	if got, _ := so.s.content(3); got != "mineinal" {
		t.Errorf("the file holds %q, want the save's", got)
	}
	so.SignOut()
	so.Renewed()
	if !so.SignedOut() {
		t.Error("Renewed let in a mount that's Signed out")
	}
}

// TestSaveCutShortByTheSignInsEnd checks that a save under way as the
// sign-in ends is done once signed in again, and tried again if the
// connection then drops.
func TestSaveCutShortByTheSignInsEnd(t *testing.T) {
	var so signingOut
	so.s = newServer()
	var commits atomic.Int32
	so.Volume = testVolumeOn(t, &interceptor{so.s, func(_ context.Context, m *flarefsv1.ClientMessage) (bool, error) {
		if m.GetCommit() == nil {
			return false, nil
		}
		switch commits.Add(1) {
		case 1:
			so.end()
			return true, session.ErrClosed
		case 2:
			return true, session.ErrDisconnected
		}
		return false, nil
	}}, so.s, t.TempDir())
	find(t, so.Volume, "Docs", "a.txt")
	h := so.open(t, vfs.Access{Read: true, Write: true})
	mustWrite(t, h, "mine", 0)
	closeHandle(t, h)
	so.resume(t, false)
	so.wg.Wait()
	if got, _ := so.s.content(3); got != "mineinal" {
		t.Errorf("the file holds %q, want the save's", got)
	}
}

// TestSaveNotedAgainMeanwhile checks that a failed save noted while an
// earlier one of the same file is being saved in the background is saved
// too, though the sign-in lasts.
func TestSaveNotedAgainMeanwhile(t *testing.T) {
	var so signingOut
	so.s = newServer()
	var h vfs.Handle
	commits := 0
	so.Volume = testVolumeOn(t, &interceptor{so.s, func(ctx context.Context, m *flarefsv1.ClientMessage) (bool, error) {
		if m.GetCommit() == nil {
			return false, nil
		}
		if commits++; commits == 1 {
			// A Flush from before the sign-in ended fails only now, with
			// more written, and this save fails too.
			o := h.(*openedHandle)
			_ = so.saveFailed(ctx, o.e, o.f.(*handle), vfs.ErrSignedOut)
			return true, refusal(flarefsv1.Code_CODE_UNIMPLEMENTED)
		}
		return false, nil
	}}, so.s, t.TempDir())
	find(t, so.Volume, "Docs", "a.txt")
	h = so.open(t, vfs.Access{Read: true, Write: true})
	mustWrite(t, h, "mine", 0)
	so.end()
	if err := h.Flush(t.Context()); !errors.Is(err, vfs.ErrSignedOut) {
		t.Fatalf("Flush = %v, want vfs.ErrSignedOut", err)
	}
	so.resume(t, false)
	so.wg.Wait()
	if got, _ := so.s.content(3); got != "mineinal" {
		t.Errorf("the file holds %q, want the save's", got)
	}
	_ = h.Close()
}

// TestSignedOutSaveLogged checks that a save refused while Signed out says so
// in the log, once, though WinFsp tries it at Cleanup and at Close.
func TestSignedOutSaveLogged(t *testing.T) {
	so := newSigningOut(t)
	var log logBuffer
	so.log = slog.New(slog.NewTextHandler(&log, nil))
	find(t, so.Volume, "Docs", "a.txt")
	h := so.open(t, vfs.Access{Read: true, Write: true})
	mustWrite(t, h, "mine", 0)
	so.end()
	_ = h.Flush(t.Context())
	closeHandle(t, h)
	if n := strings.Count(log.String(), "can't save this machine"); n != 1 {
		t.Errorf("%d lines about the save, want 1:\n%s", n, log.String())
	}
}

// TestSignedOutLateWriteLogged checks that a write refused while Signed out
// says so in the log, once, if it comes through a view of a file its program
// has closed, as nothing else says that it's lost (ADR 0047).
func TestSignedOutLateWriteLogged(t *testing.T) {
	so := newSigningOut(t)
	var log logBuffer
	so.cur.Load().fs.log = slog.New(slog.NewTextHandler(&log, nil))
	h := so.open(t, vfs.Access{Read: true, Write: true})
	mustWrite(t, h, "mine", 0)
	if err := h.Cleanup(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	so.end()
	for range 2 {
		if _, err := h.WriteAt(t.Context(), []byte("late"), 0); !errors.Is(err, vfs.ErrSignedOut) {
			t.Fatalf("WriteAt = %v, want vfs.ErrSignedOut", err)
		}
	}
	_ = h.Close()
	if n := strings.Count(log.String(), "that's lost"); n != 1 {
		t.Errorf("%d lines about the write, want 1:\n%s", n, log.String())
	}
}

// TestSignedOutUnderLoad ends and resumes the sign-in while files are being
// written, for the race detector, and checks that nothing written is lost.
func TestSignedOutUnderLoad(t *testing.T) {
	so := newSigningOut(t)
	ctx := t.Context()
	find(t, so.Volume, "Docs", "a.txt")
	var wg sync.WaitGroup
	stop := make(chan struct{})
	var last atomic.Value
	last.Store("original")
	wg.Go(func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			f, err := so.OpenWrite(ctx, 3, true)
			if err != nil {
				continue
			}
			text := fmt.Sprintf("%08d", i)
			if _, err := f.WriteAt(ctx, []byte(text), 0); err == nil {
				last.Store(text)
			}
			_ = f.Flush(ctx)
			_ = f.Close()
		}
	})
	for range 50 {
		time.Sleep(time.Millisecond)
		so.end()
		time.Sleep(time.Millisecond)
		so.resume(t, false)
	}
	close(stop)
	wg.Wait()
	so.wg.Wait()
	got, _ := so.s.content(3)
	if want := last.Load().(string); got != want && !so.s.anyHolds(want) {
		t.Errorf("the file holds %q, and no copy the last write, %q", got, want)
	}
}

// anyHolds reports whether any file holds want.
func (s *server) anyHolds(want string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.files {
		if string(f.content) == want {
			return true
		}
	}
	return false
}
