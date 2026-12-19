package update

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"regexp"
	"time"
)

// Protocol §4/§6 byte and time codecs: base64url (RFC 4648 §5, no padding),
// strict RFC 3339 UTC timestamps ending in "Z", and
// key_id = hex(SHA-256(SPKI DER)). These must stay byte-identical with the
// release signing tool (v11 docker/release/update-sign.php) — the signer and
// the client each implement the codec independently.
//
// Everything here is a pure function over caller-supplied bytes; nothing reads
// config, the filesystem or the network.

// minRSABits is the protocol floor for a trust-root key (v11
// ProtocolCodec::MAX_RSA_UNDERDOG_BITS): a weaker RSA key is treated as
// update_trust_invalid for the whole trust root.
const minRSABits = 3072

var base64URLRe = regexp.MustCompile(`\A[A-Za-z0-9_-]+\z`)

// Base64URLEncode encodes bytes as unpadded base64url.
func Base64URLEncode(b []byte) string {
	return base64.RawURLEncoding.EncodeToString(b)
}

// Base64URLDecode strictly decodes unpadded base64url: only [A-Za-z0-9_-], no
// '+', '/', '=' or whitespace, and no length ≡ 1 (mod 4). The second return is
// false when the input is not acceptable base64url.
func Base64URLDecode(s string) ([]byte, bool) {
	if s == "" || !base64URLRe.MatchString(s) || len(s)%4 == 1 {
		return nil, false
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, false
	}
	return b, true
}

// ParseTimestamp strictly parses an RFC 3339 UTC timestamp
// (YYYY-MM-DDTHH:MM:SSZ). No timezone-offset inference: anything else is
// rejected (v11 ProtocolCodec::parseTimestamp).
func ParseTimestamp(s string) (time.Time, bool) {
	t, err := time.Parse("2006-01-02T15:04:05Z", s)
	if err != nil {
		return time.Time{}, false
	}
	if t.Format("2006-01-02T15:04:05Z") != s {
		return time.Time{}, false
	}
	return t.UTC(), true
}

// FormatTimestamp renders t in the strict RFC 3339 UTC form used by the
// protocol.
func FormatTimestamp(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05Z")
}

// KeyIDFromPublicKeyPEM returns key_id = lowercase hex SHA-256 of the SPKI DER
// of a "PUBLIC KEY" PEM, after enforcing RSA ≥ 3072 bits. The second return is
// false for an unparseable PEM, a non-RSA key, or an undersized key (v11
// keyIdFromPublicKeyPem).
func KeyIDFromPublicKeyPEM(pemStr string) (string, bool) {
	der, ok := PEMBodyBytes(pemStr)
	if !ok {
		return "", false
	}
	pub, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return "", false
	}
	rsaPub, ok := pub.(*rsa.PublicKey)
	if !ok {
		return "", false
	}
	if rsaPub.N.BitLen() < minRSABits {
		return "", false
	}
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:]), true
}

// PEMBodyBytes returns the raw DER bytes of a "PUBLIC KEY" PEM block (v11
// pemBodyBytes). It is the exact SPKI DER the key_id is hashed over.
func PEMBodyBytes(pemStr string) ([]byte, bool) {
	block, _ := pem.Decode([]byte(pemStr))
	if block == nil || block.Type != "PUBLIC KEY" {
		return nil, false
	}
	if len(block.Bytes) == 0 {
		return nil, false
	}
	return block.Bytes, true
}

// ParseRSAPublicKeyPEM returns the *rsa.PublicKey of a "PUBLIC KEY" PEM block
// (the key material used for RS256 verification). It enforces the RSA ≥ 3072
// bit floor, mirroring keyIdFromPublicKeyPem.
func ParseRSAPublicKeyPEM(pemStr string) (*rsa.PublicKey, bool) {
	der, ok := PEMBodyBytes(pemStr)
	if !ok {
		return nil, false
	}
	pub, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, false
	}
	rsaPub, ok := pub.(*rsa.PublicKey)
	if !ok {
		return nil, false
	}
	if rsaPub.N.BitLen() < minRSABits {
		return nil, false
	}
	return rsaPub, true
}

// verifyRS256 verifies an RS256 (RSA PKCS#1 v1.5 with SHA-256) signature over
// the given message bytes.
func verifyRS256(message, signature []byte, pub *rsa.PublicKey) bool {
	digest := sha256.Sum256(message)
	return rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], signature) == nil
}
