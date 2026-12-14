package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"

	"github.com/andrewheberle/flarefs/client/internal/credential"
	"github.com/andrewheberle/flarefs/client/internal/oauth"
	"github.com/andrewheberle/flarefs/client/internal/session"
)

// signIn is a sign-in `flarefs login` stored, which a command renews as it
// goes: its tokens, and the store that keeps them.
type signIn struct {
	cred  oauth.Credential
	store oauth.Store
}

// source returns a Source for the sign-in, which logs renewals to logger,
// if it's set, and calls onRefused, if it's set, once the server refuses
// to renew it.
func (s *signIn) source(logger *slog.Logger, onRefused func(error)) *oauth.Source {
	return oauth.NewSource(s.cred, s.store, oauth.SourceOptions{
		MaxLength: maxSignInLength,
		OnRefused: onRefused,
		Logger:    logger,
	})
}

// boundStore is the credential store, holding one server's credential.
type boundStore struct {
	store credentialStore
	key   string
}

func (b boundStore) Get() (string, error) {
	v, err := b.store.Get(b.key)
	if errors.Is(err, credential.ErrNotFound) {
		return "", fmt.Errorf("%w: %w", oauth.ErrNotStored, err)
	}
	return v, err
}

func (b boundStore) Replace(old, v string) error {
	err := b.store.Replace(b.key, old, v)
	switch {
	case errors.Is(err, credential.ErrNotFound):
		return fmt.Errorf("%w: %w", oauth.ErrNotStored, err)
	case errors.Is(err, credential.ErrChanged):
		return fmt.Errorf("%w: %w", oauth.ErrChanged, err)
	}
	return err
}

// sessionTokens hands a Session a sign-in's tokens. A renewal the server
// refuses is permanent, so the Session stops trying.
type sessionTokens struct {
	src *oauth.Source
}

func (s sessionTokens) Token(ctx context.Context) (string, error) {
	t, err := s.src.Token(ctx)
	return t, rejected(err)
}

func (s sessionTokens) Refresh(ctx context.Context, refused string) (string, error) {
	t, err := s.src.Refresh(ctx, refused)
	return t, rejected(err)
}

// rejected marks a refused renewal as a refused connection.
func rejected(err error) error {
	if errors.Is(err, oauth.ErrRefused) {
		return fmt.Errorf("%w: %w", session.ErrRejected, err)
	}
	return err
}

// signInAgain says to sign in again, after the server refused to renew the
// sign-in for server.
func signInAgain(server *url.URL, err error) error {
	return fmt.Errorf("%w: run \"flarefs login %s\" to sign in again", err, server)
}
