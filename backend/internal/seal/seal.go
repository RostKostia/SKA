// Package seal keeps credentials encrypted at rest. A value is encrypted with AES-256-GCM under a key
// from the environment, so the database only ever holds ciphertext.
package seal

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
)

const keyLen = 32

// ParseKey reads a base64 encoded 32 byte key, as KERDOS_SECRET_KEY holds it.
// Make one with: openssl rand -base64 32
func ParseKey(b64 string) ([]byte, error) {
	if b64 == "" {
		return nil, errors.New("no key")
	}
	key, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, fmt.Errorf("the key is not base64: %w", err)
	}
	if len(key) != keyLen {
		return nil, fmt.Errorf("the key must be %d bytes, got %d", keyLen, len(key))
	}
	return key, nil
}

func gcm(key []byte) (cipher.AEAD, error) {
	if len(key) != keyLen {
		return nil, fmt.Errorf("the key must be %d bytes, got %d", keyLen, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Encrypt seals plaintext. The result is the random nonce followed by the ciphertext.
func Encrypt(key []byte, plaintext string) ([]byte, error) {
	aead, err := gcm(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return aead.Seal(nonce, nonce, []byte(plaintext), nil), nil
}

// Decrypt opens what Encrypt made. It fails for the wrong key or any change to the data.
func Decrypt(key, sealed []byte) (string, error) {
	aead, err := gcm(key)
	if err != nil {
		return "", err
	}
	if len(sealed) < aead.NonceSize()+aead.Overhead() {
		return "", errors.New("the encrypted value is too short")
	}
	plain, err := aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], nil)
	if err != nil {
		return "", errors.New("the encrypted value could not be opened")
	}
	return string(plain), nil
}
