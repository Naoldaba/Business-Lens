// Package secrets provides envelope encryption for data-source credentials so
// they are never stored in clear text (docs/implementation_plan.md Phase 2;
// spec §4, §10, "Secrets").
//
// Envelope scheme: each secret is encrypted under a freshly generated 256-bit
// data-encryption key (DEK); the DEK is itself encrypted under the service's
// master key-encryption key (KEK). Only the two ciphertexts and their nonces
// are persisted — the plaintext DEK exists only in memory during a call. This
// is the shape a KMS-backed deployment expects: swap the local KEK wrap/unwrap
// for a KMS call without changing the stored format. Both layers use
// AES-256-GCM (authenticated encryption) from the standard library, so no new
// dependency is pulled in.
//
// Serialized blob layout (all lengths fixed except the trailing ciphertext):
//
//	version(1) | kekNonce(12) | wrappedDEK(32+16) | dekNonce(12) | ciphertext(…)
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
)

const (
	// KeySize is the required length of the master key and of each DEK.
	KeySize = 32 // AES-256
	// nonceSize is the GCM standard nonce length.
	nonceSize = 12
	// wrappedDEKSize is a 32-byte DEK plus GCM's 16-byte auth tag.
	wrappedDEKSize = KeySize + 16
	version        = 1
)

// ErrNotConfigured is returned by operations on a nil/zero Cipher, so callers
// can surface a clear "encryption not configured" error rather than panic.
var ErrNotConfigured = errors.New("secrets: encryption key not configured")

// Cipher wraps secrets under a master key (the KEK).
type Cipher struct {
	kek cipher.AEAD
}

// NewCipher builds a Cipher from a 32-byte master key.
func NewCipher(masterKey []byte) (*Cipher, error) {
	if len(masterKey) != KeySize {
		return nil, fmt.Errorf("secrets: master key must be %d bytes, got %d", KeySize, len(masterKey))
	}
	block, err := aes.NewCipher(masterKey)
	if err != nil {
		return nil, fmt.Errorf("secrets: new cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("secrets: new gcm: %w", err)
	}
	return &Cipher{kek: gcm}, nil
}

// DecodeKey parses a base64-encoded (standard or URL, with or without padding)
// 32-byte master key.
func DecodeKey(encoded string) ([]byte, error) {
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding, base64.RawStdEncoding,
		base64.URLEncoding, base64.RawURLEncoding,
	} {
		if b, err := enc.DecodeString(encoded); err == nil && len(b) == KeySize {
			return b, nil
		}
	}
	return nil, fmt.Errorf("secrets: key must be base64 of exactly %d bytes", KeySize)
}

// Encrypt envelope-encrypts plaintext and returns the serialized blob.
func (c *Cipher) Encrypt(plaintext []byte) ([]byte, error) {
	if c == nil || c.kek == nil {
		return nil, ErrNotConfigured
	}

	// Fresh DEK for this secret.
	dek := make([]byte, KeySize)
	if _, err := io.ReadFull(rand.Reader, dek); err != nil {
		return nil, fmt.Errorf("secrets: generate dek: %w", err)
	}
	dekBlock, err := aes.NewCipher(dek)
	if err != nil {
		return nil, fmt.Errorf("secrets: dek cipher: %w", err)
	}
	dekGCM, err := cipher.NewGCM(dekBlock)
	if err != nil {
		return nil, fmt.Errorf("secrets: dek gcm: %w", err)
	}

	dekNonce := make([]byte, nonceSize)
	if _, err := io.ReadFull(rand.Reader, dekNonce); err != nil {
		return nil, fmt.Errorf("secrets: dek nonce: %w", err)
	}
	ciphertext := dekGCM.Seal(nil, dekNonce, plaintext, nil)

	// Wrap the DEK under the KEK.
	kekNonce := make([]byte, nonceSize)
	if _, err := io.ReadFull(rand.Reader, kekNonce); err != nil {
		return nil, fmt.Errorf("secrets: kek nonce: %w", err)
	}
	wrappedDEK := c.kek.Seal(nil, kekNonce, dek, nil)

	blob := make([]byte, 0, 1+nonceSize+len(wrappedDEK)+nonceSize+len(ciphertext))
	blob = append(blob, version)
	blob = append(blob, kekNonce...)
	blob = append(blob, wrappedDEK...)
	blob = append(blob, dekNonce...)
	blob = append(blob, ciphertext...)
	return blob, nil
}

// Decrypt reverses Encrypt.
func (c *Cipher) Decrypt(blob []byte) ([]byte, error) {
	if c == nil || c.kek == nil {
		return nil, ErrNotConfigured
	}
	const headerMin = 1 + nonceSize + wrappedDEKSize + nonceSize
	if len(blob) < headerMin {
		return nil, errors.New("secrets: ciphertext too short")
	}
	if blob[0] != version {
		return nil, fmt.Errorf("secrets: unsupported blob version %d", blob[0])
	}

	off := 1
	kekNonce := blob[off : off+nonceSize]
	off += nonceSize
	wrappedDEK := blob[off : off+wrappedDEKSize]
	off += wrappedDEKSize
	dekNonce := blob[off : off+nonceSize]
	off += nonceSize
	ciphertext := blob[off:]

	dek, err := c.kek.Open(nil, kekNonce, wrappedDEK, nil)
	if err != nil {
		return nil, fmt.Errorf("secrets: unwrap dek: %w", err)
	}
	dekBlock, err := aes.NewCipher(dek)
	if err != nil {
		return nil, fmt.Errorf("secrets: dek cipher: %w", err)
	}
	dekGCM, err := cipher.NewGCM(dekBlock)
	if err != nil {
		return nil, fmt.Errorf("secrets: dek gcm: %w", err)
	}
	plaintext, err := dekGCM.Open(nil, dekNonce, ciphertext, nil)
	if err != nil {
		return nil, fmt.Errorf("secrets: decrypt: %w", err)
	}
	return plaintext, nil
}
