package credentials

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
)

// RandomSource is the injectable CSPRNG boundary. v11 OpenAppService reads
// bytes through RandomSource so a weak-PRNG regression is testable (see the
// v11 class comment on generateAppKey); the production implementation uses
// crypto/rand.
type RandomSource interface {
	// Bytes returns n cryptographically random bytes.
	Bytes(n int) ([]byte, error)
}

// cryptoRandSource is the production RandomSource backed by crypto/rand.
type cryptoRandSource struct{}

// Bytes implements RandomSource using crypto/rand.Read.
func (cryptoRandSource) Bytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return nil, err
	}
	return b, nil
}

// randomHex returns n random bytes hex-encoded (2n chars), mirroring v11
// bin2hex($randomSource->bytes(n)).
func randomHex(rs RandomSource, n int) (string, error) {
	b, err := rs.Bytes(n)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// SecretProtector protects and reveals app secrets reversibly (v11 差异 §B:
// 受保护存储，不落明文; §H1: the representation must stay reversible or the
// 15B HMAC signature verification breaks). The service protects the plaintext
// before it reaches the Store and never persists or reads the plaintext back;
// Reveal exists for the 15B signature path, which reads the protected value
// from the DB and needs the real secret.
type SecretProtector interface {
	// Protect returns a reversible protected representation of plaintext.
	Protect(ctx context.Context, plaintext string) (string, error)
	// Reveal returns the plaintext for a protected representation produced by
	// Protect.
	Reveal(ctx context.Context, protected string) (string, error)
}

// AESProtector is the production SecretProtector: AES-256-GCM authenticated
// encryption with a random 12-byte nonce, serialized as
// "v1:<base64(nonce || ciphertext)>". The 32-byte key is deployment-managed
// protected material (ai-development-spec §4) and is never hardcoded here; the
// integrator supplies it from the environment.
type AESProtector struct {
	aead cipher.AEAD
}

// NewAESProtector builds an AESProtector from a 16/24/32-byte key (AES-128/
// 192/256). The key is copied so the caller may zero its buffer.
func NewAESProtector(key []byte) (*AESProtector, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("openapp: invalid AES key: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("openapp: AES-GCM: %w", err)
	}
	return &AESProtector{aead: aead}, nil
}

// Protect implements SecretProtector. Each call draws a fresh nonce, so the
// same plaintext yields a different protected string — only Reveal round-trips.
func (p *AESProtector) Protect(_ context.Context, plaintext string) (string, error) {
	nonce := make([]byte, p.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := p.aead.Seal(nil, nonce, []byte(plaintext), nil)
	out := make([]byte, 0, len(nonce)+len(sealed))
	out = append(out, nonce...)
	out = append(out, sealed...)
	return "v1:" + base64.StdEncoding.EncodeToString(out), nil
}

// Reveal implements SecretProtector. A malformed or tampered representation
// fails with an error (GCM authentication), never silently returning garbage.
func (p *AESProtector) Reveal(_ context.Context, protected string) (string, error) {
	const prefix = "v1:"
	if len(protected) < len(prefix) || protected[:len(prefix)] != prefix {
		return "", errors.New("openapp: malformed protected secret")
	}
	raw, err := base64.StdEncoding.DecodeString(protected[len(prefix):])
	if err != nil {
		return "", fmt.Errorf("openapp: malformed protected secret: %w", err)
	}
	if len(raw) < p.aead.NonceSize() {
		return "", errors.New("openapp: malformed protected secret")
	}
	nonce, ciphertext := raw[:p.aead.NonceSize()], raw[p.aead.NonceSize():]
	plain, err := p.aead.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", fmt.Errorf("openapp: protected secret auth failed: %w", err)
	}
	return string(plain), nil
}
