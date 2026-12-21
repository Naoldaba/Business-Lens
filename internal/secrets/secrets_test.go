package secrets

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"testing"
)

func newTestCipher(t *testing.T) *Cipher {
	t.Helper()
	key := make([]byte, KeySize)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("rand: %v", err)
	}
	c, err := NewCipher(key)
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	return c
}

func TestEncryptDecryptRoundTrip(t *testing.T) {
	c := newTestCipher(t)
	plaintext := []byte(`{"password":"super-secret-🔒"}`)

	blob, err := c.Encrypt(plaintext)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if bytes.Contains(blob, []byte("super-secret")) {
		t.Fatal("ciphertext leaks plaintext")
	}
	got, err := c.Decrypt(blob)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if !bytes.Equal(got, plaintext) {
		t.Fatalf("round-trip mismatch: got %q want %q", got, plaintext)
	}
}

func TestEncryptIsNondeterministic(t *testing.T) {
	c := newTestCipher(t)
	a, _ := c.Encrypt([]byte("same"))
	b, _ := c.Encrypt([]byte("same"))
	if bytes.Equal(a, b) {
		t.Fatal("two encryptions of the same plaintext are identical (nonce reuse?)")
	}
}

func TestDecryptRejectsTamperedBlob(t *testing.T) {
	c := newTestCipher(t)
	blob, _ := c.Encrypt([]byte("data"))
	blob[len(blob)-1] ^= 0xff // flip a ciphertext bit
	if _, err := c.Decrypt(blob); err == nil {
		t.Fatal("tampered ciphertext decrypted without error")
	}
}

func TestDecryptWithWrongKeyFails(t *testing.T) {
	c1 := newTestCipher(t)
	c2 := newTestCipher(t)
	blob, _ := c1.Encrypt([]byte("data"))
	if _, err := c2.Decrypt(blob); err == nil {
		t.Fatal("decryption under the wrong master key succeeded")
	}
}

func TestNewCipherRejectsBadKeyLength(t *testing.T) {
	if _, err := NewCipher([]byte("short")); err == nil {
		t.Fatal("expected error for short key")
	}
}

func TestNilCipherNotConfigured(t *testing.T) {
	var c *Cipher
	if _, err := c.Encrypt([]byte("x")); err != ErrNotConfigured {
		t.Fatalf("Encrypt on nil cipher: got %v want ErrNotConfigured", err)
	}
	if _, err := c.Decrypt([]byte("x")); err != ErrNotConfigured {
		t.Fatalf("Decrypt on nil cipher: got %v want ErrNotConfigured", err)
	}
}

func TestDecodeKey(t *testing.T) {
	raw := make([]byte, KeySize)
	rand.Read(raw)
	encoded := base64.StdEncoding.EncodeToString(raw)
	got, err := DecodeKey(encoded)
	if err != nil {
		t.Fatalf("DecodeKey: %v", err)
	}
	if !bytes.Equal(got, raw) {
		t.Fatal("decoded key mismatch")
	}
	if _, err := DecodeKey("not-32-bytes"); err == nil {
		t.Fatal("expected error for wrong-length key")
	}
}
