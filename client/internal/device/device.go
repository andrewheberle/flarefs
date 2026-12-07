// Package device keeps the Device's ID: random, made once, and kept beside
// the client's caches. The client sends it at every Hello, and the Volume
// answers with the Device's cache key (ADR 0024). The ID isn't secret: only
// a client with valid credentials is given the key.
package device

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// FileName is the file in the cache directory that holds the ID.
const FileName = "device-id"

// valid is the ID's form, which the server checks too: 16 random bytes, as
// 32 lowercase hex characters.
var valid = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ID returns the Device's ID from dir, making it the first time. Making it
// never replaces an ID already there, so mounts starting at once over the
// same dir agree on one.
func ID(dir string) (string, error) {
	path := filepath.Join(dir, FileName)
	id, err := read(path)
	if !errors.Is(err, fs.ErrNotExist) {
		return id, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("making the cache directory for the device ID: %w", err)
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b) // never fails
	if err := create(dir, path, hex.EncodeToString(b)); err != nil {
		return "", err
	}
	// Whatever is there now: this ID, or one another mount made first.
	return read(path)
}

// read reads and checks the ID at path.
func read(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("reading the device ID: %w", err)
	}
	id := strings.TrimSpace(string(b))
	if !valid.MatchString(id) {
		return "", fmt.Errorf("the device ID in %s isn't 32 lowercase hex characters: restore it, or remove it to make a new one, which a later version won't be able to read the old caches with", path)
	}
	return id, nil
}

// create writes id to a temporary file in dir and links it to path, which
// fails rather than replace a file already there.
func create(dir, path, id string) error {
	tmp, err := os.CreateTemp(dir, FileName+".*")
	if err != nil {
		return fmt.Errorf("making the device ID: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.WriteString(id + "\n")
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o600)
	}
	if err != nil {
		return fmt.Errorf("making the device ID: %w", err)
	}
	if err := os.Link(tmp.Name(), path); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("saving the device ID: %w", err)
	}
	return nil
}
