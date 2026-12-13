package secret

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestRoundTripPassphrase(t *testing.T) {
	box, err := NewBox("correct horse battery staple")
	if err != nil || box == nil {
		t.Fatalf("NewBox: %v", err)
	}
	enc, err := box.Encrypt("gaode-key-123")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(enc, "gaode-key-123") {
		t.Fatal("ciphertext leaks plaintext")
	}
	dec, err := box.Decrypt(enc)
	if err != nil || dec != "gaode-key-123" {
		t.Fatalf("Decrypt = %q, %v", dec, err)
	}
	// Nonce randomness: same plaintext encrypts differently.
	enc2, _ := box.Encrypt("gaode-key-123")
	if enc == enc2 {
		t.Fatal("ciphertexts identical, nonce not random")
	}
}

func TestBase64KeyAndWrongKey(t *testing.T) {
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = byte(i)
	}
	box, err := NewBox(base64.StdEncoding.EncodeToString(raw))
	if err != nil {
		t.Fatal(err)
	}
	enc, err := box.Encrypt("secret")
	if err != nil {
		t.Fatal(err)
	}
	other, _ := NewBox("different passphrase")
	if _, err := other.Decrypt(enc); err == nil {
		t.Fatal("decrypt with wrong key should fail")
	}
}

func TestEmptyKeyDisabled(t *testing.T) {
	box, err := NewBox("  ")
	if err != nil || box != nil {
		t.Fatalf("empty key should give nil box, got %v %v", box, err)
	}
	var nilBox *Box
	if _, err := nilBox.Encrypt("x"); err == nil {
		t.Fatal("nil box encrypt should fail")
	}
}
