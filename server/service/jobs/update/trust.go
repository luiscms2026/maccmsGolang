package update

import (
	"crypto/rsa"
	"strings"
	"time"
)

// TrustKey is one key in a verified trust root (协议 §6.1). KeyID must equal
// hex(SHA-256(SPKI DER)); the loader re-checks it, so this struct only carries
// the already-verified material.
type TrustKey struct {
	KeyID        string
	Role         string // "root" | "manifest"
	PublicKeyPEM string
	PublicKey    *rsa.PublicKey
	NotBefore    time.Time
	NotAfter     time.Time
	RevokedAt    *time.Time
}

// IsRevokedAt reports whether the key is revoked at now.
func (k *TrustKey) IsRevokedAt(now time.Time) bool {
	return k.RevokedAt != nil && !k.RevokedAt.After(now)
}

// IsValidAt reports whether now falls within [not_before, not_after].
func (k *TrustKey) IsValidAt(now time.Time) bool {
	return !now.Before(k.NotBefore) && !now.After(k.NotAfter)
}

// TrustRoot is a bootstrapped-and-verified trust root (协议 §6). It is only
// constructed by the TrustRootLoader; manifest verification and official-host
// checks read from here, never from config, a response or a manifest-supplied
// public key.
type TrustRoot struct {
	IssuedAt       time.Time
	Keys           map[string]*TrustKey
	OfficialHosts  []string // lowercased, no port
	DocumentSHA256 string
}

// Key returns the trust key for keyID, or nil.
func (r *TrustRoot) Key(keyID string) *TrustKey {
	if r == nil {
		return nil
	}
	return r.Keys[keyID]
}

// AllowsHost reports whether host (with optional port) is an official host:
// port must be nil or 443 and host must exactly match an official_hosts entry
// (协议 §6.5).
func (r *TrustRoot) AllowsHost(host string, port *int) bool {
	if r == nil {
		return false
	}
	if port != nil && *port != 443 {
		return false
	}
	h := strings.ToLower(host)
	for _, oh := range r.OfficialHosts {
		if oh == h {
			return true
		}
	}
	return false
}
