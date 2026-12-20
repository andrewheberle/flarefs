package backup

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"google.golang.org/protobuf/proto"
)

// How the server wraps a Volume's key and seals what it protects (ADR
// 0023): server/src/volume/keys.ts and cipher.ts. The tests of both open
// the same vectors, as a Backup has to open for as long as it's kept.
const (
	keyLength = 32
	// sealedFormat is the first byte of everything sealed with the Volume's
	// key. A 12-byte nonce follows, then the ciphertext and tag.
	sealedFormat = 1
	// sealOverhead is how much longer that is than its content.
	sealOverhead = 1 + 12 + 16

	masterIDInfo = "flarefs master key id v1"
	// wrapInfo, with the Volume key's ID after it, is bound to its wrapping.
	wrapInfo = "flarefs volume key "
	// wrappedLength is the wrapping's: a 12-byte nonce, the key and a 16-byte
	// tag.
	wrappedLength = 12 + keyLength + 16

	// HKDF's info for each key made from the Volume's. A chunk's has its
	// SHA-256 after it.
	chunkNameInfo  = "flarefs chunk name v1"
	chunkKeyInfo   = "flarefs chunk key v1"
	recordNameInfo = "flarefs export name v1"
	recordKeyInfo  = "flarefs export key v1"
)

// errSealed is something that the Volume's key doesn't open.
var errSealed = errors.New("the Volume's key doesn't open it: it's damaged")

// MasterKey is a master key, which wraps each Volume's key (ADR 0023).
type MasterKey struct {
	id string
	// key is a pointer because fmt prints a nested one as an address, so a
	// struct holding a MasterKey doesn't show it either.
	key *[keyLength]byte
}

// ParseMasterKey reads a master key as `openssl rand -base64 32` prints it.
// Like the server, it doesn't need the padding. Its error never quotes the
// key.
func ParseMasterKey(text string) (MasterKey, error) {
	key, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(text, "="))
	if err != nil || len(key) != keyLength {
		return MasterKey{}, fmt.Errorf("a master key is %d random bytes in base64, which is 44 characters", keyLength)
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(masterIDInfo))
	return MasterKey{id: hex.EncodeToString(mac.Sum(nil)[:8]), key: (*[keyLength]byte)(key)}, nil
}

// ID tells the master key from another without revealing it, as the server
// names it.
func (k MasterKey) ID() string { return k.id }

// String names the key by its ID.
func (k MasterKey) String() string { return "master key " + k.id }

// unwrap returns the cipher for the Volume's key that k wraps.
func (k MasterKey) unwrap(w wrappedKey) (*volumeCipher, error) {
	aead, err := newAEAD(k.key[:])
	if err != nil {
		return nil, err
	}
	if len(w.Wrapped) < aead.NonceSize() {
		return nil, errors.New("the Volume's wrapped key is damaged: it's cut short")
	}
	key, err := aead.Open(nil, w.Wrapped[:aead.NonceSize()], w.Wrapped[aead.NonceSize():], []byte(wrapInfo+w.KeyID))
	if err != nil {
		return nil, errors.New("the master key doesn't open the Volume's wrapped key, though it has the right ID: the wrapped key is damaged")
	}
	return newVolumeCipher(key)
}

// volumeCipher names and opens what's sealed with one Volume's key.
type volumeCipher struct {
	key []byte
	// chunkNames and recordNames are the HMAC keys that name each.
	chunkNames, recordNames []byte
	records                 cipher.AEAD
}

func newVolumeCipher(key []byte) (*volumeCipher, error) {
	if len(key) != keyLength {
		return nil, fmt.Errorf("a Volume's key is %d bytes, not %d", keyLength, len(key))
	}
	c := &volumeCipher{key: key}
	var err error
	if c.chunkNames, err = c.derive(chunkNameInfo); err != nil {
		return nil, err
	}
	if c.recordNames, err = c.derive(recordNameInfo); err != nil {
		return nil, err
	}
	recordKey, err := c.derive(recordKeyInfo)
	if err != nil {
		return nil, err
	}
	if c.records, err = newAEAD(recordKey); err != nil {
		return nil, err
	}
	return c, nil
}

// derive makes a key from the Volume's. It has no salt, as the Volume's key
// is random already.
func (c *volumeCipher) derive(info string) ([]byte, error) {
	key, err := hkdf.Key(sha256.New, c.key, nil, info, keyLength)
	if err != nil {
		return nil, fmt.Errorf("deriving a key: %w", err)
	}
	return key, nil
}

func newAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("making a cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("making a cipher: %w", err)
	}
	return aead, nil
}

// chunkName returns the keyed name of the chunk with this SHA-256.
func (c *volumeCipher) chunkName(sum [sha256.Size]byte) chunkName {
	mac := hmac.New(sha256.New, c.chunkNames)
	mac.Write(sum[:])
	return chunkName(mac.Sum(nil))
}

// openChunk opens the sealed chunk whose content has this SHA-256.
func (c *volumeCipher) openChunk(sum [sha256.Size]byte, sealed []byte) ([]byte, error) {
	key, err := c.derive(chunkKeyInfo + string(sum[:]))
	if err != nil {
		return nil, err
	}
	aead, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	content, err := openSealed(aead, sum[:], sealed)
	if err != nil {
		return nil, err
	}
	if sha256.Sum256(content) != sum {
		return nil, errors.New("its content isn't what its name says")
	}
	return content, nil
}

// recordKey returns the key of the record with this label, as the server's
// export.ts labels them.
func (c *volumeCipher) recordKey(label string) recordKey {
	mac := hmac.New(sha256.New, c.recordNames)
	mac.Write([]byte(label))
	return recordKey(mac.Sum(nil)[:len(recordKey{})])
}

// openRecord opens what a record holds.
func (c *volumeCipher) openRecord(key recordKey, sealed []byte) (*flarefsv1.ExportedRecord, error) {
	b, err := openSealed(c.records, key[:], sealed)
	if err != nil {
		return nil, err
	}
	m := &flarefsv1.ExportedRecord{}
	if err := proto.Unmarshal(b, m); err != nil {
		return nil, fmt.Errorf("decoding a record: %w", err)
	}
	return m, nil
}

// openSealed opens what was sealed with aead and bound to aad.
func openSealed(aead cipher.AEAD, aad, sealed []byte) ([]byte, error) {
	if len(sealed) < 1+aead.NonceSize() || sealed[0] != sealedFormat {
		return nil, errSealed
	}
	nonce, ciphertext := sealed[1:1+aead.NonceSize()], sealed[1+aead.NonceSize():]
	b, err := aead.Open(nil, nonce, ciphertext, slices.Clip(aad))
	if err != nil {
		return nil, errSealed
	}
	return b, nil
}
