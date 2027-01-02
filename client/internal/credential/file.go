//go:build !windows

package credential

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// FileStore keeps credentials in one JSON file of mode 600, an object from
// each server's [Key] to its token.
type FileStore struct {
	// Path is the file's path. Its folder is made, mode 700, if it's
	// missing.
	Path string
}

// Get returns the token stored for server, or [ErrNotFound].
func (s FileStore) Get(server string) (string, error) {
	creds, err := s.read()
	if err != nil {
		return "", err
	}
	token, ok := creds[server]
	if !ok {
		return "", ErrNotFound
	}
	return token, nil
}

// Set stores token for server, replacing any it had.
func (s FileStore) Set(server, token string) error {
	unlock, err := s.lockFor(server)
	if err != nil {
		return err
	}
	defer unlock()
	creds, err := s.read()
	if err != nil {
		return err
	}
	creds[server] = token
	return s.write(creds)
}

// Replace stores token for server if old is what it has, and otherwise
// returns [ErrChanged], or [ErrNotFound] if it has none. A Set or Delete
// by another process can't come between the check and the write.
func (s FileStore) Replace(server, old, token string) error {
	unlock, err := s.lockFor(server)
	if err != nil {
		return err
	}
	defer unlock()
	creds, err := s.read()
	if err != nil {
		return err
	}
	current, ok := creds[server]
	switch {
	case !ok:
		return ErrNotFound
	case current != old:
		return ErrChanged
	}
	creds[server] = token
	return s.write(creds)
}

// Renew calls renew with the token stored for server, and stores what it
// returns, all while holding server's lock, so another process's Renew of
// server waits for it to finish, then sees what it stored, and a Set,
// Replace or Delete of server waits too. Others' credentials aren't held
// up: the file is locked only to write it. It returns [ErrNotFound]
// without calling renew if server has no token, and renew's error, storing
// nothing, if it fails. Waiting for server's lock ends with ctx. renew
// mustn't use the store, as it can't take the lock again.
func (s FileStore) Renew(ctx context.Context, server string, renew func(current string) (string, error)) error {
	unlockServer, err := lockFile(ctx, serverLockPath(s.Path+".lock", server))
	if err != nil {
		return err
	}
	defer unlockServer()
	current, err := s.Get(server)
	if err != nil {
		return err
	}
	next, err := renew(current)
	if err != nil || next == current {
		return err
	}
	// Briefly, and whatever ctx, so a renewal made isn't lost.
	unlock, err := s.lock(context.Background())
	if err != nil {
		return err
	}
	defer unlock()
	creds, err := s.read()
	if err != nil {
		return err
	}
	creds[server] = next
	return s.write(creds)
}

// Remove calls revoke with the token stored for server, then removes it, all
// while holding server's lock, as Renew does: a Renew can't replace the token
// between the two, and one that waited finds none (#1047). The token is removed
// whatever comes of revoke, and even if ctx ends meanwhile, but waiting for the
// lock ends with ctx, leaving it stored. It returns [ErrNotFound] without
// calling revoke if server has no token. revoke mustn't use the store, as it
// can't take the lock again.
func (s FileStore) Remove(ctx context.Context, server string, revoke func(current string)) error {
	// With nothing to remove, it makes no folder or lock file.
	if _, err := s.Get(server); err != nil {
		return err
	}
	unlockServer, err := lockFile(ctx, serverLockPath(s.Path+".lock", server))
	if err != nil {
		return err
	}
	defer unlockServer()
	current, err := s.Get(server)
	if err != nil {
		return err
	}
	revoke(current)
	// Briefly, and whatever ctx, so a token revoked isn't left.
	unlock, err := s.lock(context.Background())
	if err != nil {
		return err
	}
	defer unlock()
	creds, err := s.read()
	if err != nil {
		return err
	}
	delete(creds, server)
	return s.write(creds)
}

// Delete removes server's token, or returns [ErrNotFound] if it has none.
func (s FileStore) Delete(server string) error {
	return s.Remove(context.Background(), server, func(string) {})
}

// lock takes an exclusive lock on <Path>.lock, for a change to the file to
// hold from before it reads the file until it has replaced it, so
// two at once can't lose either's change.
func (s FileStore) lock(ctx context.Context) (unlock func(), err error) {
	return lockFile(ctx, s.Path+".lock")
}

// lockFor takes server's lock, then the file's, for a change to server's
// token: it waits for a Renew or Remove of server, which holds server's
// lock while it calls the server, but not for one of another server's.
func (s FileStore) lockFor(server string) (unlock func(), err error) {
	unlockServer, err := lockFile(context.Background(), serverLockPath(s.Path+".lock", server))
	if err != nil {
		return nil, err
	}
	unlockFile, err := s.lock(context.Background())
	if err != nil {
		unlockServer()
		return nil, err
	}
	return func() {
		unlockFile()
		unlockServer()
	}, nil
}

// read returns the file's credentials, or none if it's missing. It refuses a
// file others can read, as ssh does a private key.
func (s FileStore) read() (map[string]string, error) {
	f, err := os.Open(s.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("opening the credentials file: %w", err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("reading the credentials file: %w", err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("the credentials file %s can be read by other users (mode %v): run chmod 600 on it", s.Path, info.Mode().Perm())
	}
	creds := map[string]string{}
	d := json.NewDecoder(f)
	if err := d.Decode(&creds); err != nil {
		return nil, fmt.Errorf("the credentials file %s isn't a JSON object of strings: %w", s.Path, err)
	}
	// More would miss a stray closing bracket after the object.
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("the credentials file %s has more after its JSON object", s.Path)
	}
	if creds == nil {
		// The file held null.
		creds = map[string]string{}
	}
	return creds, nil
}

// write replaces the file with creds, through a temporary file renamed over
// it, so a crash leaves the old file or the new one.
func (s FileStore) write(creds map[string]string) error {
	b, err := json.MarshalIndent(creds, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding the credentials: %w", err)
	}
	dir := filepath.Dir(s.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("making the credentials folder: %w", err)
	}
	f, err := os.CreateTemp(dir, ".credentials-*.json")
	if err != nil {
		return fmt.Errorf("writing the credentials file: %w", err)
	}
	defer func() { _ = os.Remove(f.Name()) }()
	// CreateTemp makes it mode 600 already; this says so.
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return fmt.Errorf("writing the credentials file: %w", err)
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		_ = f.Close()
		return fmt.Errorf("writing the credentials file: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("writing the credentials file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("writing the credentials file: %w", err)
	}
	if err := os.Rename(f.Name(), s.Path); err != nil {
		return fmt.Errorf("replacing the credentials file: %w", err)
	}
	return nil
}
