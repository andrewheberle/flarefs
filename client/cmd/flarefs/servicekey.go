package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/andrewheberle/flarefs/client/internal/session"
)

// serviceKeyEnv names the environment variable that holds a service
// account's key (ADR 0036). Like the token, the key is never a flag's
// value, which would show in the process list.
const serviceKeyEnv = "FLAREFS_SERVICE_KEY"

// serviceKeyPrefix starts every service account's key, so secret scanners
// can recognise one.
const serviceKeyPrefix = "flarefs_sa_"

// serviceKeyForm is a service account's key as the server issues it:
// flarefs_sa_<Device ID>_<secret>, with the account's Device ID as 32
// lowercase hex characters and 32 random bytes in unpadded base64url.
var serviceKeyForm = regexp.MustCompile(`^flarefs_sa_([0-9a-f]{32})_[A-Za-z0-9_-]{43}$`)

// exitKeyRefused is the status a command exits with once the server has
// refused its service key: EX_NOPERM from sysexits.h. Running the command
// again with the same key can't help, so a service manager can be told not
// to restart it.
const exitKeyRefused = 77

// errKeyAsToken is a service account's key given where a token goes, as a
// token it would be sent with the wrong Device, and `flarefs login` must
// never store one (ADR 0036).
var errKeyAsToken = errors.New("that's a service account's key, not a token: give it in " + serviceKeyEnv + " or with --service-key-file")

// errServiceKeyRefused is the server refusing a service key.
var errServiceKeyRefused = errors.New("the server refused the service key: it may be revoked or expired, or lack the client scope, so ask the operator for a new one")

// serviceKey is a service account's key, and the Device it names.
type serviceKey struct {
	key    string
	device string
}

// credentials are what a command calls the server with: a service key, or
// else a token given as it is, or else the sign-in `flarefs login` stored.
type credentials struct {
	service *serviceKey
	token   string
	signIn  *signIn
}

// kind names the credentials for the log, without their value.
func (c credentials) kind() string {
	switch {
	case c.service != nil:
		return "service key"
	case c.signIn != nil:
		return "sign-in"
	default:
		return "token"
	}
}

// readCredentials reads the credentials for server: a service key from
// serviceKeyFile or the environment if there's one, and otherwise the
// token, as readToken does. A service key and --token-file together are
// refused, as one of them would be ignored.
func readCredentials(serviceKeyFile, tokenFile string, server *url.URL, env environment) (credentials, error) {
	key, err := readServiceKey(serviceKeyFile, env)
	if err != nil {
		return credentials{}, err
	}
	if key != nil {
		if tokenFile != "" {
			return credentials{}, fmt.Errorf("give a service key (--service-key-file or %s) or --token-file, not both", serviceKeyEnv)
		}
		return credentials{service: key}, nil
	}
	token, stored, err := readToken(tokenFile, server, env)
	if err != nil {
		return credentials{}, err
	}
	return credentials{token: token, signIn: stored}, nil
}

// readServiceKey reads a service account's key from file if it's given,
// and otherwise from the environment, returning nil if neither has one.
func readServiceKey(file string, env environment) (*serviceKey, error) {
	if file != "" {
		b, err := env.readFile(file)
		if err != nil {
			return nil, fmt.Errorf("reading the service key file: %w", err)
		}
		// A byte order mark, as Windows Notepad may write, isn't part of it.
		key := strings.TrimSpace(strings.TrimPrefix(string(b), "\uFEFF"))
		if key == "" {
			return nil, fmt.Errorf("the service key file %s is empty", file)
		}
		return parseServiceKey(key, "the service key file "+file)
	}
	key := strings.TrimSpace(env.getenv(serviceKeyEnv))
	if key == "" {
		return nil, nil
	}
	return parseServiceKey(key, serviceKeyEnv)
}

// parseServiceKey checks that key, read from where, is a service
// account's key, and takes its Device from it. Its errors never quote the
// key.
func parseServiceKey(key, where string) (*serviceKey, error) {
	if !strings.HasPrefix(key, serviceKeyPrefix) {
		return nil, fmt.Errorf("%s doesn't hold a service key, which starts %s", where, serviceKeyPrefix)
	}
	m := serviceKeyForm.FindStringSubmatch(key)
	if m == nil {
		return nil, fmt.Errorf("the service key in %s isn't %s<Device ID>_<secret>, with a 32-character Device ID and a 43-character secret: it may be cut short, or have a line break in it", where, serviceKeyPrefix)
	}
	return &serviceKey{key: key, device: m[1]}, nil
}

// cacheDirFor returns dir, or the default cache folder for creds. A
// service key's Device has its own, under service/<Device ID>, as a
// Device's caches are sealed with a key of its own (ADR 0024), so they
// can't share a folder with a person's mounts. So with a service key, a
// dir from the config file, which is a person's, is ignored: fromConfig
// says it came from there rather than the command line.
func cacheDirFor(dir string, fromConfig bool, creds credentials, env environment) (string, error) {
	if creds.service != nil && fromConfig {
		dir = ""
	}
	base, err := resolveCacheDir(dir, env)
	if err != nil || dir != "" || creds.service == nil {
		return base, err
	}
	return filepath.Join(base, "service", creds.service.device), nil
}

// serviceKeySource hands a Session and the chunk client a service key.
// The key can't be renewed, so a refusal is final: Refresh fails with an
// error wrapping session.ErrRejected and errServiceKeyRefused, and calls
// onRefused, if it's set, the first time.
type serviceKeySource struct {
	key       string
	onRefused func(error)
	once      sync.Once
}

func (s *serviceKeySource) Token(context.Context) (string, error) {
	return s.key, nil
}

func (s *serviceKeySource) Refresh(context.Context, string) (string, error) {
	if s.onRefused != nil {
		s.once.Do(func() { s.onRefused(errServiceKeyRefused) })
	}
	return "", fmt.Errorf("%w: %w", session.ErrRejected, errServiceKeyRefused)
}

// exitStatus is the status the process exits with after err:
// exitKeyRefused once the server has refused a service key, and 1
// otherwise.
func exitStatus(err error) int {
	if errors.Is(err, errServiceKeyRefused) {
		return exitKeyRefused
	}
	return 1
}
