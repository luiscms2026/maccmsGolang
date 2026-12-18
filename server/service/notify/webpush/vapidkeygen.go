// VAPID key-pair generation (V34966, POST /admin/config/webpush/vapid-keys),
// mirroring v11 app/common/service/webpush/VapidKeyGenerator.php:33-45
// (issue #839, v10 System::configpush() op=genkey).
//
// Core facts reproduced from v11:
//
//   - A P-256 (prime256v1) key pair is generated with crypto/ecdsa; the public
//     key is the raw uncompressed EC point (0x04 || x || y, 65 bytes)
//     base64url-encoded WITHOUT padding — exactly 87 characters — matching
//     v10's storage format (VapidKeyGenerator.php:37-38 and the
//     contracts/api-push.md example).
//   - The private key is a PKCS#8 PEM ("BEGIN PRIVATE KEY", the format PHP
//     openssl_pkey_export produces for an EC prime256v1 key) base64-encoded as
//     a single line — matching v11's storage format, read back by
//     WebPushSender::assertVapidConfigured() (base64_decode then
//     openssl_pkey_get_private). Standard base64 (not base64url) is used for
//     the private key, exactly like PHP base64_encode.
//   - Both keys are written to the webpush scope (vapid_public_key /
//     vapid_private_key) through the injected ConfigSource as a partial update:
//     any other webpush key (vapid_subject, batch_size, ...) keeps its stored
//     value. Only the public key is returned — the private key and vapid_subject
//     never appear in the response (VapidKeysResult has no field for them) and
//     are never logged (the audit mask already redacts private_key and
//     vapid_private_key, ops/audit/mask.go:44).
//   - Generating again overwrites the old key pair. A key rotation invalidates
//     every existing subscription because subscriptions are bound to the
//     application server's public key; the admin UI confirms before rotating.
//
// The package is self-contained: persistence is expressed through the
// ConfigSource interface, so the integrator can wire the config-table store
// (settings.ConfigStore.UpdateScope(ctx, "webpush", ...)) without editing this
// package. Tests use in-memory doubles with synthetic values only; no database,
// network or real data is involved.
package webpush

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
)

// VapidKeysResult is the ONLY shape the key-pair generation endpoint
// (POST /admin/config/webpush/vapid-keys) may return. It has exactly one field
// — the freshly generated public key — mirroring v11 VapidKeyGenerator's
// `array{vapid_public_key: string}` (asserted by
// SystemConfigIssue839Test E3: array_keys($data) === ['vapid_public_key']). The
// private key and vapid_subject have no field here, so no serializer (JSON,
// template, log, ...) can ever surface them from this type.
type VapidKeysResult struct {
	// VapidPublicKey is the base64url (no padding) encoding of the raw
	// uncompressed P-256 point, 87 characters.
	VapidPublicKey string
}

// ConfigSource is the write boundary for VAPID key-pair generation. It persists
// the freshly generated key pair to the webpush scope (vapid_public_key and
// vapid_private_key), mirroring v11 ConfigService::update('webpush', [...]). It
// is a partial update: any other webpush key keeps its stored value. The
// integrator wires it to the config-table store (01 config domain); tests use
// an in-memory double.
//
// The interface is deliberately one-way: it accepts the private key for
// persistence but returns nothing about it, so the value can never round-trip
// back into the service and onward into the response.
type ConfigSource interface {
	// SaveVapidKeys persists vapid_public_key=publicKey and
	// vapid_private_key=privateKey to the webpush scope. It returns an error
	// when the write fails; the service surfaces that error verbatim and never
	// fabricates a success. privateKey is the base64-encoded single-line PEM.
	SaveVapidKeys(ctx context.Context, publicKey, privateKey string) error
}

// VapidKeyGenerator generates a P-256 VAPID key pair and persists it to the
// webpush scope. See the package comment for the storage formats and the
// key-rotation semantics.
type VapidKeyGenerator struct {
	cfg ConfigSource
}

// NewVapidKeyGenerator returns a VapidKeyGenerator backed by cfg. A nil cfg
// makes GenerateAndSave fail closed (an error) instead of panicking.
func NewVapidKeyGenerator(cfg ConfigSource) *VapidKeyGenerator {
	return &VapidKeyGenerator{cfg: cfg}
}

// GenerateAndSave generates a fresh P-256 VAPID key pair, persists it to the
// webpush scope through the injected ConfigSource, and returns only the public
// key. A ConfigSource write failure is returned as an error (never a fake
// success), and the private key never appears in the result.
func (g *VapidKeyGenerator) GenerateAndSave(ctx context.Context) (VapidKeysResult, error) {
	if g.cfg == nil {
		return VapidKeysResult{}, fmt.Errorf("webpush: vapid key generation: nil ConfigSource")
	}

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return VapidKeysResult{}, fmt.Errorf("webpush: generate P-256 key: %w", err)
	}

	publicKey := encodeUncompressedPoint(priv)
	privateKey, err := encodePrivateKeyPEM(priv)
	if err != nil {
		return VapidKeysResult{}, fmt.Errorf("webpush: encode P-256 private key: %w", err)
	}

	if err := g.cfg.SaveVapidKeys(ctx, publicKey, privateKey); err != nil {
		return VapidKeysResult{}, err
	}
	return VapidKeysResult{VapidPublicKey: publicKey}, nil
}

// encodeUncompressedPoint returns the base64url (no padding) encoding of priv's
// raw uncompressed EC point: 0x04 followed by the 32-byte big-endian x and y
// coordinates (65 bytes total, 87 base64url characters). It mirrors v11's
// "\x04" . str_pad(x, 32, "\0", STR_PAD_LEFT) . str_pad(y, 32, "\0",
// STR_PAD_LEFT) then rtrim(strtr(base64, '+/', '-_'), '=') — big.Int.FillBytes
// left-pads to the fixed 32-byte field size exactly like str_pad.
func encodeUncompressedPoint(priv *ecdsa.PrivateKey) string {
	x := make([]byte, 32)
	y := make([]byte, 32)
	priv.PublicKey.X.FillBytes(x)
	priv.PublicKey.Y.FillBytes(y)

	point := make([]byte, 0, 65)
	point = append(point, 0x04)
	point = append(point, x...)
	point = append(point, y...)

	return base64.RawURLEncoding.EncodeToString(point)
}

// encodePrivateKeyPEM returns priv as a PKCS#8 PEM ("-----BEGIN PRIVATE
// KEY-----") base64-encoded as a single line, matching PHP openssl_pkey_export
// (which emits PKCS#8 for EC prime256v1 keys) followed by base64_encode. The
// single-line base64 wrapping is required because the shared config store's
// string type rejects control characters (newlines), so the PEM is stored
// base64-encoded — the same reason v11 stores it this way
// (WebPushSender::assertVapidConfigured comment).
func encodePrivateKeyPEM(priv *ecdsa.PrivateKey) (string, error) {
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return "", err
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	return base64.StdEncoding.EncodeToString(pemBytes), nil
}
