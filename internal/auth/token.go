package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
)

// tokenBytes is the entropy of a session token before encoding (256 bits).
const tokenBytes = 32

// NewSessionToken returns a fresh opaque session token (URL-safe base64) and
// its SHA-256 hash (hex). Only the hash is ever stored; the plaintext token is
// returned to the client once, in a cookie. Hashing means a database leak does
// not expose usable session tokens.
func NewSessionToken() (token, hash string, err error) {
	b := make([]byte, tokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", "", fmt.Errorf("auth: read random bytes: %w", err)
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, HashToken(token), nil
}

// HashToken returns the hex-encoded SHA-256 of a token. A fast hash is correct
// here (unlike for passwords): the token already carries 256 bits of entropy,
// so it is not subject to dictionary attacks.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// ConstantTimeEqual compares two hex hashes without leaking timing. Lookups are
// by hashed token, so this is a secondary guard.
func ConstantTimeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
