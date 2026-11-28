package seal

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

func key(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }

func TestEncryptThenDecryptReturnsTheValue(t *testing.T) {
	sealed, err := Encrypt(key(1), "client-secret-value")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("client-secret-value")) {
		t.Fatal("the encrypted value contains the original in plain text")
	}
	got, err := Decrypt(key(1), sealed)
	if err != nil || got != "client-secret-value" {
		t.Fatalf("decrypt: %q, %v", got, err)
	}
}

func TestEncryptingTheSameValueTwiceLooksDifferent(t *testing.T) {
	a, _ := Encrypt(key(1), "same")
	b, _ := Encrypt(key(1), "same")
	if bytes.Equal(a, b) {
		t.Error("two encryptions of one value are identical: the nonce is not random")
	}
}

func TestDecryptRefusesTheWrongKeyAndTamperedData(t *testing.T) {
	sealed, _ := Encrypt(key(1), "value")
	if _, err := Decrypt(key(2), sealed); err == nil {
		t.Error("a different key decrypted it")
	}
	sealed[len(sealed)-1] ^= 0xff
	if _, err := Decrypt(key(1), sealed); err == nil {
		t.Error("tampered data was accepted")
	}
	if _, err := Decrypt(key(1), []byte("short")); err == nil {
		t.Error("truncated data was accepted")
	}
}

func TestParseKeyWantsThirtyTwoBytesOfBase64(t *testing.T) {
	if k, err := ParseKey(base64.StdEncoding.EncodeToString(key(7))); err != nil || len(k) != 32 {
		t.Fatalf("a valid key: %v", err)
	}
	for _, bad := range []string{"", "not base64!!", base64.StdEncoding.EncodeToString([]byte("too short"))} {
		if _, err := ParseKey(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if _, err := Encrypt([]byte("short"), "x"); err == nil || !strings.Contains(err.Error(), "32") {
		t.Errorf("encrypting with a short key: %v", err)
	}
}
