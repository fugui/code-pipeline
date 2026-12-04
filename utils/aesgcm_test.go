package utils

import (
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"
)

func testKey(t *testing.T) string {
	t.Helper()
	raw := make([]byte, AESGCMKeySize)
	if _, err := rand.Read(raw); err != nil {
		t.Fatalf("rand: %v", err)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

func TestEncryptDecryptAESGCMRoundTrip(t *testing.T) {
	key := testKey(t)
	cases := []string{"", "short", "access-token-with-中文-✓", strings.Repeat("x", 4096)}
	for i, plain := range cases {
		enc, err := EncryptAESGCM(plain, key)
		if err != nil {
			t.Fatalf("case %d encrypt: %v", i, err)
		}
		if strings.Contains(enc, plain) && plain != "" {
			t.Fatalf("case %d: ciphertext must not contain plaintext", i)
		}
		got, err := DecryptAESGCM(enc, key)
		if err != nil {
			t.Fatalf("case %d decrypt: %v", i, err)
		}
		if got != plain {
			t.Fatalf("case %d round trip mismatch: got %q want %q", i, got, plain)
		}
	}
}

func TestDecryptAESGCMWithWrongKeyFails(t *testing.T) {
	enc, err := EncryptAESGCM("secret", testKey(t))
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if _, err := DecryptAESGCM(enc, testKey(t)); err == nil {
		t.Fatal("expected error decrypting with a different key")
	}
}

func TestAESGCMBadKeyRejected(t *testing.T) {
	short := base64.StdEncoding.EncodeToString([]byte("too-short"))
	if _, err := EncryptAESGCM("x", short); err == nil {
		t.Fatal("expected error for short key")
	}
	if _, err := EncryptAESGCM("x", "not-base64!!!"); err == nil {
		t.Fatal("expected error for non-base64 key")
	}
}

func TestTamperedCiphertextFails(t *testing.T) {
	key := testKey(t)
	enc, err := EncryptAESGCM("secret-value", key)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	raw, _ := base64.StdEncoding.DecodeString(enc)
	raw[len(raw)-1] ^= 0xFF
	if _, err := DecryptAESGCM(base64.StdEncoding.EncodeToString(raw), key); err == nil {
		t.Fatal("expected error for tampered ciphertext")
	}
}

func TestMaskToken(t *testing.T) {
	if got := MaskToken("abcd1234efgh5678"); got != "abcd***5678" {
		t.Fatalf("unexpected mask: %q", got)
	}
	if got := MaskToken("short"); got != "***" {
		t.Fatalf("unexpected mask for short token: %q", got)
	}
	if got := MaskToken("  "); got != "" {
		t.Fatalf("unexpected mask for empty token: %q", got)
	}
}
