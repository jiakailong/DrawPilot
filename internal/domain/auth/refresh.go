package auth

import (
	"crypto/sha256"
	"encoding/hex"
)

// HashRefreshToken is the only refresh-token representation that may be
// persisted. It deliberately returns a fixed-length string suitable for a
// unique database index.
func HashRefreshToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}
