// Package device keeps the Device's ID: random, made once for each user on a
// machine, and kept apart from the client's caches, which can be deleted
// without it. The client sends it at every Hello, and the Volume answers with
// the Device's cache key (ADR 0024). The ID isn't secret: it names the
// Device, and doesn't prove it. The key is of use only to someone who also
// has the caches.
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

// FileName is the file that holds the ID.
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
// never replaces an ID already there, so mounts starting at once agree on
// one. Rather than make a new ID, it copies one kept in old, if old isn't ""
// and holds one, and leaves old's in place.
func ID(ctx context.Context, dir, old string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("reading the device ID: %w", err)
	}
	path := filepath.Join(dir, FileName)
	id, err := read(ctx, path)
	if !errors.Is(err, fs.ErrNotExist) {
		return id, err
	}
	id, err = first(ctx, old)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("making the device ID: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("making the folder for the device ID: %w", err)
	}
	if err := create(ctx, path, id); err != nil {
		return "", err
	}
	// Whatever is there now: this ID, or one another mount made first.
	return read(ctx, path)
}

// first returns the ID to start with: the one kept in old, if there's one,
// or a new one. A damaged one in old is an error, as a new ID in its place
// would leave the caches it opens unreadable.
func first(ctx context.Context, old string) (string, error) {
	if old != "" {
		id, err := read(ctx, filepath.Join(old, FileName))
		if !errors.Is(err, fs.ErrNotExist) {
			return id, err
		}
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b) // never fails
	return hex.EncodeToString(b), nil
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
