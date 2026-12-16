package suggestflow

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"
)

// Cache is the result-cache boundary for the suggest endpoint. The integrator
// implements it against the Valkey-backed CacheKey scheme (which applies the
// domain-version prefix and the project/environment namespace); tests use an
// in-memory implementation.
type Cache interface {
	// Get returns the cached items for key and whether they were present. A
	// cache failure is indistinguishable from a miss to the caller (v11
	// CacheKey::get returns null on failure), so implementations may return
	// (nil, false, nil) on any underlying error.
	Get(ctx context.Context, key string) ([]Item, bool, error)
	// Set stores items under key for ttl. It is best-effort: the caller ignores
	// the error (v11 put failure is silent).
	Set(ctx context.Context, key string, items []Item, ttl time.Duration) error
}

// sha256Hex returns the lowercase hex SHA-256 digest (v11 hash('sha256', ...)).
func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// marshalSorted JSON-encodes v with its map keys sorted (encoding/json sorts
// map[string]any keys), mirroring v11 cacheRest's ksort + json_encode so the
// same logical payload always produces the same digest. json.Marshal cannot
// fail for this payload shape (strings, string slices, ints).
func marshalSorted(v any) ([]byte, error) {
	return json.Marshal(v)
}
