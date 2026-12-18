package ingest

import (
	"context"
	"sync"
	"time"
)

// RateLimiter is the injected fixed-window counter (v11 SocialRateLimiter).
// Assert consumes one slot for (domain, identity); when the count exceeds max
// (max > 0 and window > 0) — or the backend is unavailable (fail-closed, v11
// stage 19V-3) — it returns ErrTooManyRequests. max <= 0 or window <= 0 means
// no limit.
type RateLimiter interface {
	Assert(domain, identity string, max, windowSec int) error
}

// Buffer is the write boundary for the ingest slice. Production backs it with
// Valkey (the stat_session/stat_pv/stat_event buffers flushed by
// BufferFlushService out of band); MemoryStore backs tests. Writes are
// best-effort: v11 swallows buffer write failures (Log::error) and never fails
// the request, so the service ignores the returned error.
type Buffer interface {
	TouchSession(ctx context.Context, sessionID, source, deviceCategory, ipTruncated string) error
	LogPageview(ctx context.Context, sessionID, route, contentRef string) error
	LogEvent(ctx context.Context, sessionID, name, propertiesJSON string) error
}

// ServerMark is the injected Valkey boundary for the server-side pageview
// de-dup marks (`analytics:ss:<session>:<md5(route)>`) and the pending-browse
// confirmation marks (`analytics:pend:<session>`). Production wraps
// global.GVA_REDIS (a redis.UniversalClient) at wiring time; MemoryStore backs
// tests and local development. The failure direction of every operation is
// handled by the Service, never here: a mark write/read failure must not fail
// the request — the Service falls back to over-counting (宁可多记一次，不丢
// 真人首访), so these methods only surface the error for the Service to log.
type ServerMark interface {
	// Set writes key=1 with ttl (v11 Cache::set → SET key 1 EX ttl). The
	// server-track mark uses ServerMarkTTL.
	Set(ctx context.Context, key string, ttl time.Duration) error
	// Del removes key and reports how many live keys were removed (0 or 1).
	// An absent or already-expired key reports 0 (v11 DEL).
	Del(ctx context.Context, key string) (int64, error)
	// SetNX writes key=1 with ttl only when key is absent or expired; it
	// returns true when it wrote the key (the first confirmation) and false
	// when a live key already existed (v11 SET key 1 NX EX ttl).
	SetNX(ctx context.Context, key string, ttl time.Duration) (bool, error)
}

// noopServerMark drops every mark operation (used when no ServerMark is
// injected). Del reports 0 (never de-duped) and SetNX reports true (always the
// first confirmation), so the Service keeps the over-count direction on every
// path — never silently skipping a real pageview.
type noopServerMark struct{}

func (noopServerMark) Set(context.Context, string, time.Duration) error { return nil }
func (noopServerMark) Del(context.Context, string) (int64, error)       { return 0, nil }
func (noopServerMark) SetNX(context.Context, string, time.Duration) (bool, error) {
	return true, nil
}

// PageviewRecord is one buffered stat_pv entry (as observed by tests).
type PageviewRecord struct {
	SessionID  string
	Route      string
	ContentRef string
}

// SessionRecord is one buffered stat_session touch (as observed by tests).
type SessionRecord struct {
	SessionID      string
	Source         string
	DeviceCategory string
	IPTruncated    string
}

// EventRecord is one buffered stat_event entry (as observed by tests).
type EventRecord struct {
	SessionID      string
	Name           string
	PropertiesJSON string
}

// MemoryStore is an in-memory Buffer + RateLimiter. It is intended for tests
// and local development only; it is not shared across processes and must not
// be used to persist real data.
type MemoryStore struct {
	mu        sync.Mutex
	pageviews []PageviewRecord
	sessions  []SessionRecord
	events    []EventRecord
	windows   map[string]*rateWindow
	marks     map[string]markEntry
	failMark  error
	now       func() time.Time
}

type rateWindow struct {
	count int
	start time.Time
}

// markEntry is one ServerMark key with its Valkey expiry (v11 SET EX).
type markEntry struct {
	expiresAt time.Time
}

// NewMemoryStore returns an empty in-memory store with the real clock.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		windows: make(map[string]*rateWindow),
		marks:   make(map[string]markEntry),
		now:     time.Now,
	}
}

// Assert implements RateLimiter with an in-memory fixed window: the window
// opens at the first increment for (domain, identity) and lasts windowSec.
func (m *MemoryStore) Assert(domain, identity string, max, windowSec int) error {
	if max <= 0 || windowSec <= 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	key := domain + "\x00" + identity
	now := m.now()
	w := m.windows[key]
	if w == nil || now.Sub(w.start) >= time.Duration(windowSec)*time.Second {
		w = &rateWindow{start: now}
		m.windows[key] = w
	}
	w.count++
	if w.count > max {
		return ErrTooManyRequests
	}
	return nil
}

// TouchSession implements Buffer.
func (m *MemoryStore) TouchSession(_ context.Context, sessionID, source, deviceCategory, ipTruncated string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions = append(m.sessions, SessionRecord{
		SessionID:      sessionID,
		Source:         source,
		DeviceCategory: deviceCategory,
		IPTruncated:    ipTruncated,
	})
	return nil
}

// LogPageview implements Buffer.
func (m *MemoryStore) LogPageview(_ context.Context, sessionID, route, contentRef string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pageviews = append(m.pageviews, PageviewRecord{
		SessionID:  sessionID,
		Route:      route,
		ContentRef: contentRef,
	})
	return nil
}

// LogEvent implements Buffer.
func (m *MemoryStore) LogEvent(_ context.Context, sessionID, name, propertiesJSON string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, EventRecord{
		SessionID:      sessionID,
		Name:           name,
		PropertiesJSON: propertiesJSON,
	})
	return nil
}

// Set implements ServerMark. An absent or expired key is overwritten (v11 SET
// without NX).
func (m *MemoryStore) Set(_ context.Context, key string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failMark != nil {
		return m.failMark
	}
	m.ensureMarks()
	m.marks[key] = markEntry{expiresAt: m.now().Add(ttl)}
	return nil
}

// Del implements ServerMark: it removes key and reports 1 when a live key was
// removed, 0 when the key was absent or already expired (v11 DEL). Expired
// keys are lazily dropped, exactly as Valkey drops them at TTL.
func (m *MemoryStore) Del(_ context.Context, key string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failMark != nil {
		return 0, m.failMark
	}
	m.ensureMarks()
	e, ok := m.marks[key]
	if !ok {
		return 0, nil
	}
	delete(m.marks, key)
	if !e.expiresAt.After(m.now()) {
		return 0, nil
	}
	return 1, nil
}

// SetNX implements ServerMark: it writes key=1 with ttl only when the key is
// absent or expired, returning true when it wrote (the first confirmation).
func (m *MemoryStore) SetNX(_ context.Context, key string, ttl time.Duration) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failMark != nil {
		return false, m.failMark
	}
	m.ensureMarks()
	if e, ok := m.marks[key]; ok && e.expiresAt.After(m.now()) {
		return false, nil
	}
	m.marks[key] = markEntry{expiresAt: m.now().Add(ttl)}
	return true, nil
}

// SetServerMarkError makes every ServerMark operation fail with err (a Valkey
// outage simulation). Pass nil to restore normal operation. Tests use it to
// verify the over-count fallback paths.
func (m *MemoryStore) SetServerMarkError(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failMark = err
}

// ensureMarks lazily initializes the marks map so a zero-value MemoryStore is
// usable for mark operations.
func (m *MemoryStore) ensureMarks() {
	if m.marks == nil {
		m.marks = make(map[string]markEntry)
	}
}

// Pageviews returns a defensive copy of the buffered pageviews in write order.
func (m *MemoryStore) Pageviews() []PageviewRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]PageviewRecord(nil), m.pageviews...)
}

// Sessions returns a defensive copy of the buffered session touches in write
// order.
func (m *MemoryStore) Sessions() []SessionRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]SessionRecord(nil), m.sessions...)
}

// Events returns a defensive copy of the buffered events in write order.
func (m *MemoryStore) Events() []EventRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]EventRecord(nil), m.events...)
}

// PageviewCount returns the number of buffered pageviews.
func (m *MemoryStore) PageviewCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.pageviews)
}

// SessionCount returns the number of buffered session touches.
func (m *MemoryStore) SessionCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions)
}
