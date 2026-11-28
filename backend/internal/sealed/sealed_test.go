package sealed

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"testing"
)

func newKey(t *testing.T) string {
	t.Helper()
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(k)
}

func TestSealOpen(t *testing.T) {
	b, err := New(newKey(t))
	if err != nil {
		t.Fatal(err)
	}
	secret := []byte("1//refresh-token-value")
	s1, err := b.Seal(secret, []byte("user-a"))
	if err != nil {
		t.Fatal(err)
	}
	s2, _ := b.Seal(secret, []byte("user-a"))
	if bytes.Equal(s1, s2) {
		t.Error("two seals of the same value are identical: the nonce is not random")
	}
	if bytes.Contains(s1, secret) {
		t.Error("the sealed value contains the plaintext")
	}
	got, err := b.Open(s1, []byte("user-a"))
	if err != nil || !bytes.Equal(got, secret) {
		t.Fatalf("open: %q, %v", got, err)
	}
	if _, err := b.Open(s1, []byte("user-b")); err != ErrOpen {
		t.Errorf("opened with another user's additional data: %v", err)
	}
	other, _ := New(newKey(t))
	if _, err := other.Open(s1, []byte("user-a")); err != ErrOpen {
		t.Errorf("opened with another key: %v", err)
	}
	if _, err := b.Open([]byte("short"), nil); err != ErrOpen {
		t.Errorf("short input: %v", err)
	}
	tampered := append([]byte{}, s1...)
	tampered[len(tampered)-1] ^= 1
	if _, err := b.Open(tampered, []byte("user-a")); err != ErrOpen {
		t.Errorf("tampered input: %v", err)
	}
}

func TestNewKey(t *testing.T) {
	for _, bad := range []string{"", "not base64!", base64.StdEncoding.EncodeToString(make([]byte, 16))} {
		if _, err := New(bad); err == nil {
			t.Errorf("New(%q) accepted a bad key", bad)
		}
	}
	raw := make([]byte, 32)
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawURLEncoding} {
		if _, err := New(" " + enc.EncodeToString(raw) + "\n"); err != nil {
			t.Errorf("good key rejected: %v", err)
		}
	}
}
