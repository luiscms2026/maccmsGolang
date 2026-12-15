// Package nonce implements the D17 「OpenAPI 签名 nonce 一次性消费」 slice:
// the OpenApiNonceGuard that atomically consumes an HMAC-signed request's
// nonce via Valkey `SET NX EX`, so a replayed nonce (within the TTL window)
// is rejected with the machine code `open_app_nonce_replayed` (401).
//
// The key is `openapi:nonce:{app_key}:{nonce}` with TTL 600s (spec
// reference/domains/17-open.md §A2/§D). The invariant "nonce TTL ≥ 2× the
// timestamp window (±300s)" must hold, otherwise two requests carrying the
// same nonce but timestamps at opposite edges of the window could both pass —
// the earlier nonce would have already expired by the time the replay arrives.
// That argument is documented in OpenApiAuthMiddleware.php:52-78 and locked by
// TestTTLAtLeastTwoTimesWindow.
//
// Persistence is expressed through the Store interface so the guard is
// testable without a live Valkey; RedisStore in redis.go wires the real
// `SET NX EX` via go-redis v9's SetNX, which emits a single atomic command
// (no read-then-write race).
package nonce

import (
	"context"
	"errors"
	"time"
)

// Constants mirroring v11 OpenApiAuthMiddleware (app/common/middleware/
// OpenApiAuthMiddleware.php) and the D17 spec §D.
const (
	// KeyPrefix is the nonce key prefix. The full key is
	// `openapi:nonce:{app_key}:{nonce}`, so the nonce namespace is isolated per
	// app_key (spec §D 并发/隔离).
	KeyPrefix = "openapi:nonce:"

	// TTL is the nonce retention (600s). It must be ≥ 2× TimeWindow — see
	// TestTTLAtLeastTwoTimesWindow for the replay-gap argument.
	TTL = 600 * time.Second

	// TimeWindow is the ± timestamp tolerance (300s) the auth middleware
	// accepts before the nonce check (spec §A2 / §D).
	TimeWindow = 300 * time.Second
)

// CodeNonceReplayed is the v11 ErrorCode machine string for a replayed nonce
// (reference/raw/errors.tsv:655, OpenAppNonceReplayed → 401).
const CodeNonceReplayed = "open_app_nonce_replayed"

// ErrNonceReplayed is returned by Guard.Consume when the nonce was already
// consumed (SET NX returned false). It is returned directly (unwrapped) so
// callers can use errors.Is.
var ErrNonceReplayed = errors.New("nonce: open_app_nonce_replayed")

// Code returns the v11 machine code for err, or "" when err is not this
// package's replay error (possibly wrapped). It is the assertion hook for
// tests and the HTTP adapter.
func Code(err error) string {
	if errors.Is(err, ErrNonceReplayed) {
		return CodeNonceReplayed
	}
	return ""
}

// Key builds the nonce key for the given app_key and nonce. The stored value
// is irrelevant; only the key's existence gates the SET NX EX.
func Key(appKey, nonce string) string {
	return KeyPrefix + appKey + ":" + nonce
}

// Store is the persistence boundary for the nonce guard. A Valkey adapter
// implements it with an atomic `SET key value NX EX ttl`; the test suite backs
// it with an in-memory map. ok reports whether the key was newly set by this
// call (true = first consumption, false = the key already existed = replay).
type Store interface {
	// SetNXEX atomically sets key=value only if key does not exist, expiring
	// after ttl. ok is true when the key was set by this call.
	SetNXEX(ctx context.Context, key, value string, ttl time.Duration) (ok bool, err error)
}

// Guard implements the v11 OpenApiNonceGuard::consume decision (spec §D): one
// atomic SET NX EX per (app_key, nonce); the first call passes and any later
// call within TTL returns ErrNonceReplayed. Store errors (e.g. Valkey
// unavailable) are propagated unchanged so the HTTP adapter can map them to
// `dependency_unavailable` (503, spec §E) — the guard never downgrades them.
type Guard struct {
	store Store
}

// New returns a Guard backed by store.
func New(store Store) *Guard {
	return &Guard{store: store}
}

// Consume atomically consumes the nonce for appKey. It returns nil the first
// time the pair is seen and ErrNonceReplayed on any subsequent call while the
// TTL has not elapsed.
func (g *Guard) Consume(ctx context.Context, appKey, nonce string) error {
	ok, err := g.store.SetNXEX(ctx, Key(appKey, nonce), "1", TTL)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNonceReplayed
	}
	return nil
}
