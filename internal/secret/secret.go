// Package secret handles AES-256-GCM encryption of third-party credentials
// stored in SQLite. The master key comes from LEOPANEL_MASTER_KEY and is
// never persisted; losing it means stored credentials must be re-entered.
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// Box encrypts/decrypts short credential strings. A nil *Box means no
// master key was configured and credential storage is disabled.
type Box struct {
	gcm cipher.AEAD
}

// NewBox derives a 32-byte key from the env value: a base64-encoded
// 32-byte key is used as-is, anything else is treated as a passphrase
// and hashed with SHA-256. Empty input returns (nil, nil).
func NewBox(envValue string) (*Box, error) {
	v := strings.TrimSpace(envValue)
	if v == "" {
		return nil, nil
	}
	var key []byte
	if raw, err := base64.StdEncoding.DecodeString(v); err == nil && len(raw) == 32 {
		key = raw
	} else if raw, err := base64.RawStdEncoding.DecodeString(v); err == nil && len(raw) == 32 {
		key = raw
	} else {
		sum := sha256.Sum256([]byte(v))
		key = sum[:]
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{gcm: gcm}, nil
}

// Encrypt returns base64(nonce || ciphertext).
func (b *Box) Encrypt(plaintext string) (string, error) {
	if b == nil {
		return "", errors.New("master key not set")
	}
	nonce := make([]byte, b.gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := b.gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// Decrypt reverses Encrypt. It fails if the master key changed.
func (b *Box) Decrypt(encoded string) (string, error) {
	if b == nil {
		return "", errors.New("master key not set")
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("decode credential: %w", err)
	}
	ns := b.gcm.NonceSize()
	if len(raw) < ns {
		return "", errors.New("credential ciphertext too short")
	}
	plain, err := b.gcm.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return "", fmt.Errorf("decrypt credential (master key changed?): %w", err)
	}
	return string(plain), nil
}
