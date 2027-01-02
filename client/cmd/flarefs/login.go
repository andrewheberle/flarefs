package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path/filepath"

	"github.com/andrewheberle/flarefs/client/internal/config"
	"github.com/andrewheberle/flarefs/client/internal/credential"
	"github.com/andrewheberle/flarefs/client/internal/oauth"
	"github.com/andrewheberle/simplecommand"
	"github.com/bep/simplecobra"
	"github.com/spf13/cobra"
)

// maxSignInLength is the longest sign-in login stores: the most a generic
// credential in Windows Credential Manager holds, in bytes.
const maxSignInLength = 2560

// credentialStore keeps one credential for each server, by its
// [credential.Key].
type credentialStore interface {
	Get(server string) (string, error)
	Set(server, token string) error
	// Replace stores token if old is what's stored, as one step that a
	// Set or Remove by another process can't come between.
	Replace(server, old, token string) error
	// Renew calls renew with the token stored for server and stores what
	// it returns, holding the lock that a Set, Replace or Remove takes, so
	// renewals by other processes take turns (#528).
	Renew(ctx context.Context, server string, renew func(current string) (string, error)) error
	// Remove calls revoke with the token stored for server, then removes it
	// whatever comes of that, holding the same lock, so no renewal can come
	// between (#1047). Waiting for the lock ends with ctx.
	Remove(ctx context.Context, server string, revoke func(current string)) error
}

// loginCommand is `flarefs login <server-url>`.
type loginCommand struct {
	*simplecommand.Command

	env       environment
	noDefault bool
	noBrowser bool
}

func newLoginCommand(env environment) *loginCommand {
	return &loginCommand{
		Command: simplecommand.New("login", "Signs in to a server",
			simplecommand.WithLong("Signs in to the server at <server-url> in a browser, through the identity provider it names, "+
				"and stores the sign-in for this user, for every mount of a Volume there to use and renew: in Credential Manager on Windows, "+
				"and in a file of mode 600 in the config folder elsewhere. It replaces anything stored for that server. "+
				"The sign-in is for this user on this machine, and every mount uses it, whatever its cache folder.\n\n"+
				"With no browser, or with --no-browser, it prints the address to open in a browser elsewhere, "+
				"and reads back the address the browser ends on.\n\n"+
				"The server becomes the default for mounts that name none, unless --no-default is given."),
			simplecommand.WithArgs(cobra.ExactArgs(1)),
		),
		env: env,
	}
}

// Init adds the login command's flags.
func (c *loginCommand) Init(cd *simplecobra.Commandeer) error {
	if err := c.Command.Init(cd); err != nil {
		return fmt.Errorf("initialising the login command: %w", err)
	}
	cd.CobraCommand.Use = "login <server-url> [flags]"
	flags := cd.CobraCommand.Flags()
	flags.BoolVar(&c.noDefault, "no-default", false, "don't make this server the default for mounts that name none")
	flags.BoolVar(&c.noBrowser, "no-browser", false, "print the address to sign in at, rather than open a browser, and read back the address the browser ends on")
	return nil
}

// Run signs in, then stores the sign-in.
func (c *loginCommand) Run(ctx context.Context, _ *simplecobra.Commandeer, args []string) error {
	server, err := parseServerURL(args[0])
	if err != nil {
		return err
	}
	dir, err := configFolder(c.env)
	if err != nil {
		return err
	}
	// The config file is checked first, so a bad one fails before
	// anything is stored.
	if _, err := loadConfig(dir); err != nil {
		return err
	}
	stored, err := c.signIn(ctx, server)
	if err != nil {
		return err
	}
	if err := c.env.credentials(dir).Set(credential.Key(server), stored); err != nil {
		return err
	}
	if !c.noDefault {
		if err := config.SetServer(filepath.Join(dir, configFileName), server.String()); err != nil {
			return err
		}
	}
	_, _ = fmt.Fprintf(c.env.stdout, "Logged in to %s.\n", server)
	return nil
}

// signIn signs in to server through its OAuth server, for this Device, and
// returns the credential to store.
func (c *loginCommand) signIn(ctx context.Context, server *url.URL) (string, error) {
	deviceID, err := machineDevice(ctx, c.env)
	if err != nil {
		return "", err
	}
	srv, err := oauth.Discover(ctx, nil, server)
	if err != nil {
		return "", err
	}
	s := oauth.SignIn{
		Server:   srv,
		DeviceID: deviceID,
		Out:      c.env.stderr,
		Paste:    func(ctx context.Context) (string, error) { return readLine(ctx, c.env.stdin) },
	}
	if !c.noBrowser {
		s.OpenBrowser = c.env.openBrowser
	}
	cred, err := s.Run(ctx)
	if err != nil {
		return "", err
	}
	stored := cred.Encode()
	if len(stored) > maxSignInLength {
		return "", fmt.Errorf("the sign-in is %d bytes, more than the %d that can be stored", len(stored), maxSignInLength)
	}
	return stored, nil
}

// maxLine bounds a line read from standard input, as a pasted address.
const maxLine = 16 << 10

// readLine reads a line from in, returning once ctx is cancelled.
func readLine(ctx context.Context, in io.Reader) (string, error) {
	b, err := readContext(ctx, func() ([]byte, error) {
		line, err := bufio.NewReader(io.LimitReader(in, maxLine)).ReadString('\n')
		if errors.Is(err, io.EOF) && line != "" {
			err = nil
		}
		return []byte(line), err
	})
	return string(b), err
}

// logoutCommand is `flarefs logout <server-url>`.
type logoutCommand struct {
	*simplecommand.Command

	env environment
}

func newLogoutCommand(env environment) *logoutCommand {
	return &logoutCommand{
		Command: simplecommand.New("logout", "Signs out of a server",
			simplecommand.WithLong("Revokes the sign-in \"flarefs login\" stored for the server at <server-url>, "+
				"which signs out every mount of this Device that uses it, and removes it. "+
				"Those mounts stay up, refusing every call, until \"flarefs login\" signs in again. "+
				"One stored for an http:// server on another machine, which FlareFS no longer uses, is only removed. "+
				"A shared token an earlier version stored with --token is only removed."),
			simplecommand.WithArgs(cobra.ExactArgs(1)),
		),
		env: env,
	}
}

// Init sets the logout command's usage line.
func (c *logoutCommand) Init(cd *simplecobra.Commandeer) error {
	if err := c.Command.Init(cd); err != nil {
		return fmt.Errorf("initialising the logout command: %w", err)
	}
	cd.CobraCommand.Use = "logout <server-url>"
	return nil
}

// Run revokes the server's sign-in, if it's one, and removes it. It's
// removed even if it can't be revoked, as when the server can't be reached or
// is one parseServerURL refuses, and the error says so. Mounts that would
// renew it meanwhile wait, then find it gone.
func (c *logoutCommand) Run(ctx context.Context, _ *simplecobra.Commandeer, args []string) error {
	server, err := parseAnyServerURL(args[0])
	if err != nil {
		return err
	}
	dir, err := configFolder(c.env)
	if err != nil {
		return err
	}
	var revokeErr error
	err = c.env.credentials(dir).Remove(ctx, credential.Key(server), func(stored string) {
		// A shared token an earlier version stored has nothing to revoke. A
		// damaged sign-in can't be revoked, but its refresh token may still
		// work.
		switch cred, err := oauth.Decode(stored); {
		case err == nil:
			revokeErr = revoke(ctx, server, cred)
		case !errors.Is(err, oauth.ErrNotOAuth):
			revokeErr = fmt.Errorf("the stored sign-in is damaged: %w", err)
		}
	})
	if errors.Is(err, credential.ErrNotFound) {
		return fmt.Errorf("no token is stored for %s", server)
	}
	if err != nil {
		return err
	}
	if revokeErr != nil {
		return fmt.Errorf("removed the sign-in stored for %s, but couldn't revoke it, so it lasts until it's unused for 30 days, "+
			"or an admin revokes it: %w", server, revokeErr)
	}
	_, _ = fmt.Fprintf(c.env.stdout, "Logged out of %s.\n", server)
	return nil
}

// revoke revokes cred's Grant at server's OAuth server.
func revoke(ctx context.Context, server *url.URL, cred oauth.Credential) error {
	if !encryptedOrLocal(server) {
		return errors.New("revoking it would send it unencrypted over http://")
	}
	endpoint, err := oauth.RevocationEndpoint(ctx, nil, server)
	if err != nil {
		return err
	}
	return oauth.Revoke(ctx, nil, endpoint, cred)
}

// readContext returns what read returns, or ctx's error once it's
// cancelled. A read cancelled so is left blocked, which is no matter as the
// command then ends.
func readContext(ctx context.Context, read func() ([]byte, error)) ([]byte, error) {
	type result struct {
		b   []byte
		err error
	}
	done := make(chan result, 1)
	go func() {
		b, err := read()
		done <- result{b, err}
	}()
	select {
	case r := <-done:
		return r.b, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
