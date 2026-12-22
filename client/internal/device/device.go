// Package device keeps the Device's ID: random, made once, and kept beside
// the client's caches. The client sends it at every Hello, and the Volume
// answers with the Device's cache key (ADR 0024). The ID isn't secret: it
// names the Device, and doesn't prove it. The key is of use only to someone
// who also has the caches, and the ID is beside them.
package device

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// FileName is the file in the cache directory that holds the ID.
const FileName = "device-id"

// valid is the ID's form, which the server checks too: 16 random bytes, as
// 32 lowercase hex characters.
var valid = regexp.MustCompile(`^[0-9a-f]{32}$`)

// settle is how long read waits for an ID that another mount is still
// writing, before calling the file damaged. A write to a small file can
// take over a second on Windows, where antivirus may hold it, so it's 3s:
// longer would only delay the error for a file that is damaged.
var settle = 3 * time.Second

// ID returns the Device's ID from dir, making it the first time. Making it
// never replaces an ID already there, so mounts starting at once over the
// same dir agree on one.
func ID(ctx context.Context, dir string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("reading the device ID: %w", err)
	}
	path := filepath.Join(dir, FileName)
	id, err := read(ctx, path)
	if !errors.Is(err, fs.ErrNotExist) {
		return id, err
	}
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("making the device ID: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("making the cache directory for the device ID: %w", err)
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b) // never fails
	if err := create(ctx, path, hex.EncodeToString(b)); err != nil {
		return "", err
	}
	// Whatever is there now: this ID, or one another mount made first.
	return read(ctx, path)
}

// read reads and checks the ID at path. The ID is complete only once its
// newline, which create writes last, is there. A file that isn't a
// complete ID yet may be one another mount is still writing, so read tries
// again until settle has passed.
func read(ctx context.Context, path string) (string, error) {
	deadline := time.Now().Add(settle)
	for {
		b, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("reading the device ID: %w", err)
		}
		id, complete := strings.CutSuffix(string(b), "\n")
		if complete && valid.MatchString(id) {
			return id, nil
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("the device ID in %s isn't 32 lowercase hex characters: restore it, or remove it to make a new one, which a later version won't be able to read the old caches with", path)
		}
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("reading the device ID: %w", ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// create writes id to path, which must not exist yet: it fails rather than
// replace a file already there, and succeeds when another mount made the
// file first. It uses no hard link, which file systems such as exFAT lack.
// It heeds ctx only until it makes the file: once the file holds the whole
// ID, another mount may already use it, so it must stay.
func create(ctx context.Context, path, id string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("making the device ID: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("making the device ID: %w", err)
	}
	if _, err := f.WriteString(id + "\n"); err != nil {
		// A short write leaves out the newline, so no mount has taken the
		// ID: the file can go.
		_ = f.Close()
		_ = os.Remove(path)
		return fmt.Errorf("saving the device ID: %w", err)
	}
	written()
	err = f.Sync()
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("saving the device ID: %w", err)
	}
	return nil
}

// written is called once create has written the whole ID, for tests.
var written = func() {}
