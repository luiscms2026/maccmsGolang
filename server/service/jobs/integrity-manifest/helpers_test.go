package integritymanifest

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"
)

// sha256Hex returns the lowercase hex sha256 of b.
func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// fixedClock returns a deterministic clock for tests.
func fixedClock() func() time.Time {
	return func() time.Time {
		return time.Date(2026, 12, 20, 0, 55, 12, 0, time.UTC)
	}
}

// errStorageDown is the synthetic object-store failure injected into
// MemoryObjectStore for fail-closed tests.
var errStorageDown = errors.New("bucket unreachable")
