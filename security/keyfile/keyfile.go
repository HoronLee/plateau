// Package keyfile provides RSA PKCS#8 PEM generation and atomic key file installation for service keygen CLIs.
package keyfile

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const minRSABits = 2048

// GenerateRSAPKCS8PEM generates an RSA private key (at least 2048 bits) and encodes it as a PKCS#8 PEM block.
func GenerateRSAPKCS8PEM(bits int) (*rsa.PrivateKey, []byte, error) {
	if bits < minRSABits {
		return nil, nil, fmt.Errorf("keyfile: RSA key size %d must be at least %d bits", bits, minRSABits)
	}
	privateKey, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		return nil, nil, fmt.Errorf("keyfile: generate RSA private key: %w", err)
	}
	pkcs8DER, err := x509.MarshalPKCS8PrivateKey(privateKey)
	if err != nil {
		return nil, nil, fmt.Errorf("keyfile: marshal PKCS#8 private key: %w", err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: pkcs8DER,
	})
	return privateKey, pemBytes, nil
}

// WriteAtomic writes content to a sibling temporary file, applies perm, fsyncs, runs optional validate on the
// temporary file path, and atomically installs it at path via os.Rename.
func WriteAtomic(
	path string,
	perm os.FileMode,
	content []byte,
	validate func(candidatePath string) (string, error),
) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", fmt.Errorf("keyfile: target path is empty")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("keyfile: create key directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".plateau-key-*.tmp")
	if err != nil {
		return "", fmt.Errorf("keyfile: create temporary file: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() {
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("keyfile: chmod temporary file: %w", err)
	}
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("keyfile: write temporary file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("keyfile: sync temporary file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("keyfile: close temporary file: %w", err)
	}

	var meta string
	if validate != nil {
		meta, err = validate(tmpPath)
		if err != nil {
			return "", fmt.Errorf("keyfile: validate candidate file: %w", err)
		}
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return "", fmt.Errorf("keyfile: install key file: %w", err)
	}
	tmpPath = ""
	return meta, nil
}
