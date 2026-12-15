package sse

import "context"

// EventWindow is the per-channel recent-event window used for Last-Event-ID
// replay. All state lives in the Store (Valkey in production), never in process
// memory: A node's published events are visible to a B node's replay reads
// through the store, not through any shared process state. The window is
// cache-natured and may be dropped (TTL expiry); the authoritative data lives
// in the business tables (MySQL).
//
// Per channel the store keeps three pieces of state (mirroring v11
// EventWindow): an ordered index (sorted set), the payload hash, and a trim
// marker recording the highest id evicted so far. `Since` derives
// ResyncRequired from "the trim marker exists and lastID < trim", i.e. the
// replay point has already rolled out of the window.
type EventWindow struct {
	store Store
}

// NewWindow returns an EventWindow backed by store.
func NewWindow(store Store) *EventWindow {
	return &EventWindow{store: store}
}

// Append writes ev into its channel's window, trimming to windowSize entries
// and refreshing the TTL to ttlSec seconds.
func (w *EventWindow) Append(ctx context.Context, ev Event, windowSize, ttlSec int) error {
	if err := w.store.WindowAppend(ctx, ev.Channel, ev, windowSize, ttlSec); err != nil {
		return dependencyError(err)
	}
	return nil
}

// Since returns the window entries with id > lastID in ascending order and
// whether the replay point has rolled out of the window (resync required).
func (w *EventWindow) Since(ctx context.Context, channel string, lastID int64) (ReplayResult, error) {
	events, trim, err := w.store.WindowSince(ctx, channel, lastID)
	if err != nil {
		return ReplayResult{}, dependencyError(err)
	}
	return ReplayResult{
		Events:         events,
		ResyncRequired: trim > 0 && lastID < trim,
	}, nil
}
