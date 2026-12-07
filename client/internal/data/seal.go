package data

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
)

// KeyLength is the length of the cache key a Store is given, in bytes.
const KeyLength = 32

// sealOverhead is how much bigger a sealed chunk is than the chunk: its
// nonce and its GCM tag.
const sealOverhead = 12 + 16

// sealer seals cached chunks and names their files (ADR 0024), with keys
// derived from the Device's cache key for the Volume.
type sealer struct {
	aead cipher.AEAD
	// names is the HMAC key that names each chunk's file.
	names []byte
}

// newSealer derives a sealer's keys from a cache key.
func newSealer(cacheKey []byte) (*sealer, error) {
	if len(cacheKey) != KeyLength {
		return nil, fmt.Errorf("the cache key is %d bytes, not %d", len(cacheKey), KeyLength)
	}
	sealKey, err := hkdf.Key(sha256.New, cacheKey, nil, "flarefs chunk cache seal v1", 32)
	if err != nil {
		return nil, fmt.Errorf("deriving the chunk cache's key: %w", err)
	}
	names, err := hkdf.Key(sha256.New, cacheKey, nil, "flarefs chunk cache names v1", 32)
	if err != nil {
		return nil, fmt.Errorf("deriving the chunk cache's naming key: %w", err)
	}
	block, err := aes.NewCipher(sealKey)
	if err != nil {
		return nil, fmt.Errorf("making the chunk cache's cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("making the chunk cache's cipher: %w", err)
	}
	return &sealer{aead: aead, names: names}, nil
}

// name returns the name of the file a chunk is cached in: an HMAC of its
// hash, so the file doesn't say which chunk it holds.
func (k *sealer) name(hash [32]byte) [32]byte {
	m := hmac.New(sha256.New, k.names)
	m.Write(hash[:])
	var n [32]byte
	m.Sum(n[:0])
	return n
}

// seal returns the chunk sealed for the file named name: a random nonce,
// then the chunk encrypted and its tag. The name is authenticated, so a
// sealed chunk opens only under its own name.
func (k *sealer) seal(name [32]byte, chunk []byte) []byte {
	out := make([]byte, k.aead.NonceSize(), len(chunk)+sealOverhead)
	_, _ = rand.Read(out) // never fails
	return k.aead.Seal(out, out, chunk, name[:])
}

// errUnsealed is a cached file that doesn't open: damaged, or sealed under
// another key.
var errUnsealed = errors.New("the cached chunk doesn't open")

// open returns the chunk sealed in b, read from the file named name.
func (k *sealer) open(name [32]byte, b []byte) ([]byte, error) {
	n := k.aead.NonceSize()
	if len(b) < sealOverhead {
		return nil, errUnsealed
	}
	chunk, err := k.aead.Open(nil, b[:n], b[n:], name[:])
	if err != nil {
		return nil, errUnsealed
	}
	return chunk, nil
}
