// Package secrets encrypts sensitive values (custom certificate private keys,
// DNS provider credentials) before they are stored.
//
// Ciphertext format, version 1:
//
//	v1:<base64url-unpadded(nonce || AES-256-GCM(plaintext) || tag)>
//
// The nonce is 12 random bytes, fresh per value. The purpose string given to
// Encrypt and Decrypt is the GCM additional authenticated data, so a value
// copied from one field to another fails to decrypt. The version prefix lets a
// later key rotation tell old and new values apart; rotation itself is not
// implemented in v1.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

const (
	// KeySize is the length of secret.key in bytes (AES-256).
	KeySize = 32

	versionV1 = "v1"
	prefixV1  = versionV1 + ":"
	nonceSize = 12 // standard GCM nonce
	tagSize   = 16 // GCM authentication tag
)

// Distinct failure modes. Callers can tell them apart with errors.Is.
var (
	// ErrMalformed: the input is empty, not base64, or too short to hold a
	// nonce and tag.
	ErrMalformed = errors.New("secrets: malformed ciphertext")
	// ErrUnknownVersion: the version prefix is not one this build understands.
	ErrUnknownVersion = errors.New("secrets: unknown ciphertext version")
	// ErrAuthentication: GCM authentication failed. This means a wrong key,
	// a wrong purpose, or a modified ciphertext; AES-GCM cannot tell these
	// apart, and must not.
	ErrAuthentication = errors.New("secrets: authentication failed (wrong key, wrong purpose or tampered ciphertext)")
)

// Cipher is what the store and handlers depend on; tests can fake it.
type Cipher interface {
	Encrypt(purpose string, plaintext []byte) (string, error)
	Decrypt(purpose string, ciphertext string) ([]byte, error)
}

// Service is the AES-GCM implementation of Cipher.
type Service struct {
	aead cipher.AEAD
}

// New builds a Service from a 32-byte key.
func New(key []byte) (*Service, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("secrets: key must be %d bytes, got %d", KeySize, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithNonceSize(block, nonceSize)
	if err != nil {
		return nil, err
	}
	return &Service{aead: aead}, nil
}

// Encrypt seals plaintext bound to purpose (for example
// "custom_certificates.private_key") and returns the versioned string.
func (s *Service) Encrypt(purpose string, plaintext []byte) (string, error) {
	if purpose == "" {
		return "", errors.New("secrets: purpose must not be empty")
	}
	nonce := make([]byte, nonceSize, nonceSize+len(plaintext)+tagSize)
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("secrets: read random nonce: %w", err)
	}
	sealed := s.aead.Seal(nonce, nonce, plaintext, []byte(purpose))
	return prefixV1 + base64.RawURLEncoding.EncodeToString(sealed), nil
}

// Decrypt reverses Encrypt. The purpose must match the one used to encrypt.
func (s *Service) Decrypt(purpose string, ciphertext string) ([]byte, error) {
	if purpose == "" {
		return nil, errors.New("secrets: purpose must not be empty")
	}
	if ciphertext == "" {
		return nil, fmt.Errorf("%w: empty value", ErrMalformed)
	}
	version, body, ok := strings.Cut(ciphertext, ":")
	if !ok {
		return nil, fmt.Errorf("%w: missing version prefix", ErrMalformed)
	}
	if version != versionV1 {
		return nil, fmt.Errorf("%w %q", ErrUnknownVersion, version)
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMalformed, err)
	}
	if len(raw) < nonceSize+tagSize {
		return nil, fmt.Errorf("%w: too short", ErrMalformed)
	}
	plain, err := s.aead.Open(nil, raw[:nonceSize], raw[nonceSize:], []byte(purpose))
	if err != nil {
		return nil, ErrAuthentication
	}
	return plain, nil
}
