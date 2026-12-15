// Package gateway implements the D04 Meili gateway + breaker slice: the query
// path that decides whether a search uses Meilisearch, and the circuit breaker
// that turns consecutive Meili failures into a Valkey-held "open" state so the
// caller falls back to MySQL instead of hammering a dead index.
//
// The slice mirrors v11 MeiliBreaker (app/common/service/search/
// MeiliBreaker.php) and MeiliSearchGateway::search (MeiliSearchGateway.php:65):
//
//   - MeiliGateway.Search returns (result, ok); a nil result with ok=false means
//     "not enabled / breaker open / request failed" and the caller must fall
//     back to the MySQL path. It never returns an error and never panics —
//     every failure (config, breaker read, HTTP, Valkey accounting) is caught
//     inside, logged, and turned into ok=false. This is the v11 "失败隔离承诺".
//   - MeiliBreaker holds its state in Valkey only (no node-local state): the
//     failure counter and the open flag are runtime signals keyed by fixed
//     strings, never by the domain CacheKey scheme. A single Lua script
//     atomically does "INCR counter + arm TTL on first failure + trip open at
//     threshold", so concurrent failures cannot double-trip or lose a count.
//     During the cooldown the open flag exists, so IsOpen is true and the
//     gateway skips the request; a success only clears the failure counter, it
//     never releases the circuit early.
//
// The package is pure logic plus two small boundaries (Store, Client) and a
// Logger. Tests use an in-memory Store that simulates Valkey command semantics
// (including TTL expiry) and a counting Client; no real Valkey/Meili/network is
// touched. Wiring the production go-redis adapter and the SearchService caller
// is the integrator's job (issues.md D04 / R07: Meili 网关/熔断尚未接入).
package gateway

import (
	"context"
	"time"
)

// Breaker key names. These are fixed runtime-signal keys, deliberately not
// routed through the domain CacheKey scheme (v11 MeiliBreaker docblock: breaker
// state is a runtime signal, not invalidatable domain cache data).
const (
	failuresKey = "meili:breaker:failures"
	openKey     = "meili:breaker:open"
)

// RecordFailureLua is the Valkey Lua script that atomically converts a failure
// signal into breaker state, ported verbatim from v11 MeiliBreaker.php
// RECORD_FAILURE_LUA.
//
// KEYS[1] = failure counter key, KEYS[2] = open flag key, ARGV[1] = threshold,
// ARGV[2] = cooldown seconds. It increments the counter, arms a TTL on the
// first failure (so the counting window equals the cooldown and long-stale
// failures can never accumulate into a spurious trip), and once the counter
// reaches the threshold it sets the open flag with a cooldown TTL and clears
// the counter, returning 1; otherwise it returns 0.
const RecordFailureLua = `
local failures = redis.call('INCR', KEYS[1])
if failures == 1 then
    redis.call('EXPIRE', KEYS[1], ARGV[2])
end
if failures >= tonumber(ARGV[1]) then
    redis.call('SET', KEYS[2], '1', 'EX', ARGV[2])
    redis.call('DEL', KEYS[1])
    return 1
end
return 0
`

// Store is the Valkey boundary for the breaker. The production adapter wraps
// redis.UniversalClient (Eval / Exists / Del); tests use an in-memory
// implementation that reproduces Valkey command semantics with TTL expiry.
type Store interface {
	// Eval atomically runs script against keys with args and returns the
	// script's integer result. The breaker only ever passes RecordFailureLua,
	// so a real Valkey runs the INCR/EXPIRE/SET-EX/DEL sequence atomically.
	Eval(ctx context.Context, script string, keys []string, args ...any) (int64, error)
	// Exists reports whether key currently exists (its TTL, if any, has not
	// expired).
	Exists(ctx context.Context, key string) (bool, error)
	// Del removes key.
	Del(ctx context.Context, key string) error
}

// BreakerConfig mirrors config.meili.breaker_threshold / breaker_cooldown.
type BreakerConfig struct {
	// Threshold is the consecutive-failure count that trips the breaker.
	// Values < 1 are clamped to 1 (v11 max(1, (int) breaker_threshold)).
	Threshold int
	// Cooldown is how long the breaker stays open after tripping (and, by the
	// Lua script, how long the failure-counting window lasts). Values < 1s are
	// clamped to 1s (v11 max(1, (int) breaker_cooldown)).
	Cooldown time.Duration
}

// MeiliBreaker is the circuit breaker for the Meili query path. It owns no
// in-memory state: everything is read/written through Store (Valkey).
type MeiliBreaker struct {
	store           Store
	threshold       int
	cooldownSeconds int64
}

// NewBreaker returns a MeiliBreaker backed by store with cfg clamped to the v11
// bounds (threshold >= 1, cooldown >= 1s).
func NewBreaker(store Store, cfg BreakerConfig) *MeiliBreaker {
	threshold := cfg.Threshold
	if threshold < 1 {
		threshold = 1
	}
	cooldown := cfg.Cooldown
	if cooldown < time.Second {
		cooldown = time.Second
	}
	return &MeiliBreaker{
		store:           store,
		threshold:       threshold,
		cooldownSeconds: int64(cooldown / time.Second),
	}
}

// IsOpen reports whether the breaker is currently open (the open flag exists in
// Valkey). It returns true throughout the cooldown window because the flag
// carries an EX=cooldown TTL; once that TTL expires the flag disappears and the
// breaker is closed again — success never shortens the window.
func (b *MeiliBreaker) IsOpen(ctx context.Context) (bool, error) {
	return b.store.Exists(ctx, openKey)
}

// RecordSuccess clears the consecutive-failure counter. It deliberately does
// not touch the open flag: while the breaker is open no request is actually
// made, so a "success" cannot release the circuit early (v11 MeiliBreaker
// docblock). The open flag is released only by its cooldown TTL expiring.
func (b *MeiliBreaker) RecordSuccess(ctx context.Context) error {
	return b.store.Del(ctx, failuresKey)
}

// RecordFailure records one failed Meili request. It returns true when this
// call just tripped the breaker from closed to open (the caller may use that to
// log the transition). The counter increment and the threshold trip happen in a
// single Lua script so concurrent failures cannot double-trip.
func (b *MeiliBreaker) RecordFailure(ctx context.Context) (bool, error) {
	tripped, err := b.store.Eval(
		ctx,
		RecordFailureLua,
		[]string{failuresKey, openKey},
		b.threshold,
		b.cooldownSeconds,
	)
	if err != nil {
		return false, err
	}
	return tripped == 1, nil
}
