package service

import (
	"crypto/rand"
	"encoding/hex"
)

// newID returns a random 16-byte hex identifier.
func newID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "id-00000000000000000000000000000000"
	}
	return hex.EncodeToString(b)
}
