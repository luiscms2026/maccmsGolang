package assistant

import (
	"context"
	"strconv"
	"sync"
	"time"
)

// RateLimiter is the per-admin fixed-window boundary (v11
// SocialRateLimiter::assert). Assert increments the (domain, identity) counter
// and rejects with 429 too_many_requests (carrying a Retry-After) once the
// count exceeds max within windowSeconds. The production SocialRateLimiter
// fails closed: a Valkey failure also surfaces as too_many_requests (429,
// Retry-After), never dependency_unavailable (503) — matching v11's
// "Valkey unavailable = already over limit" ruling. max <= 0 or
// windowSeconds <= 0 means "unlimited" (no counting, no rejection). Production
// wires the shared SocialRateLimiter; MemoryRateLimiter below backs tests and
// local dev.
type RateLimiter interface {
	Assert(ctx context.Context, domain, identity string, max, windowSeconds int) error
}

// adminIdentity builds the per-admin subject key (v11 'a:' . adminId).
func adminIdentity(adminID int64) string {
	return "a:" + strconv.FormatInt(adminID, 10)
}

// windowEntry is one (domain, identity) fixed window: the unix-second at which
// the current window started (its first call) and the running count.
type windowEntry struct {
	start int64
	count int64
}

// MemoryRateLimiter is an in-memory RateLimiter for tests and local dev only; it
// must not be used to persist real rate-limit state. A mutex makes the
// read-check-increment atomic. Windows are anchored at the first call of the
// window (v11 INCR + first-hit EXPIRE): a fresh window always starts from zero
// and expires windowSeconds after that anchor, so a burst never leaks across a
// wall-clock minute boundary. Expired windows are lazily replaced on the next
// assert for the same (domain, identity) key.
type MemoryRateLimiter struct {
	mu      sync.Mutex
	windows map[string]*windowEntry
	now     func() time.Time
}

// NewMemoryRateLimiter returns an empty in-memory limiter with now = time.Now.
func NewMemoryRateLimiter() *MemoryRateLimiter {
	return &MemoryRateLimiter{
		windows: make(map[string]*windowEntry),
		now:     time.Now,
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

// Assert implements RateLimiter: INCR-then-compare over a first-call anchored
// fixed window (v11 SocialRateLimiter::assert). count > max → 429 with
// Retry-After = the remaining seconds of the current window (≥1).
func (m *MemoryRateLimiter) Assert(_ context.Context, domain, identity string, max, windowSeconds int) error {
	if max <= 0 || windowSeconds <= 0 {
		return nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.nowFn().Unix()
	key := domain + ":" + identity

	entry, ok := m.windows[key]
	if !ok || now >= entry.start+int64(windowSeconds) {
		entry = &windowEntry{start: now}
		m.windows[key] = entry
	}
	entry.count++
	if entry.count > int64(max) {
		remaining := entry.start + int64(windowSeconds) - now
		if remaining < 1 {
			remaining = 1
		}
		return &Error{Code: CodeTooManyRequests, RetryAfter: time.Duration(remaining) * time.Second}
	}
	return nil
}
