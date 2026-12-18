package webpush

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"math/big"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// memoryVapidConfig is an in-memory ConfigSource double for key-generation
// tests. It records the last persisted key pair and can inject a write failure.
type memoryVapidConfig struct {
	publicKey  string
	privateKey string
	calls      int
	err        error
}

func (m *memoryVapidConfig) SaveVapidKeys(_ context.Context, publicKey, privateKey string) error {
	m.calls++
	if m.err != nil {
		return m.err
	}
	m.publicKey = publicKey
	m.privateKey = privateKey
	return nil
}

// base64url87Re is the v11 acceptance shape for vapid_public_key
// (SystemConfigIssue839Test E3: /^[A-Za-z0-9_-]{87}$/).
var base64url87Re = regexp.MustCompile(`^[A-Za-z0-9_-]{87}$`)

// --- 正例：公钥 87 字符 base64url、未压缩点 65 字节 ---

func TestGenerateAndSaveReturns87CharBase64urlPublicKey(t *testing.T) {
	cfg := &memoryVapidConfig{}
	gen := NewVapidKeyGenerator(cfg)

	res, err := gen.GenerateAndSave(ctx())
	if err != nil {
		t.Fatalf("GenerateAndSave error = %v", err)
	}
	if !base64url87Re.MatchString(res.VapidPublicKey) {
		t.Fatalf("VapidPublicKey = %q, want exactly 87 base64url chars", res.VapidPublicKey)
	}

	raw, err := base64.RawURLEncoding.DecodeString(res.VapidPublicKey)
	if err != nil {
		t.Fatalf("VapidPublicKey is not valid base64url: %v", err)
	}
	if len(raw) != 65 {
		t.Fatalf("decoded public key = %d bytes, want 65 (0x04||x||y)", len(raw))
	}
	if raw[0] != 0x04 {
		t.Fatalf("decoded public key prefix = 0x%02x, want 0x04 (uncompressed point)", raw[0])
	}
}

// --- 正例：公钥与私钥配对，私钥是合法 base64→PKCS#8 PEM→P-256 ---

func TestGenerateAndSaveKeyPairMatches(t *testing.T) {
	cfg := &memoryVapidConfig{}
	gen := NewVapidKeyGenerator(cfg)

	res, err := gen.GenerateAndSave(ctx())
	if err != nil {
		t.Fatalf("GenerateAndSave error = %v", err)
	}
	if cfg.calls != 1 {
		t.Fatalf("SaveVapidKeys calls = %d, want 1", cfg.calls)
	}

	// Public point from the result: 0x04 || x(32) || y(32).
	raw, err := base64.RawURLEncoding.DecodeString(res.VapidPublicKey)
	if err != nil {
		t.Fatalf("decode public key: %v", err)
	}
	x := new(big.Int).SetBytes(raw[1:33])
	y := new(big.Int).SetBytes(raw[33:65])

	// Private key: standard base64 → PEM → PKCS#8 EC private key.
	// The stored value must be a single line (base64 wraps the newline-bearing
	// PEM); the decoded PEM naturally contains newlines again.
	if strings.ContainsAny(cfg.privateKey, "\r\n") {
		t.Fatalf("vapid_private_key stored value must be a single line, got embedded newlines")
	}
	pemBytes, err := base64.StdEncoding.DecodeString(cfg.privateKey)
	if err != nil {
		t.Fatalf("vapid_private_key is not valid standard base64: %v", err)
	}
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		t.Fatalf("vapid_private_key does not decode to a PEM block")
	}
	if block.Type != "PRIVATE KEY" {
		t.Fatalf("PEM block type = %q, want PRIVATE KEY (PKCS#8)", block.Type)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		t.Fatalf("parse PKCS#8 private key: %v", err)
	}
	priv, ok := parsed.(*ecdsa.PrivateKey)
	if !ok {
		t.Fatalf("parsed private key type = %T, want *ecdsa.PrivateKey", parsed)
	}
	if priv.Curve != elliptic.P256() {
		t.Fatalf("private key curve = %v, want P-256", priv.Curve)
	}
	if priv.PublicKey.X.Cmp(x) != 0 || priv.PublicKey.Y.Cmp(y) != 0 {
		t.Fatalf("public point (x=%s y=%s) does not match private key point (x=%s y=%s)",
			x, y, priv.PublicKey.X, priv.PublicKey.Y)
	}

	// The persisted public key must equal the returned one (v11 writes the same
	// value it returns).
	if cfg.publicKey != res.VapidPublicKey {
		t.Fatalf("persisted public key = %q, returned = %q, want equal", cfg.publicKey, res.VapidPublicKey)
	}
}

// --- 正例：返回结构无私钥字段（结构层锁死，序列化无法泄私钥）---

func TestVapidKeysResultHasNoSecretFields(t *testing.T) {
	typ := reflect.TypeOf(VapidKeysResult{})
	fields := reflect.VisibleFields(typ)
	if len(fields) != 1 {
		t.Fatalf("VapidKeysResult has %d fields, want exactly 1 (vapid_public_key)", len(fields))
	}
	for _, f := range fields {
		lower := strings.ToLower(f.Name)
		if strings.Contains(lower, "private") || strings.Contains(lower, "secret") || strings.Contains(lower, "subject") {
			t.Fatalf("secret field %q leaked into VapidKeysResult", f.Name)
		}
	}
	if fields[0].Name != "VapidPublicKey" {
		t.Fatalf("VapidKeysResult field = %q, want VapidPublicKey", fields[0].Name)
	}
}

// --- 正例：重复生成覆盖旧钥（换钥后订阅失效语义）---

func TestGenerateAndSaveOverwritesOldKey(t *testing.T) {
	cfg := &memoryVapidConfig{}
	gen := NewVapidKeyGenerator(cfg)

	first, err := gen.GenerateAndSave(ctx())
	if err != nil {
		t.Fatalf("first GenerateAndSave error = %v", err)
	}
	firstPriv := cfg.privateKey

	second, err := gen.GenerateAndSave(ctx())
	if err != nil {
		t.Fatalf("second GenerateAndSave error = %v", err)
	}

	// A fresh P-256 key pair must differ from the previous one (overwhelming
	// probability; a collision would mean the generator reuses a key).
	if second.VapidPublicKey == first.VapidPublicKey {
		t.Fatalf("second public key equals first (%q): generation did not rotate", first.VapidPublicKey)
	}
	if cfg.privateKey == firstPriv {
		t.Fatalf("second private key equals first: generation did not rotate")
	}
	// The store now holds exactly the second pair — the first is overwritten,
	// not appended (v11 ConfigService::update upserts the same two keys).
	if cfg.publicKey != second.VapidPublicKey {
		t.Fatalf("stored public key = %q, want second %q", cfg.publicKey, second.VapidPublicKey)
	}
	if cfg.publicKey != second.VapidPublicKey || cfg.calls != 2 {
		t.Fatalf("store state wrong after rotation: calls=%d public=%q private_changed=%v",
			cfg.calls, cfg.publicKey, cfg.privateKey != firstPriv)
	}
}

// --- 反例：ConfigSource 写失败返回错误，绝不假成功 ---

func TestGenerateAndSaveWriteFailureReturnsError(t *testing.T) {
	sentinel := errors.New("webpush: synthetic config write failure")
	cfg := &memoryVapidConfig{err: sentinel}
	gen := NewVapidKeyGenerator(cfg)

	res, err := gen.GenerateAndSave(ctx())
	if !errors.Is(err, sentinel) {
		t.Fatalf("GenerateAndSave error = %v, want sentinel", err)
	}
	// No public key may be returned on failure (v11 throws before returning).
	if res != (VapidKeysResult{}) {
		t.Fatalf("GenerateAndSave returned %+v on write failure, want zero result", res)
	}
	// The double must have been asked exactly once and persisted nothing.
	if cfg.calls != 1 {
		t.Fatalf("SaveVapidKeys calls = %d, want 1", cfg.calls)
	}
	if cfg.publicKey != "" || cfg.privateKey != "" {
		t.Fatalf("write-failing store persisted public=%q private=%q, want empty", cfg.publicKey, cfg.privateKey)
	}
}

// --- 反例：nil ConfigSource 失败关闭 ---

func TestGenerateAndSaveNilConfigFails(t *testing.T) {
	gen := NewVapidKeyGenerator(nil)
	if _, err := gen.GenerateAndSave(ctx()); err == nil {
		t.Fatalf("GenerateAndSave(nil config) error = nil, want non-nil (fail closed)")
	}
}

// --- 单元：点编码与 PEM 编码的格式断言 ---

func TestEncodeUncompressedPointFormat(t *testing.T) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	out := encodeUncompressedPoint(priv)
	if len(out) != 87 {
		t.Fatalf("encodeUncompressedPoint length = %d, want 87", len(out))
	}
	if !base64url87Re.MatchString(out) {
		t.Fatalf("encodeUncompressedPoint = %q, want base64url 87 chars", out)
	}
}

func TestEncodePrivateKeyPEMFormat(t *testing.T) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	out, err := encodePrivateKeyPEM(priv)
	if err != nil {
		t.Fatalf("encodePrivateKeyPEM error = %v", err)
	}
	pemBytes, err := base64.StdEncoding.DecodeString(out)
	if err != nil {
		t.Fatalf("encodePrivateKeyPEM is not standard base64: %v", err)
	}
	block, _ := pem.Decode(pemBytes)
	if block == nil || block.Type != "PRIVATE KEY" {
		t.Fatalf("PEM block = %+v, want PRIVATE KEY (PKCS#8)", block)
	}
	if _, err := x509.ParsePKCS8PrivateKey(block.Bytes); err != nil {
		t.Fatalf("PEM is not a valid PKCS#8 private key: %v", err)
	}
}
