// Package auth holds credential primitives for the Go backend: password
// hashing and opaque session tokens. Higher-level sign-up / login flows live
// in the server package; the store package persists the results.
package auth

import (
	"errors"
	"fmt"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

// MinPasswordLength is the minimum acceptable password length. Kept modest for
// usability; strength policy can tighten later without touching storage.
const MinPasswordLength = 8

// maxPasswordLength guards bcrypt's 72-byte input limit: inputs longer than
// this are rejected rather than silently truncated (which would make the
// trailing characters meaningless to verification).
const maxPasswordLength = 72

// ErrPasswordTooShort / ErrPasswordTooLong describe policy violations.
var (
	ErrPasswordTooShort = fmt.Errorf("password must be at least %d characters", MinPasswordLength)
	ErrPasswordTooLong  = fmt.Errorf("password must be at most %d bytes", maxPasswordLength)
)

// HashPassword validates and hashes a plaintext password with bcrypt.
func HashPassword(plaintext string) (string, error) {
	if utf8.RuneCountInString(plaintext) < MinPasswordLength {
		return "", ErrPasswordTooShort
	}
	if len(plaintext) > maxPasswordLength {
		return "", ErrPasswordTooLong
	}
	h, err := bcrypt.GenerateFromPassword([]byte(plaintext), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("auth: hash password: %w", err)
	}
	return string(h), nil
}

// VerifyPassword reports whether plaintext matches a stored bcrypt hash. It
// returns false for a mismatch and an error only for a malformed hash, so
// callers can distinguish "wrong password" from "corrupt record".
func VerifyPassword(hash, plaintext string) (bool, error) {
	err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(plaintext))
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, bcrypt.ErrMismatchedHashAndPassword):
		return false, nil
	default:
		return false, fmt.Errorf("auth: verify password: %w", err)
	}
}
