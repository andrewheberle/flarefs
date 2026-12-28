//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/oauth"
	"github.com/andrewheberle/flarefs/client/internal/session"
)

// openTestSession opens a Session on the dev Volume, without a mount, as the
// machine named machine.
func openTestSession(t *testing.T, machine string) *session.Session {
	t.Helper()
	cred, err := oauth.Decode(signedIn(t))
	if err != nil {
		t.Fatal(err)
	}
	id, err := machineDevice(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	server, err := url.Parse("http://" + env.server)
	if err != nil {
		t.Fatal(err)
	}
	tokens := fixedToken(cred.AccessToken)
	s, err := session.Open(t.Context(), session.Config{
		Dialer:           &session.WebSocketDialer{Server: server, Volume: volume, Tokens: tokens},
		Machine:          machine,
		DeviceID:         id,
		ReconnectTimeout: 10 * time.Second,
		Tokens:           tokens,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// TestTwoMountsHolders has two Sessions open a file, one to write it and one
// to read it, and checks that flarefs holders lists each until it's released,
// and refuses a path that doesn't exist. The Sessions have no mounts, so each
// can name a machine of its own. The name puts it in the Windows job's mounts
// tests too.
func TestTwoMountsHolders(t *testing.T) {
	name := fmt.Sprintf("holders-%d.db", time.Now().UnixNano())
	server := "http://" + env.server
	signIn := storeSignIn(t, env.server, signedIn(t))
	holders := func(path string) (string, error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, env.bin, "holders", server, volume, path)
		cmd.Env = append(os.Environ(), signIn...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	// lists checks that the file's holders are those want matches, in order.
	lists := func(when string, want ...string) {
		t.Helper()
		out, err := holders(name)
		if err != nil {
			t.Fatalf("holders %s: %v\n%s", when, err, out)
		}
		lines := strings.Split(strings.TrimSpace(out), "\n")
		if len(lines) != len(want) {
			t.Fatalf("holders %s printed\n%s\nwant %d lines", when, out, len(want))
		}
		for i, re := range want {
			if !regexp.MustCompile("^" + re + "$").MatchString(lines[i]) {
				t.Errorf("holders %s: line %d is %q, want it to match %q", when, i, lines[i], re)
			}
		}
	}
	open := func(s *session.Session, disposition flarefsv1.Disposition, access, share *flarefsv1.Access) uint64 {
		t.Helper()
		reply, err := s.Call(t.Context(), &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Open{Open: &flarefsv1.Open{
			Path: []string{name}, Disposition: disposition, Want: flarefsv1.Want_WANT_FILE, Access: access, Share: share,
		}}})
		if err != nil {
			t.Fatal(err)
		}
		return reply.GetOpen().GetHandle()
	}
	release := func(s *session.Session, handle uint64) {
		t.Helper()
		if _, err := s.Call(t.Context(), &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Release{Release: &flarefsv1.Release{Handle: handle}}}); err != nil {
			t.Fatal(err)
		}
	}

	if out, err := holders(name); err == nil || !strings.Contains(out, "there's no file \""+name+"\"") {
		t.Errorf("holders of a path that doesn't exist = %v, want it refused:\n%s", err, out)
	}

	writer, reader := openTestSession(t, "holders-writer"), openTestSession(t, "holders-reader")
	writing := open(writer, flarefsv1.Disposition_DISPOSITION_CREATE,
		&flarefsv1.Access{Read: true, Write: true}, &flarefsv1.Access{Read: true, Write: true, Delete: true})
	// It doesn't share delete, so the server registers a Handle for it.
	reading := open(reader, flarefsv1.Disposition_DISPOSITION_OPEN,
		&flarefsv1.Access{Read: true}, &flarefsv1.Access{Read: true, Write: true})

	const heading = "WHO +MACHINE +OPEN FOR"
	who := regexp.QuoteMeta(testUser)
	lists("with both open", heading, who+" +holders-writer +writing", who+" +holders-reader +reading")
	release(writer, writing)
	lists("once the writer closed it", heading, who+" +holders-reader +reading")
	release(reader, reading)
	lists("once both closed it", "No one has "+regexp.QuoteMeta(name)+" open .*")
}
