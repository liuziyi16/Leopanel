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
	"log"
	"strings"

	"golang.org/x/crypto/scrypt"
)

// Box encrypts/decrypts short credential strings. A nil *Box means no
// master key was configured and credential storage is disabled.
//
// Key derivation is versioned so existing installs keep working:
//   - A base64-encoded 32-byte key is used as-is; ciphertexts keep the
//     original unprefixed base64(nonce || ciphertext) format.
//   - Any other value is a passphrase. New ciphertexts carry a "v2:"
//     prefix and use a scrypt-derived key. Unprefixed ciphertexts from
//     before this change (key = SHA-256(passphrase), no KDF) still
//     decrypt via the legacy key, and are transparently re-encrypted
//     in v2 form the next time that credential is saved.
type Box struct {
	gcm        cipher.AEAD // current key (raw key, or scrypt-derived)
	legacyGCM  cipher.AEAD // passphrase boxes only: SHA-256(passphrase)
	passphrase bool
}

const v2Prefix = "v2:"

// scrypt parameters (OWASP-recommended interactive-login class). The
// salt is a fixed application context string: the passphrase lives in
// an env var with nowhere to persist a per-install salt, and derivation
// happens once at startup, so per-ciphertext salts would also force a
// scrypt run on every decrypt (weather config decrypts per request).
// A fixed salt still forces every passphrase guess through scrypt; it
// only loses cross-install precomputation resistance, which matters
// little for a single-user panel. Use a long passphrase regardless.
var scryptSalt = []byte("leopanel/master-key/v2")

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// NewBox builds a Box from the env value. Empty input returns (nil, nil).
func NewBox(envValue string) (*Box, error) {
	v := strings.TrimSpace(envValue)
	if v == "" {
		return nil, nil
	}
	if raw, err := base64.StdEncoding.DecodeString(v); err == nil && len(raw) == 32 {
		gcm, err := newGCM(raw)
		if err != nil {
			return nil, err
		}
		return &Box{gcm: gcm}, nil
	}
	if raw, err := base64.RawStdEncoding.DecodeString(v); err == nil && len(raw) == 32 {
		gcm, err := newGCM(raw)
		if err != nil {
			return nil, err
		}
		return &Box{gcm: gcm}, nil
	}
	// Passphrase path. Short passphrases are warned about, not rejected:
	// rejecting would lock existing installs out of their stored
	// credentials, and lengthening the passphrase changes the key.
	if len([]rune(v)) < 16 {
		log.Printf("警告: LEOPANEL_MASTER_KEY 口令少于 16 位，建议改用 base64 32 字节随机密钥或更长的口令（更换后已存凭据需重新填写）")
	}
	derived, err := scrypt.Key([]byte(v), scryptSalt, 32768, 8, 1, 32)
	if err != nil {
		return nil, fmt.Errorf("derive master key: %w", err)
	}
	gcm, err := newGCM(derived)
	if err != nil {
		return nil, err
	}
	legacySum := sha256.Sum256([]byte(v))
	legacyGCM, err := newGCM(legacySum[:])
	if err != nil {
		return nil, err
	}
	return &Box{gcm: gcm, legacyGCM: legacyGCM, passphrase: true}, nil
}

// Encrypt returns base64(nonce || ciphertext), prefixed "v2:" when the
// box is passphrase-derived. (Base64 never contains ':', so the prefix
// is unambiguous against legacy ciphertexts.)
func (b *Box) Encrypt(plaintext string) (string, error) {
	if b == nil {
		return "", errors.New("master key not set")
	}
	nonce := make([]byte, b.gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := b.gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	encoded := base64.StdEncoding.EncodeToString(sealed)
	if b.passphrase {
		encoded = v2Prefix + encoded
	}
	return encoded, nil
}

// Decrypt reverses Encrypt, including legacy unprefixed ciphertexts on
// passphrase boxes. It fails if the master key changed.
func (b *Box) Decrypt(encoded string) (string, error) {
	if b == nil {
		return "", errors.New("master key not set")
	}
	gcm := b.gcm
	if strings.HasPrefix(encoded, v2Prefix) {
		if !b.passphrase {
			return "", errors.New("decrypt credential (master key changed?): v2 ciphertext with raw key")
		}
		encoded = strings.TrimPrefix(encoded, v2Prefix)
	} else if b.passphrase {
		// Unprefixed on a passphrase box = pre-v2 SHA-256 derivation.
		gcm = b.legacyGCM
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("decode credential: %w", err)
	}
	ns := gcm.NonceSize()
	if len(raw) < ns {
		return "", errors.New("credential ciphertext too short")
	}
	plain, err := gcm.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return "", fmt.Errorf("decrypt credential (master key changed?): %w", err)
	}
	return string(plain), nil
}
