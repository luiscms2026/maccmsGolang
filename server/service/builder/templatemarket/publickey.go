package templatemarket

import (
	"context"
	"crypto/ed25519"
)

// PublicKeyProvider supplies the Ed25519 public key used to verify the signed
// template-market catalog (v11 TemplateCatalogPublicKeyProvider). It is
// deliberately distinct from the plugin-market public key: the plugin market
// uses a different signing scheme (RS256) and key material, and the two keys
// must never be interchangeable (06-builder.md D, confirmed.md B04). The
// provider has no admin override and reads from the repository-embedded key
// first, falling back to a code constant — the production adapter is the
// integrator's wiring.
type PublicKeyProvider interface {
	// PublicKey returns the 32-byte Ed25519 public key, or an error when no
	// key is configured.
	PublicKey(ctx context.Context) (ed25519.PublicKey, error)
}

// StaticPublicKeyProvider returns a fixed Ed25519 public key. It is used by
// tests and local dev; production wires the repository-embedded key.
type StaticPublicKeyProvider struct {
	Key ed25519.PublicKey
}

// PublicKey implements PublicKeyProvider.
func (p StaticPublicKeyProvider) PublicKey(_ context.Context) (ed25519.PublicKey, error) {
	if len(p.Key) != ed25519.PublicKeySize {
		return nil, &Error{Code: "template_catalog_unavailable", Msg: "template market public key not configured"}
	}
	return p.Key, nil
}
