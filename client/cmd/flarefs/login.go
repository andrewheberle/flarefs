package main

import (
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
	Delete(server string) error
}

// loginCommand is `flarefs login <server-url>`.
type loginCommand struct {
	*simplecommand.Command

	env       environment
	noDefault bool
}

func newLoginCommand(env environment) *loginCommand {
	return &loginCommand{
		Command: simplecommand.New("login", "Stores the token for a server",
			simplecommand.WithLong("Checks the bearer token for the server at <server-url> and stores it for this user, "+
				"for every mount of a Volume there to read: in Credential Manager on Windows, and in a file of mode 600 "+
				"in the config folder elsewhere. It replaces any token stored for that server.\n\n"+
				"The token is read from standard input, or prompted for without echo on a terminal. "+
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
	cd.CobraCommand.Flags().BoolVar(&c.noDefault, "no-default", false, "don't make this server the default for mounts that name none")
	return nil
}

// Run reads and checks the token, then stores it.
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
	token, err := readLoginToken(ctx, server, c.env)
	if err != nil {
		return err
	}
	if err := c.env.checkToken(ctx, server, token); err != nil {
		return err
	}
	if err := c.env.credentials(dir).Set(credential.Key(server), token); err != nil {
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

// logoutCommand is `flarefs logout <server-url>`.
type logoutCommand struct {
	*simplecommand.Command

	env environment
}

func newLogoutCommand(env environment) *logoutCommand {
	return &logoutCommand{
		Command: simplecommand.New("logout", "Removes the token stored for a server",
			simplecommand.WithLong("Removes the token \"flarefs login\" stored for the server at <server-url>. "+
				"Mounts already running keep the token they read."),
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

// Run removes the server's token.
func (c *logoutCommand) Run(_ context.Context, _ *simplecobra.Commandeer, args []string) error {
	server, err := parseServerURL(args[0])
	if err != nil {
		return err
	}
	dir, err := configFolder(c.env)
	if err != nil {
		return err
	}
	err = c.env.credentials(dir).Delete(credential.Key(server))
	if errors.Is(err, credential.ErrNotFound) {
		return fmt.Errorf("no token is stored for %s", server)
	}
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(c.env.stdout, "Logged out of %s.\n", server)
	return nil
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
