package socialws

import (
	"context"
	"sync"
	"time"
)

// MemoryLimiter is an in-memory fixed-window counter matching v11
// SocialRateLimiter::incrementFixedWindow's INCR + first-increment EXPIRE
// semantics: the first increment in a window starts a windowSeconds TTL, every
// increment inside that window counts, and the window resets once windowSeconds
// elapse from that first increment. It is a test/local double only — not shared
// across processes — and must not be used to enforce limits in production.
type MemoryLimiter struct {
	mu      sync.Mutex
	now     func() time.Time
	windows map[string]memoryWindowState
}

type memoryWindowState struct {
	start time.Time
	count int
}

// NewMemoryLimiter returns a MemoryLimiter. now defaults to time.Now; tests may
// inject a controllable clock.
func NewMemoryLimiter(now func() time.Time) *MemoryLimiter {
	if now == nil {
		now = time.Now
	}
	return &MemoryLimiter{now: now, windows: make(map[string]memoryWindowState)}
}

// IncrementFixedWindow implements Limiter. The (domain, identity) key is
// "domain:identity", mirroring the v11 SocialRateLimiter key shape (the global
// cache prefix is a store concern, not this package's).
func (l *MemoryLimiter) IncrementFixedWindow(_ context.Context, domain, identity string, windowSeconds int) (int, error) {
	now := l.now()
	key := domain + ":" + identity
	window := time.Duration(windowSeconds) * time.Second

	l.mu.Lock()
	defer l.mu.Unlock()

	st := l.windows[key]
	if now.Sub(st.start) >= window {
		st = memoryWindowState{start: now}
	}
	st.count++
	l.windows[key] = st
	return st.count, nil
}

// Counts returns the current per-key counts, for test assertions only.
func (l *MemoryLimiter) Counts() map[string]int {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make(map[string]int, len(l.windows))
	for k, st := range l.windows {
		out[k] = st.count
	}
	return out
}
