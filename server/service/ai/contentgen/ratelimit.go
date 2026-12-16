package contentgen

import (
	"context"
	"strconv"
	"sync"
	"time"
)

// RateLimiter is the per-admin fixed-window boundary (v11
// SocialRateLimiter::assert). Assert increments the (domain, identity) counter
// and rejects with 429 too_many_requests (carrying a Retry-After) once the
// count exceeds max within windowSeconds; a Valkey failure fails closed with
// dependency_unavailable (503). max <= 0 or windowSeconds <= 0 means
// "unlimited" (no counting, no rejection). Production wires the shared
// SocialRateLimiter; MemoryRateLimiter below backs tests and local dev.
type RateLimiter interface {
	Assert(ctx context.Context, domain, identity string, max, windowSeconds int) error
}

// adminIdentity builds the per-admin subject key (v11 'a:' . adminId).
func adminIdentity(adminID int64) string {
	return "a:" + strconv.FormatInt(adminID, 10)
}

// MemoryRateLimiter is an in-memory RateLimiter for tests and local dev only; it
// must not be used to persist real rate-limit state. A mutex makes the
// read-check-increment atomic, and the window index is embedded in the key so a
// fresh window always starts from zero. Keys are garbage-collected when their
// window index is superseded.
type MemoryRateLimiter struct {
	mu     sync.Mutex
	counts map[string]int64
	now    func() time.Time
}

// NewMemoryRateLimiter returns an empty in-memory limiter with now = time.Now.
func NewMemoryRateLimiter() *MemoryRateLimiter {
	return &MemoryRateLimiter{
		counts: make(map[string]int64),
		now:    time.Now,
	}
}

// SetNow overrides the limiter's clock. Test helper.
func (m *MemoryRateLimiter) SetNow(now func() time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if now == nil {
		now = time.Now
	}
	m.now = now
}

func (m *MemoryRateLimiter) nowFn() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

// Assert implements RateLimiter: fixed-window INCR-then-compare (v11
// SocialRateLimiter::assert). count > max → 429 with Retry-After = the
// remaining seconds of the current window (≥1).
func (m *MemoryRateLimiter) Assert(_ context.Context, domain, identity string, max, windowSeconds int) error {
	if max <= 0 || windowSeconds <= 0 {
		return nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.nowFn().Unix()
	idx := now / int64(windowSeconds)
	key := domain + ":" + identity + ":" + strconv.FormatInt(idx, 10)

	// GC the previous window's entry for this domain:identity once the index
	// moves forward (keeps the map bounded in long-running dev/tests).
	m.pruneLocked(domain, identity, idx)

	m.counts[key]++
	if m.counts[key] > int64(max) {
		remaining := int64(windowSeconds) - (now % int64(windowSeconds))
		if remaining < 1 {
			remaining = 1
		}
		return &Error{Code: CodeTooManyRequests, RetryAfter: time.Duration(remaining) * time.Second}
	}
	return nil
}

// pruneLocked drops stale window entries for (domain, identity) whose index
// differs from currentIdx. Callers must hold m.mu.
func (m *MemoryRateLimiter) pruneLocked(domain, identity string, currentIdx int64) {
	prefix := domain + ":" + identity + ":"
	for key := range m.counts {
		if len(key) < len(prefix) || key[:len(prefix)] != prefix {
			continue
		}
		idxStr := key[len(prefix):]
		if idxStr == strconv.FormatInt(currentIdx, 10) {
			continue
		}
		delete(m.counts, key)
	}
}
