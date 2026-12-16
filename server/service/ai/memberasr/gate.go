package memberasr

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// Gate reserves and releases a member's in-flight transcription slot (v11
// MemberAsrConcurrencyGate). Acquire must run before the audio is read into
// memory (issue #2008); Release is best-effort and never fails a request (the
// key's TTL self-heals an abandoned slot).
type Gate interface {
	// Acquire reserves one slot. At/above the limit it returns ErrBusy (429);
	// a Valkey failure returns ErrDependencyUnavailable (503, fail closed).
	Acquire(ctx context.Context, userID int64) error
	// Release frees the slot; failures are swallowed (count self-heals by TTL).
	Release(ctx context.Context, userID int64)
}

const (
	// gateKeyPrefix mirrors MemberAsrConcurrencyGate::KEY_PREFIX.
	gateKeyPrefix = "ai_asr:inflight:"
	// gateTTLSeconds is 300 seconds, longer than the upstream total timeout
	// (120s) so an abandoned slot self-heals (v11 KEY_TTL).
	gateTTLSeconds = 300
)

// gateAcquireLua mirrors MemberAsrConcurrencyGate::ACQUIRE_LUA: INCR the
// per-member counter, set the TTL on the first hit, and — when the count
// exceeds the limit — DECR back and report 0 (busy). It is a single atomic
// server-side command, so concurrent calls cannot overshoot the limit.
const gateAcquireLua = `
local count = redis.call('INCR', KEYS[1])
if count == 1 then
    redis.call('EXPIRE', KEYS[1], tonumber(ARGV[2]))
end
if count > tonumber(ARGV[1]) then
    redis.call('DECR', KEYS[1])
    return 0
end
return 1
`

// gateReleaseLua mirrors MemberAsrConcurrencyGate::RELEASE_LUA: DECR and
// delete the key once the count reaches zero.
const gateReleaseLua = `
local count = redis.call('DECR', KEYS[1])
if count <= 0 then
    redis.call('DEL', KEYS[1])
    return 0
end
return count
`

// ValkeyGate implements Gate over a go-redis UniversalClient (single node,
// cluster or failover) with the v11 Lua scripts. The limit is read via a
// provider so the integrator can resolve the (clamped) asr_concurrency config
// per call; a nil provider defaults to the v11 default concurrency 2. A nil
// client fails closed on Acquire (503 dependency_unavailable) instead of
// panicking.
type ValkeyGate struct {
	client redis.UniversalClient
	limit  func() int
	ttl    time.Duration
}

// NewValkeyGate returns a ValkeyGate over client. limit supplies the raw
// config.ai.asr_concurrency (clamped to [1,20] via clampConcurrency); nil
// defaults to 2.
func NewValkeyGate(client redis.UniversalClient, limit func() int) *ValkeyGate {
	if limit == nil {
		limit = func() int { return 2 }
	}
	return &ValkeyGate{client: client, limit: limit, ttl: gateTTLSeconds * time.Second}
}

// Acquire implements Gate.
func (g *ValkeyGate) Acquire(ctx context.Context, userID int64) error {
	if g.client == nil {
		return ErrDependencyUnavailable
	}
	limit := clampConcurrency(g.limit())
	key := gateKeyPrefix + strconv.FormatInt(userID, 10)
	res, err := g.client.Eval(ctx, gateAcquireLua, []string{key}, limit, gateTTLSeconds).Int()
	if err != nil {
		return ErrDependencyUnavailable
	}
	if res != 1 {
		return ErrBusy
	}
	return nil
}

// Release implements Gate. A Valkey error is swallowed (the TTL self-heals).
func (g *ValkeyGate) Release(ctx context.Context, userID int64) {
	if g.client == nil {
		return
	}
	key := gateKeyPrefix + strconv.FormatInt(userID, 10)
	_ = g.client.Eval(ctx, gateReleaseLua, []string{key}).Err()
}

// clampConcurrency mirrors MemberAsrConcurrencyGate::limit():
// max(1, min(20, n)) — the default (unset) value 2 comes from the caller.
func clampConcurrency(n int) int {
	if n < 1 {
		return 1
	}
	if n > 20 {
		return 20
	}
	return n
}

// MemoryGate is an in-memory Gate for tests and local development. It
// faithfully emulates the acquire/release semantics the Valkey adapter must
// provide (per-member counter, busy above the limit, release back to zero
// deletes the slot), so the service's interaction with the gate — including
// the busy rejection and the release-on-every-path behaviour — is exercised
// without a Valkey instance. It is not shared across processes and must not be
// used to persist real data.
type MemoryGate struct {
	mu       sync.Mutex
	limit    int
	inflight map[int64]int
}

// NewMemoryGate returns a MemoryGate with the given (unclamped) concurrency
// limit, clamped to [1,20] like the production adapter.
func NewMemoryGate(limit int) *MemoryGate {
	return &MemoryGate{limit: clampConcurrency(limit), inflight: make(map[int64]int)}
}

// Acquire implements Gate.
func (g *MemoryGate) Acquire(_ context.Context, userID int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.inflight[userID] >= g.limit {
		return ErrBusy
	}
	g.inflight[userID]++
	return nil
}

// Release implements Gate. Releasing an un-held slot is a no-op (never
// negative), mirroring the Lua DECR-and-delete-at-zero.
func (g *MemoryGate) Release(_ context.Context, userID int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := g.inflight[userID]
	if n <= 0 {
		return
	}
	n--
	if n == 0 {
		delete(g.inflight, userID)
		return
	}
	g.inflight[userID] = n
}

// current reports the in-flight count for userID (test/observability helper).
func (g *MemoryGate) current(userID int64) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.inflight[userID]
}

// failClosedGate rejects every acquisition when no gate is wired (fail closed:
// no unguarded concurrency).
type failClosedGate struct{}

func (failClosedGate) Acquire(context.Context, int64) error { return ErrDependencyUnavailable }
func (failClosedGate) Release(context.Context, int64)       {}
