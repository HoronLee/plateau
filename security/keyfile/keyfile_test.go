package keyfile_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/HoronLee/plateau/security/keyfile"
	securityjwt "github.com/Servora-Kit/servora/security/jwt"
)

func TestGenerateRSAPKCS8PEM(t *testing.T) {
	if _, _, err := keyfile.GenerateRSAPKCS8PEM(1024); err == nil {
		t.Fatal("expected error for RSA key size below 2048 bits")
	}

	priv, pemBytes, err := keyfile.GenerateRSAPKCS8PEM(2048)
	if err != nil {
		t.Fatalf("GenerateRSAPKCS8PEM(2048) error = %v", err)
	}
	if priv.N.BitLen() != 2048 {
		t.Fatalf("BitLen = %d; want 2048", priv.N.BitLen())
	}
	signer, err := securityjwt.NewSigner(pemBytes)
	if err != nil {
		t.Fatalf("servora jwt.NewSigner rejected generated PEM: %v", err)
	}
	if !priv.PublicKey.Equal(signer.PublicKey()) {
		t.Fatal("parsed signer public key does not match generated RSA key")
	}
}

func TestWriteAtomicPermissionsAndValidationRollback(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "secrets")
	keyPath := filepath.Join(dir, "private.key")
	certPath := filepath.Join(dir, "public.crt")

	meta, err := keyfile.WriteAtomic(keyPath, 0o600, []byte("secret-v1"), func(candidate string) (string, error) {
		raw, readErr := os.ReadFile(candidate)
		if readErr != nil || string(raw) != "secret-v1" {
			return "", errors.New("unexpected candidate content")
		}
		return "ok-meta", nil
	})
	if err != nil {
		t.Fatalf("WriteAtomic(keyPath) error = %v", err)
	}
	if meta != "ok-meta" {
		t.Fatalf("meta = %q; want ok-meta", meta)
	}

	if _, err := keyfile.WriteAtomic(certPath, 0o644, []byte("cert-v1"), nil); err != nil {
		t.Fatalf("WriteAtomic(certPath) error = %v", err)
	}

	if runtime.GOOS != "windows" {
		dirInfo, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("stat dir: %v", err)
		}
		if perm := dirInfo.Mode().Perm(); perm != 0o700 {
			t.Errorf("dir perm = %04o; want 0700", perm)
		}
		keyInfo, err := os.Stat(keyPath)
		if err != nil {
			t.Fatalf("stat keyPath: %v", err)
		}
		if perm := keyInfo.Mode().Perm(); perm != 0o600 {
			t.Errorf("key perm = %04o; want 0600", perm)
		}
		certInfo, err := os.Stat(certPath)
		if err != nil {
			t.Fatalf("stat certPath: %v", err)
		}
		if perm := certInfo.Mode().Perm(); perm != 0o644 {
			t.Errorf("cert perm = %04o; want 0644", perm)
		}
	}

	// Failed validation must leave existing target file untouched and clean up temporary file.
	if _, err := keyfile.WriteAtomic(keyPath, 0o600, []byte("corrupt"), func(string) (string, error) {
		return "", errors.New("validation failed")
	}); err == nil {
		t.Fatal("expected WriteAtomic error when validate fails")
	}
	got, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read keyPath after failed write: %v", err)
	}
	if !bytes.Equal(got, []byte("secret-v1")) {
		t.Fatalf("keyPath was mutated on failed validation: got %q", string(got))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("leftover temporary files in %s: %d entries", dir, len(entries))
	}
}
