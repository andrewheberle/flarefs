//go:build windows

package credential

import (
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
	if err := keyring.Set(s.Service, server, token); err != nil {
		return fmt.Errorf("storing the credential in Credential Manager: %w", err)
	}
	return nil
}

// Delete removes server's token, or returns [ErrNotFound] if it has none.
func (s KeyringStore) Delete(server string) error {
	err := keyring.Delete(s.Service, server)
	if errors.Is(err, keyring.ErrNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("removing the credential from Credential Manager: %w", err)
	}
	return nil
}
