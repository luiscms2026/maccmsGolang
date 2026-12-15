package sse

import (
	"context"
	"strings"
	"testing"
)

func newTestWindow() (*EventWindow, *MemStore) {
	store := NewMemStore()
	return NewWindow(store), store
}

func appendEvents(t *testing.T, w *EventWindow, channel string, ids ...int64) {
	t.Helper()
	appendEventsWindow(t, w, channel, DefaultWindowSize, ids...)
}

func appendEventsWindow(t *testing.T, w *EventWindow, channel string, windowSize int, ids ...int64) {
	t.Helper()
	ctx := context.Background()
	for _, id := range ids {
		ev := Event{ID: id, Channel: channel, Type: EventTypeDiagnosticTick, Data: map[string]any{"n": id}}
		if err := w.Append(ctx, ev, windowSize, DefaultWindowTTLSec); err != nil {
			t.Fatalf("Append(%d) error = %v", id, err)
		}
	}
}

func eventIDs(events []Event) []int64 {
	ids := make([]int64, len(events))
	for i, e := range events {
		ids[i] = e.ID
	}
	return ids
}

// TestWindowSinceReplayNoDupNoLoss asserts the G04 replay core: after three
// events are appended, a reconnect with Last-Event-ID = first id gets exactly
// the remaining events, in ascending order, with no duplicates and no gaps.
func TestWindowSinceReplayNoDupNoLoss(t *testing.T) {
	w, _ := newTestWindow()
	ctx := context.Background()
	appendEvents(t, w, "room:vod:1001", 10, 11, 12)

	res, err := w.Since(ctx, "room:vod:1001", 10)
	if err != nil {
		t.Fatalf("Since error = %v", err)
	}
	got := eventIDs(res.Events)
	want := []int64{11, 12}
	if len(got) != len(want) {
		t.Fatalf("Since(10) ids = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Since(10) ids = %v, want %v (no dup, no loss)", got, want)
		}
	}
	if res.ResyncRequired {
		t.Fatal("Since(10) ResyncRequired = true, want false (replay point inside window)")
	}
}

// TestWindowSinceFirstConnection asserts Last-Event-ID=0 returns the whole
// current window (a legal replay request, not an error input).
func TestWindowSinceFirstConnection(t *testing.T) {
	w, _ := newTestWindow()
	ctx := context.Background()
	appendEvents(t, w, "room:vod:1001", 5, 6, 7)

	res, err := w.Since(ctx, "room:vod:1001", 0)
	if err != nil {
		t.Fatalf("Since error = %v", err)
	}
	if got := eventIDs(res.Events); len(got) != 3 || got[0] != 5 || got[1] != 6 || got[2] != 7 {
		t.Fatalf("Since(0) ids = %v, want [5 6 7]", got)
	}
	if res.ResyncRequired {
		t.Fatal("Since(0) ResyncRequired = true, want false (no trim yet)")
	}
}

// TestWindowEvictionAndTrim asserts the window retention and trim marker: with
// windowSize=3, appending 5 events keeps only the latest 3 and records trim=2.
func TestWindowEvictionAndTrim(t *testing.T) {
	w, _ := newTestWindow()
	ctx := context.Background()

	appendEventsWindow(t, w, "room:vod:1001", 3, 1, 2, 3, 4, 5)

	res, err := w.Since(ctx, "room:vod:1001", 0)
	if err != nil {
		t.Fatalf("Since error = %v", err)
	}
	if got := eventIDs(res.Events); len(got) != 3 || got[0] != 3 || got[1] != 4 || got[2] != 5 {
		t.Fatalf("window after eviction = %v, want [3 4 5]", got)
	}
	if !res.ResyncRequired {
		t.Fatal("Since(0) ResyncRequired = false, want true (0 < trim=2)")
	}
}

// TestWindowResyncBoundary asserts the exact resync boundary: resync fires only
// when lastID is strictly below the trim marker, and not when it equals or
// exceeds it.
func TestWindowResyncBoundary(t *testing.T) {
	w, _ := newTestWindow()
	ctx := context.Background()

	// windowSize=3 -> after 5 appends trim=2.
	appendEventsWindow(t, w, "room:vod:1001", 3, 1, 2, 3, 4, 5)

	cases := []struct {
		lastID int64
		want   bool
	}{
		{0, true},  // 0 < 2
		{1, true},  // 1 < 2
		{2, false}, // 2 == 2: nothing lost (event 2 is the newest evicted)
		{3, false}, // 3 > 2
	}
	for _, tc := range cases {
		res, err := w.Since(ctx, "room:vod:1001", tc.lastID)
		if err != nil {
			t.Fatalf("Since(%d) error = %v", tc.lastID, err)
		}
		if res.ResyncRequired != tc.want {
			t.Errorf("Since(%d) ResyncRequired = %v, want %v", tc.lastID, res.ResyncRequired, tc.want)
		}
	}
}

// TestWindowPreservesDataPrecision asserts replay does not corrupt large
// integers in business payloads: a data value above 2^53 must survive the
// JSON window round-trip exactly (mirrors PHP json_decode preserving ints).
func TestWindowPreservesDataPrecision(t *testing.T) {
	w, _ := newTestWindow()
	ctx := context.Background()

	big := int64(1234567890123456789)
	ev := Event{ID: 1, Channel: "user:42", Type: EventTypeFollowCreated, Data: map[string]any{
		"from_uid": big,
		"mutual":   true,
	}}
	if err := w.Append(ctx, ev, DefaultWindowSize, DefaultWindowTTLSec); err != nil {
		t.Fatalf("Append error = %v", err)
	}

	res, err := w.Since(ctx, "user:42", 0)
	if err != nil {
		t.Fatalf("Since error = %v", err)
	}
	if len(res.Events) != 1 {
		t.Fatalf("Since events = %d, want 1", len(res.Events))
	}

	got := string(frame(res.Events[0]))
	if !strings.Contains(got, "1234567890123456789") {
		t.Fatalf("replayed frame lost integer precision: %q", got)
	}
	if strings.Contains(got, "1.2345678901234568") || strings.Contains(got, "e+18") {
		t.Fatalf("replayed frame float-corrupted the id: %q", got)
	}
}

// without an append the channel window (including the trim marker) is dropped.
func TestWindowTTLExpiry(t *testing.T) {
	clock := int64(1000)
	store := NewMemStoreWithClock(func() int64 { return clock })
	w := NewWindow(store)
	ctx := context.Background()

	appendEvents(t, w, "room:vod:1001", 1, 2)
	if res, _ := w.Since(ctx, "room:vod:1001", 0); len(res.Events) != 2 {
		t.Fatalf("before expiry events = %v, want 2", eventIDs(res.Events))
	}

	clock += DefaultWindowTTLSec // exactly at expiry boundary
	res, err := w.Since(ctx, "room:vod:1001", 0)
	if err != nil {
		t.Fatalf("Since after expiry error = %v", err)
	}
	if len(res.Events) != 0 || res.ResyncRequired {
		t.Fatalf("after expiry = %v (resync=%v), want empty window with no resync", eventIDs(res.Events), res.ResyncRequired)
	}
}
