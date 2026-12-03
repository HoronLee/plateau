package biz

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	identityconf "github.com/Servora-Kit/plateau/app/identity/service/internal/conf/gen"
)

func TestLoadSymmetricKeyEncodingsAndValidation(t *testing.T) {
	t.Parallel()

	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()

	rawPath := filepath.Join(dir, "raw.key")
	if err := os.WriteFile(rawPath, raw[:], 0o600); err != nil {
		t.Fatal(err)
	}
	gotRaw, rawID, err := LoadSymmetricKey(rawPath)
	if err != nil || gotRaw != raw || len(rawID) != 43 {
		t.Fatalf("LoadSymmetricKey(raw) = (%x, %q, %v)", gotRaw, rawID, err)
	}

	hexPath := filepath.Join(dir, "hex.key")
	if err := os.WriteFile(hexPath, []byte(hex.EncodeToString(raw[:])+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gotHex, hexID, err := LoadSymmetricKey(hexPath)
	if err != nil || gotHex != raw || hexID != rawID {
		t.Fatalf("LoadSymmetricKey(hex) = (%x, %q, %v)", gotHex, hexID, err)
	}

	b64Path := filepath.Join(dir, "b64url.key")
	if err := os.WriteFile(b64Path, []byte(base64.RawURLEncoding.EncodeToString(raw[:])+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gotB64, b64ID, err := LoadSymmetricKey(b64Path)
	if err != nil || gotB64 != raw || b64ID != rawID {
		t.Fatalf("LoadSymmetricKey(base64url) = (%x, %q, %v)", gotB64, b64ID, err)
	}

	shortPath := filepath.Join(dir, "short.key")
	if err := os.WriteFile(shortPath, raw[:16], 0o600); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"", filepath.Join(dir, "missing.key"), shortPath} {
		if _, _, err := LoadSymmetricKey(invalid); err == nil {
			t.Fatalf("LoadSymmetricKey(%q) expected error", invalid)
		}
	}
}

func TestSecretAEADRoundTripTamperAndCrossProviderAAD(t *testing.T) {
	t.Parallel()

	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(t.TempDir(), "crypto.key")
	if err := os.WriteFile(keyPath, raw[:], 0o600); err != nil {
		t.Fatal(err)
	}
	aead, err := NewSecretAEAD(&identityconf.OIDC{CryptoKeyPath: &keyPath})
	if err != nil {
		t.Fatalf("NewSecretAEAD() error = %v", err)
	}

	const secret = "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al"
	ct1, err := aead.Encrypt("google", secret)
	if err != nil {
		t.Fatalf("Encrypt() #1 error = %v", err)
	}
	ct2, err := aead.Encrypt("google", secret)
	if err != nil {
		t.Fatalf("Encrypt() #2 error = %v", err)
	}
	if bytes.Equal(ct1, ct2) {
		t.Fatal("Encrypt() reused nonce across calls")
	}

	got, err := aead.Decrypt("google", ct1)
	if err != nil || got != secret {
		t.Fatalf("Decrypt() = (%q, %v), want %q", got, err, secret)
	}

	// Cross-provider AAD substitution must fail authentication.
	if _, err := aead.Decrypt("github", ct1); err == nil {
		t.Fatal("Decrypt() succeeded with mismatched idp_id AAD")
	}

	// Bit-flip tampering must fail authentication.
	tampered := bytes.Clone(ct1)
	tampered[len(tampered)-1] ^= 0xff
	if _, err := aead.Decrypt("google", tampered); err == nil {
		t.Fatal("Decrypt() succeeded with tampered ciphertext")
	}

	if _, err := aead.Encrypt("", secret); err == nil {
		t.Fatal("Encrypt() accepted empty idp_id")
	}
	if _, err := aead.Encrypt("google", ""); err == nil {
		t.Fatal("Encrypt() accepted empty plaintext")
	}
}

func TestMaskClientSecretPrefixAndSafeImageURL(t *testing.T) {
	t.Parallel()

	if got := MaskClientSecretPrefix("gho_1234567890"); got != "gho_••••" {
		t.Fatalf("MaskClientSecretPrefix(long) = %q, want gho_••••", got)
	}
	if got := MaskClientSecretPrefix("123456789"); got != "••••••••" {
		t.Fatalf("MaskClientSecretPrefix(9 chars) = %q, want ••••••••", got)
	}
	if got := MaskClientSecretPrefix("short"); got != "••••••••" {
		t.Fatalf("MaskClientSecretPrefix(short) = %q, want ••••••••", got)
	}

	for _, valid := range []string{
		"https://avatars.githubusercontent.com/u/1?v=4",
		"http://127.0.0.1:8080/logo.svg",
		"http://localhost:3000/avatar.png",
	} {
		if got, ok := SanitizeSafeImageURL(valid); !ok || got != valid {
			t.Fatalf("SanitizeSafeImageURL(%q) = (%q, %v), want valid", valid, got, ok)
		}
	}
	for _, invalid := range []string{
		"",
		"http://cdn.example.com/avatar.png",
		"javascript:alert(1)",
		"data:image/png;base64,AAAA",
		"https://user:pass@example.com/logo.png",
		"https://example.com/logo.png#frag",
		"https://*.example.com/logo.png",
	} {
		if got, ok := SanitizeSafeImageURL(invalid); ok {
			t.Fatalf("SanitizeSafeImageURL(%q) = %q, expected rejection", invalid, got)
		}
	}
}
