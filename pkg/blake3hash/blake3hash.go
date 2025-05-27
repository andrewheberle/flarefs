package blake3hash

import (
	"encoding/hex"

	"github.com/zeebo/blake3"
)

// Hasher implements the Hasher interface using BLAKE3.
type Hasher struct{}

// Hash computes the BLAKE3 hash of the provided data and returns its hex string representation.
func (b *Hasher) Hash(data []byte) string {
	hash := blake3.Sum256(data)
	return hex.EncodeToString(hash[:])
}
