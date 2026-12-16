package audit

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strings"
)

// CryptoPrefix is the stored-ciphertext prefix (v11 AuditPayloadCrypto::PREFIX).
const CryptoPrefix = "MACENC1:"

// IsEncrypted reports whether stored starts with the cipher prefix (v11
// AuditPayloadCrypto::isEncrypted).
func IsEncrypted(stored string) bool {
	return strings.HasPrefix(stored, CryptoPrefix)
}

// Encrypt encrypts plaintext with AES-256-GCM (key = sha256(secret), raw 32
// bytes) and returns CryptoPrefix + base64(iv(12) || tag(16) || ciphertext) —
// the exact v11 AuditPayloadCrypto::encrypt layout. Empty plaintext and
// cipher-init/IV failures return the plaintext unchanged (v11 behavior).
func Encrypt(plaintext, secret string) string {
	if plaintext == "" {
		return plaintext
	}
	g, err := newGCM(secret)
	if err != nil {
		return plaintext
	}
	iv := make([]byte, g.NonceSize())
	if _, err := rand.Read(iv); err != nil {
		return plaintext
	}
	sealed := g.Seal(nil, iv, []byte(plaintext), nil) // ciphertext || tag
	ct := sealed[:len(plaintext)]
	tag := sealed[len(plaintext):]
	buf := make([]byte, 0, len(iv)+len(tag)+len(ct))
	buf = append(buf, iv...)
	buf = append(buf, tag...)
	buf = append(buf, ct...)
	return CryptoPrefix + base64.StdEncoding.EncodeToString(buf)
}

// Decrypt decrypts an encrypted stored value and reports success. A
// non-encrypted value is returned unchanged with ok=true (v11: "不是密文时原样
// 返回"). A ciphertext that fails to decode or authenticate returns ("", false)
// (v11: 密文解不开返回 null).
func Decrypt(stored, secret string) (string, bool) {
	if !IsEncrypted(stored) {
		return stored, true
	}
	g, err := newGCM(secret)
	if err != nil {
		return "", false
	}
	raw, err := base64.StdEncoding.DecodeString(stored[len(CryptoPrefix):])
	if err != nil {
		return "", false
	}
	if len(raw) < g.NonceSize()+g.Overhead()+1 {
		return "", false
	}
	iv := raw[:g.NonceSize()]
	tag := raw[g.NonceSize() : g.NonceSize()+g.Overhead()]
	ct := raw[g.NonceSize()+g.Overhead():]
	data := make([]byte, 0, len(ct)+len(tag))
	data = append(data, ct...)
	data = append(data, tag...)
	plain, err := g.Open(nil, iv, data, nil)
	if err != nil {
		return "", false
	}
	return string(plain), true
}

// newGCM builds the AES-256-GCM cipher from the sha256(secret) key.
func newGCM(secret string) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key(secret))
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// key returns the raw sha256(secret) 32-byte key (v11 AuditPayloadCrypto::key).
func key(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}
