// Package credentials encrypts the Xiaomi passToken and user ID before they are
// stored in SQLite.
package credentials

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
)

const additionalData = "miheatermonitor-xiaomi-credentials-v1"

// Credentials is the short-lived end-user input stored by the settings page.
type Credentials struct {
	PassToken string `json:"pass_token"`
	UserID    string `json:"user_id"`
}

// Cipher performs AES-256-GCM credential encryption.
type Cipher struct {
	aead cipher.AEAD
}

// NewCipher accepts a base64-encoded 32-byte key.
func NewCipher(encodedKey string) (*Cipher, error) {
	key, err := base64.StdEncoding.DecodeString(encodedKey)
	if err != nil {
		return nil, fmt.Errorf("DB_ENCRYPTION_KEY must be base64: %w", err)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("DB_ENCRYPTION_KEY must decode to 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Cipher{aead: aead}, nil
}

// Encrypt serializes and seals credentials with a random nonce.
func (c *Cipher) Encrypt(creds Credentials) ([]byte, error) {
	plain, err := json.Marshal(creds)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return c.aead.Seal(nonce, nonce, plain, []byte(additionalData)), nil
}

// Decrypt opens and decodes a credential blob.
func (c *Cipher) Decrypt(blob []byte) (Credentials, error) {
	nonceSize := c.aead.NonceSize()
	if len(blob) < nonceSize {
		return Credentials{}, fmt.Errorf("credential blob is too short")
	}
	plain, err := c.aead.Open(nil, blob[:nonceSize], blob[nonceSize:], []byte(additionalData))
	if err != nil {
		return Credentials{}, fmt.Errorf("decrypt credentials: %w", err)
	}
	var creds Credentials
	if err := json.Unmarshal(plain, &creds); err != nil {
		return Credentials{}, fmt.Errorf("decode credentials: %w", err)
	}
	return creds, nil
}
