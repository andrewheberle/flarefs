//go:build !windows

package credential

import (
	"encoding/json"
	"errors"
	"fmt"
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
	creds, err := s.read()
	if err != nil {
		return err
	}
	creds[server] = token
	return s.write(creds)
}

// Delete removes server's token, or returns [ErrNotFound] if it has none.
func (s FileStore) Delete(server string) error {
	creds, err := s.read()
	if err != nil {
		return err
	}
	if _, ok := creds[server]; !ok {
		return ErrNotFound
	}
	delete(creds, server)
	return s.write(creds)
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
	if d.More() {
		return nil, fmt.Errorf("the credentials file %s has more than one JSON value", s.Path)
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
