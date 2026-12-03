package biz

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"strings"

	identityconf "github.com/Servora-Kit/plateau/app/identity/service/internal/conf/gen"
)

const (
	secretAEADHKDFInfo       = "plateau/identity/idp/secret-aead-v1"
	minLongSecretRuneCount   = 10
	visibleSecretPrefixRunes = 4
)

// LoadSymmetricKey reads and validates a 32-byte symmetric crypto key (raw, hex, or unpadded base64url) and returns its key ID.
func LoadSymmetricKey(path string) ([32]byte, string, error) {
	var key [32]byte
	path = strings.TrimSpace(path)
	if path == "" {
		return key, "", fmt.Errorf("OIDC crypto key path is empty")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return key, "", fmt.Errorf("read OIDC crypto key: %w", err)
	}
	material := data
	trimmed := strings.TrimSpace(string(data))
	if decoded, decodeErr := hex.DecodeString(trimmed); decodeErr == nil && len(decoded) == len(key) {
		material = decoded
	} else if decoded, decodeErr := base64.RawURLEncoding.DecodeString(trimmed); decodeErr == nil && len(decoded) == len(key) {
		material = decoded
	}
	if len(material) != len(key) {
		return key, "", fmt.Errorf("OIDC crypto key must contain exactly %d bytes", len(key))
	}
	copy(key[:], material)
	digest := sha256.Sum256(material)
	return key, base64.RawURLEncoding.EncodeToString(digest[:]), nil
}

// SecretAEAD encrypts and decrypts upstream client secrets using an HKDF-derived AES-256-GCM key bound to idp_id as AAD.
type SecretAEAD struct {
	aead cipher.AEAD
}

// NewSecretAEAD loads the Identity 32-byte master symmetric key from oidcConfig and constructs a SecretAEAD.
func NewSecretAEAD(oidcConfig *identityconf.OIDC) (*SecretAEAD, error) {
	if oidcConfig == nil {
		return nil, fmt.Errorf("secret aead: OIDC config is nil")
	}
	masterKey, _, err := LoadSymmetricKey(oidcConfig.GetCryptoKeyPath())
	if err != nil {
		return nil, fmt.Errorf("secret aead: %w", err)
	}
	return NewSecretAEADFromKey(masterKey)
}

// NewSecretAEADFromKey derives an independent AES-256-GCM cipher from a 32-byte master symmetric key.
func NewSecretAEADFromKey(masterKey [32]byte) (*SecretAEAD, error) {
	derivedKey, err := hkdf.Key(sha256.New, masterKey[:], nil, secretAEADHKDFInfo, 32)
	if err != nil {
		return nil, fmt.Errorf("secret aead: derive HKDF key: %w", err)
	}
	block, err := aes.NewCipher(derivedKey)
	if err != nil {
		return nil, fmt.Errorf("secret aead: init AES cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("secret aead: init GCM: %w", err)
	}
	return &SecretAEAD{aead: aead}, nil
}

// Encrypt seals plaintext with a random 12-byte nonce and []byte(idpID) as AAD.
func (s *SecretAEAD) Encrypt(idpID, plaintext string) ([]byte, error) {
	if idpID == "" {
		return nil, fmt.Errorf("secret aead: idp_id is empty")
	}
	if plaintext == "" {
		return nil, fmt.Errorf("secret aead: plaintext is empty")
	}
	nonce := make([]byte, s.aead.NonceSize(), s.aead.NonceSize()+len(plaintext)+s.aead.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("secret aead: generate nonce: %w", err)
	}
	return s.aead.Seal(nonce, nonce, []byte(plaintext), []byte(idpID)), nil
}

// Decrypt authenticates and opens ciphertext using []byte(idpID) as AAD.
func (s *SecretAEAD) Decrypt(idpID string, ciphertext []byte) (string, error) {
	if idpID == "" {
		return "", fmt.Errorf("secret aead: idp_id is empty")
	}
	nonceSize := s.aead.NonceSize()
	if len(ciphertext) <= nonceSize+s.aead.Overhead() {
		return "", fmt.Errorf("secret aead: ciphertext is truncated")
	}
	plaintext, err := s.aead.Open(nil, ciphertext[:nonceSize], ciphertext[nonceSize:], []byte(idpID))
	if err != nil {
		return "", fmt.Errorf("secret aead: decrypt failed: %w", err)
	}
	return string(plaintext), nil
}

// MaskClientSecretPrefix produces a redacted display prefix without exposing excessive secret material.
func MaskClientSecretPrefix(secret string) string {
	runes := []rune(secret)
	if len(runes) >= minLongSecretRuneCount {
		return string(runes[:visibleSecretPrefixRunes]) + "••••"
	}
	return "••••••••"
}
