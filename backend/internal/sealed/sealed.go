// Package sealed encrypts small secrets (Google refresh and access tokens) before they reach
// the database: AES-256-GCM with a random nonce, under the key in KERDOS_TOKEN_KEY.
//
// The additional data ties a sealed value to where it belongs (for example the user id), so a
// value copied into another row does not open.
package sealed

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
)

// Version is stored next to each sealed value (google_tokens.key_version), so the key can be
// rotated later without guessing which key sealed which row.
const Version = 1

var ErrOpen = errors.New("sealed: value does not open with this key")

type Box struct{ aead cipher.AEAD }

// New takes the key as base64 (standard or URL alphabet, padding optional); it must decode to
// exactly 32 bytes. Generate one with: openssl rand -base64 32
func New(key string) (*Box, error) {
	key = strings.TrimSpace(key)
	var raw []byte
	var err error
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if raw, err = enc.DecodeString(key); err == nil {
			break
		}
	}
	if err != nil || len(raw) != 32 {
		return nil, errors.New("KERDOS_TOKEN_KEY must be 32 random bytes in base64 (openssl rand -base64 32)")
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// Seal returns nonce || ciphertext.
func (b *Box) Seal(plain, ad []byte) ([]byte, error) {
	nonce := make([]byte, b.aead.NonceSize(), b.aead.NonceSize()+len(plain)+b.aead.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return b.aead.Seal(nonce, nonce, plain, ad), nil
}

func (b *Box) Open(sealed, ad []byte) ([]byte, error) {
	n := b.aead.NonceSize()
	if len(sealed) < n+b.aead.Overhead() {
		return nil, ErrOpen
	}
	plain, err := b.aead.Open(nil, sealed[:n], sealed[n:], ad)
	if err != nil {
		return nil, ErrOpen
	}
	return plain, nil
}
