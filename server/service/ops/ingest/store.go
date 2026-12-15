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
	now       func() time.Time
}

type rateWindow struct {
	count int
	start time.Time
}

// NewMemoryStore returns an empty in-memory store with the real clock.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		windows: make(map[string]*rateWindow),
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
