package oauth

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// credentialType marks a stored credential as an OAuth one, rather than the
// shared token an earlier version's `flarefs login --token` stored as it is.
const credentialType = "oauth"

// Credential is what a sign-in leaves for mounts to use: the tokens, and
// what refreshing them needs, so a mount refreshes without discovering the
// OAuth server again.
type Credential struct {
	ClientID      string
	TokenEndpoint string
	Resource      string
	AccessToken   string
	RefreshToken  string
	// Expiry is when the access token expires.
	Expiry time.Time
}

// stored is a [Credential] as it's stored, as JSON.
type stored struct {
	Type          string    `json:"type"`
	ClientID      string    `json:"client_id"`
	TokenEndpoint string    `json:"token_endpoint"`
	Resource      string    `json:"resource"`
	AccessToken   string    `json:"access_token"`
	RefreshToken  string    `json:"refresh_token"`
	Expiry        time.Time `json:"expiry"`
}

// Encode returns c as it's stored: as JSON, which a shared token can't be.
func (c Credential) Encode() string {
	b, err := json.Marshal(stored{
		Type:          credentialType,
		ClientID:      c.ClientID,
		TokenEndpoint: c.TokenEndpoint,
		Resource:      c.Resource,
		AccessToken:   c.AccessToken,
		RefreshToken:  c.RefreshToken,
		Expiry:        c.Expiry.UTC(),
	})
	if err != nil {
		// Strings and a time always encode.
		panic(fmt.Sprintf("encoding a credential: %v", err))
	}
	return string(b)
}

// ErrNotOAuth is returned by [Decode] for a shared token an earlier version
// stored, which the server no longer takes (#338).
var ErrNotOAuth = errors.New("not an OAuth credential")

// Decode reads a stored credential, which is a trust boundary: the store may
// have been edited. It returns [ErrNotOAuth] for a shared token, which is
// never JSON.
func Decode(s string) (Credential, error) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "{") {
		return Credential{}, ErrNotOAuth
	}
	var v stored
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return Credential{}, fmt.Errorf("the stored credential isn't valid JSON: %w", err)
	}
	if v.Type != credentialType {
		return Credential{}, fmt.Errorf("the stored credential is of type %q, not %q", v.Type, credentialType)
	}
	switch {
	case v.ClientID == "" || v.Resource == "":
		return Credential{}, errors.New("the stored credential has no client ID or resource")
	case checkEndpoint(v.TokenEndpoint) != nil:
		return Credential{}, fmt.Errorf("the stored credential's token endpoint: %w", checkEndpoint(v.TokenEndpoint))
	case !validToken(v.AccessToken) || !validToken(v.RefreshToken):
		return Credential{}, errors.New("the stored credential's tokens aren't valid")
	case v.Expiry.IsZero():
		return Credential{}, errors.New("the stored credential doesn't say when its access token expires")
	}
	return Credential{
		ClientID:      v.ClientID,
		TokenEndpoint: v.TokenEndpoint,
		Resource:      v.Resource,
		AccessToken:   v.AccessToken,
		RefreshToken:  v.RefreshToken,
		Expiry:        v.Expiry,
	}, nil
}
