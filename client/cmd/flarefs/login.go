package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/andrewheberle/flarefs/client/internal/config"
	"github.com/andrewheberle/flarefs/client/internal/credential"
	"github.com/andrewheberle/flarefs/client/internal/device"
	"github.com/andrewheberle/flarefs/client/internal/oauth"
	"github.com/andrewheberle/simplecommand"
	"github.com/bep/simplecobra"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// maxTokenLength is the longest token login stores: the most a generic
// credential in Windows Credential Manager holds, in bytes.
const maxTokenLength = 2560

// tokenCheckTimeout bounds login's check of the token with the server.
const tokenCheckTimeout = 30 * time.Second

// tokenCheckPath is the path login checks the token at. The Worker
// authenticates every request before routing it, so a path it doesn't serve
// answers 401 to a refused token and 404 to an accepted one, without
// reaching a Volume.
const tokenCheckPath = "/v1/"

// credentialStore keeps one credential for each server, by its
// [credential.Key].
type credentialStore interface {
	Get(server string) (string, error)
	Set(server, token string) error
	// Replace stores token if old is what's stored, as one step that a
	// Set or Delete by another process can't come between.
	Replace(server, old, token string) error
	Delete(server string) error
}

// loginCommand is `flarefs login <server-url>`.
type loginCommand struct {
	*simplecommand.Command

	env       environment
	noDefault bool
	token     bool
	noBrowser bool
	cacheDir  string
}

func newLoginCommand(env environment) *loginCommand {
	return &loginCommand{
		Command: simplecommand.New("login", "Signs in to a server",
			simplecommand.WithLong("Signs in to the server at <server-url> in a browser, through the identity provider it names, "+
				"and stores the sign-in for this user, for every mount of a Volume there to use and renew: in Credential Manager on Windows, "+
				"and in a file of mode 600 in the config folder elsewhere. It replaces anything stored for that server. "+
				"The sign-in belongs to this Device, whose ID is kept in the cache folder: give --cache-dir if the mounts do.\n\n"+
				"With no browser, or with --no-browser, it prints the address to open in a browser elsewhere, "+
				"and reads back the address the browser ends on.\n\n"+
				"With --token, it stores the server's shared bearer token instead, checked with the server: "+
				"read from standard input, or prompted for without echo on a terminal.\n\n"+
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
	flags.StringVar(&c.cacheDir, "cache-dir", "", "the cache folder the mounts use, which holds the Device's ID (default: the user cache directory)")
	flags.BoolVar(&c.token, "token", false, "store the server's shared bearer token, read from standard input, rather than sign in")
	cd.CobraCommand.MarkFlagsMutuallyExclusive("token", "no-browser")
	cd.CobraCommand.MarkFlagsMutuallyExclusive("token", "cache-dir")
	return nil
}

// Run signs in, or reads and checks the token, then stores it.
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
	var stored string
	if c.token {
		if stored, err = readLoginToken(ctx, server, c.env); err != nil {
			return err
		}
		if err := c.env.checkToken(ctx, server, stored); err != nil {
			return err
		}
	} else if stored, err = c.signIn(ctx, server); err != nil {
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
	cacheDir, err := resolveCacheDir(c.cacheDir, c.env)
	if err != nil {
		return "", err
	}
	deviceID, err := device.ID(ctx, cacheDir)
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
	if len(stored) > maxTokenLength {
		return "", fmt.Errorf("the sign-in is %d bytes, more than the %d that can be stored", len(stored), maxTokenLength)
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
				"which ends it for every mount of this Device that uses it, and removes it. "+
				"A shared token stored with --token is only removed: mounts already running keep it."),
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
// removed even if it can't be revoked, as when the server can't be reached,
// and the error says so.
func (c *logoutCommand) Run(ctx context.Context, _ *simplecobra.Commandeer, args []string) error {
	server, err := parseServerURL(args[0])
	if err != nil {
		return err
	}
	dir, err := configFolder(c.env)
	if err != nil {
		return err
	}
	store := c.env.credentials(dir)
	key := credential.Key(server)
	stored, err := store.Get(key)
	if errors.Is(err, credential.ErrNotFound) {
		return fmt.Errorf("no token is stored for %s", server)
	}
	if err != nil {
		return err
	}
	// A token given as it is has nothing to revoke. A damaged sign-in
	// can't be revoked, but its refresh token may still work.
	var revokeErr error
	switch cred, err := oauth.Decode(stored); {
	case err == nil:
		revokeErr = revoke(ctx, server, cred)
	case !errors.Is(err, oauth.ErrNotOAuth):
		revokeErr = fmt.Errorf("the stored sign-in is damaged: %w", err)
	}
	if err := store.Delete(key); err != nil && !errors.Is(err, credential.ErrNotFound) {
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
	srv, err := oauth.Discover(ctx, nil, server)
	if err != nil {
		return err
	}
	return oauth.Revoke(ctx, nil, srv.RevocationEndpoint, cred)
}

// readLoginToken reads the token from standard input, prompting for it
// without echo on a terminal, and checks its form. It returns when ctx is
// cancelled, as by Ctrl-C, which main catches, rather than waiting for the
// input to end.
func readLoginToken(ctx context.Context, server *url.URL, env environment) (string, error) {
	var b []byte
	var err error
	if env.isTerminal() {
		_, _ = fmt.Fprintf(env.stderr, "Token for %s: ", server)
		b, err = env.readPassword(ctx)
		if err != nil {
			// Enter ends the line itself.
			_, _ = fmt.Fprintln(env.stderr)
		}
	} else {
		// Bounded, with room for the whitespace that's trimmed.
		b, err = readContext(ctx, func() ([]byte, error) {
			return io.ReadAll(io.LimitReader(env.stdin, 2*maxTokenLength))
		})
	}
	if err != nil {
		return "", fmt.Errorf("reading the token: %w", err)
	}
	token := strings.TrimSpace(string(b))
	switch {
	case token == "":
		return "", errors.New("no token given: type it at the prompt, or pipe it to standard input")
	case strings.HasPrefix(token, serviceKeyPrefix):
		return "", errKeyAsToken
	case len(token) < minTokenLength:
		return "", fmt.Errorf("the token is shorter than %d characters, so the server can't accept it", minTokenLength)
	case len(token) > maxTokenLength:
		return "", fmt.Errorf("the token is longer than %d bytes, the most that can be stored", maxTokenLength)
	case strings.ContainsFunc(token, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }):
		return "", errors.New("the token has spaces or control characters in it, so it can't be sent")
	}
	return token, nil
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

// errTokenCancelled is returned when the user cancels the prompt with
// Ctrl-C or Ctrl-D.
var errTokenCancelled = errors.New("cancelled")

// terminalPassword reads a line from the terminal on standard input without
// echo, as [readTerminalPassword] does.
func terminalPassword(ctx context.Context) ([]byte, error) {
	return readTerminalPassword(ctx, os.Stdin, os.Stderr)
}

// readTerminalPassword reads a line from the terminal in without echo,
// writing what line editing needs to out. It changes and restores the
// terminal's mode itself, in this goroutine, and the read it leaves behind
// when ctx is cancelled changes nothing, so the terminal is always put back
// as it was. In raw mode, Ctrl-C reaches it as a key rather than a signal,
// and cancels it as Ctrl-D does on an empty line.
func readTerminalPassword(ctx context.Context, in *os.File, out io.Writer) ([]byte, error) {
	fd := int(in.Fd()) //nolint:gosec // a file descriptor or handle fits in an int.
	state, err := term.MakeRaw(fd)
	if err != nil {
		return nil, fmt.Errorf("setting up the terminal: %w", err)
	}
	defer func() { _ = term.Restore(fd, state) }()
	t := term.NewTerminal(struct {
		io.Reader
		io.Writer
	}{in, out}, "")
	b, err := readContext(ctx, func() ([]byte, error) {
		line, err := t.ReadPassword("")
		return []byte(line), err
	})
	if errors.Is(err, io.EOF) {
		return nil, errTokenCancelled
	}
	return b, err
}

// httpTokenCheck checks token with the server, without reaching a Volume:
// see [tokenCheckPath].
func httpTokenCheck(ctx context.Context, server *url.URL, token string) error {
	ctx, cancel := context.WithTimeout(ctx, tokenCheckTimeout)
	defer cancel()
	u := *server
	u.Path = tokenCheckPath
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return fmt.Errorf("checking the token: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{
		// A redirect, as to a sign-in page, isn't the Worker's answer.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("checking the token with %s: %w", server, err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	switch resp.StatusCode {
	case http.StatusNotFound:
		return nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("%s refused the token (%s)", server, resp.Status)
	default:
		return fmt.Errorf("checking the token: %s answered %s, where a FlareFS server's native hostname answers 401 or 404", server, resp.Status)
	}
}
