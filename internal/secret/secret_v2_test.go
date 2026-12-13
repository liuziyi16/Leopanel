package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"testing"
)

// legacyEncrypt reproduces the pre-v2 passphrase format:
// key = SHA-256(passphrase), base64(nonce || ciphertext), no prefix.
func legacyEncrypt(t *testing.T, passphrase, plaintext string) string {
	t.Helper()
	sum := sha256.Sum256([]byte(passphrase))
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, []byte(plaintext), nil))
}

func TestPassphraseV2WithLegacyFallback(t *testing.T) {
	const passphrase = "correct horse battery staple"
	box, err := NewBox(passphrase)
	if err != nil || box == nil {
		t.Fatalf("NewBox: %v", err)
	}

	// Existing credentials encrypted with the legacy SHA-256
	// derivation still decrypt after the upgrade.
	legacy := legacyEncrypt(t, passphrase, "gaode-key-123")
	if strings.HasPrefix(legacy, v2Prefix) {
		t.Fatal("legacy fixture unexpectedly prefixed")
	}
	if dec, err := box.Decrypt(legacy); err != nil || dec != "gaode-key-123" {
		t.Fatalf("legacy decrypt = %q, %v", dec, err)
	}

	// New encryptions are v2 (scrypt-derived) and round-trip.
	enc, err := box.Encrypt("gaode-key-123")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(enc, v2Prefix) {
		t.Fatalf("new ciphertext missing v2 prefix: %q", enc)
	}
	if dec, err := box.Decrypt(enc); err != nil || dec != "gaode-key-123" {
		t.Fatalf("v2 decrypt = %q, %v", dec, err)
	}
	// The v2 payload is NOT decryptable with the legacy SHA-256 key.
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(enc, v2Prefix))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(passphrase))
	block, _ := aes.NewCipher(sum[:])
	legacyGCM, _ := cipher.NewGCM(block)
	if _, err := legacyGCM.Open(nil, raw[:legacyGCM.NonceSize()], raw[legacyGCM.NonceSize():], nil); err == nil {
		t.Fatal("v2 ciphertext decrypts under legacy SHA-256 key")
	}

	// Wrong passphrase decrypts neither format.
	other, err := NewBox("a different long passphrase")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Decrypt(enc); err == nil {
		t.Fatal("v2 decrypt with wrong passphrase should fail")
	}
	if _, err := other.Decrypt(legacy); err == nil {
		t.Fatal("legacy decrypt with wrong passphrase should fail")
	}
}

func TestRawKeyFormatUnchanged(t *testing.T) {
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = byte(i + 1)
	}
	box, err := NewBox(base64.StdEncoding.EncodeToString(raw))
	if err != nil {
		t.Fatal(err)
	}
	enc, err := box.Encrypt("secret")
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(enc, v2Prefix) {
		t.Fatalf("raw-key ciphertext must keep legacy format: %q", enc)
	}
	if dec, err := box.Decrypt(enc); err != nil || dec != "secret" {
		t.Fatalf("raw-key decrypt = %q, %v", dec, err)
	}
	// A v2 passphrase ciphertext under a raw-key box fails cleanly.
	passBox, _ := NewBox("correct horse battery staple")
	v2enc, _ := passBox.Encrypt("secret")
	if _, err := box.Decrypt(v2enc); err == nil {
		t.Fatal("v2 ciphertext under raw key should fail")
	}
}
