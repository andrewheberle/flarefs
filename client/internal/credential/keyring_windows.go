//go:build windows

package credential

import (
	"context"
	"errors"
	"fmt"

	"github.com/zalando/go-keyring"
)

// KeyringStore keeps credentials in Windows Credential Manager, as generic
// credentials persisted for this user on this machine, named
// `<service>:<server>`.
type KeyringStore struct {
	// Service prefixes each credential's target name: "flarefs", or a name
	// of their own for tests.
	Service string
	// LockPath names the lock files: beside it, one for each server's
	// credential, which Set, Replace, Renew, Remove and Delete lock while
	// they work, so a Replace can't miss another process's change, as Credential
	// Manager can't replace a credential only if it's unchanged, and
	// renewals take turns. "" means no lock.
	LockPath string
}

// lock takes the lock for server's credential, if there's one.
func (s KeyringStore) lock(ctx context.Context, server string) (unlock func(), err error) {
	if s.LockPath == "" {
		return func() {}, nil
	}
	return lockFile(ctx, serverLockPath(s.LockPath, server))
}

// Get returns the token stored for server, or [ErrNotFound].
func (s KeyringStore) Get(server string) (string, error) {
	token, err := keyring.Get(s.Service, server)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("reading the credential from Credential Manager: %w", err)
	}
	return token, nil
}

// Set stores token for server, replacing any it had.
func (s KeyringStore) Set(server, token string) error {
	unlock, err := s.lock(context.Background(), server)
	if err != nil {
		return err
	}
	defer unlock()
	return s.set(server, token)
}

// Replace stores token for server if old is what it has, and otherwise
// returns [ErrChanged], or [ErrNotFound] if it has none.
func (s KeyringStore) Replace(server, old, token string) error {
	unlock, err := s.lock(context.Background(), server)
	if err != nil {
		return err
	}
	defer unlock()
	current, err := s.Get(server)
	if err != nil {
		return err
	}
	if current != old {
		return ErrChanged
	}
	return s.set(server, token)
}

// Renew calls renew with the token stored for server, and stores what it
// returns, all while holding server's lock, so another process's Renew of
// server waits for it to finish, then sees what it stored, and a Set,
// Replace or Remove of server waits too, but not one of another server's.
// It returns [ErrNotFound] without calling renew if server has no token,
// and renew's error, storing nothing, if it fails. Waiting for the lock
// ends with ctx. renew mustn't use the store, as it can't take the lock
// again.
func (s KeyringStore) Renew(ctx context.Context, server string, renew func(current string) (string, error)) error {
	unlock, err := s.lock(ctx, server)
	if err != nil {
		return err
	}
	defer unlock()
	current, err := s.Get(server)
	if err != nil {
		return err
	}
	next, err := renew(current)
	if err != nil || next == current {
		return err
	}
	return s.set(server, next)
}

func (s KeyringStore) set(server, token string) error {
	if err := keyring.Set(s.Service, server, token); err != nil {
		return fmt.Errorf("storing the credential in Credential Manager: %w", err)
	}
	return nil
}

// Remove calls revoke with the token stored for server, then removes it, all
// while holding server's lock, as Renew does: a Renew can't replace the token
// between the two, and one that waited finds none (#1047). The token is removed
// whatever comes of revoke, and even if ctx ends meanwhile, but waiting for the
// lock ends with ctx, leaving it stored. It returns [ErrNotFound] without
// calling revoke if server has no token. revoke mustn't use the store, as it
// can't take the lock again.
func (s KeyringStore) Remove(ctx context.Context, server string, revoke func(current string)) error {
	// With nothing to remove, it makes no folder or lock file.
	if _, err := s.Get(server); err != nil {
		return err
	}
	unlock, err := s.lock(ctx, server)
	if err != nil {
		return err
	}
	defer unlock()
	current, err := s.Get(server)
	if err != nil {
		return err
	}
	revoke(current)
	// One already gone, as by hand in Credential Manager, is removed.
	if err := keyring.Delete(s.Service, server); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return fmt.Errorf("removing the credential from Credential Manager: %w", err)
	}
	return nil
}

// Delete removes server's token, or returns [ErrNotFound] if it has none.
func (s KeyringStore) Delete(server string) error {
	return s.Remove(context.Background(), server, func(string) {})
}
