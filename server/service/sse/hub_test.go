package sse

import (
	"context"
	"strings"
	"testing"
)

// scriptedSource returns the given batches in order, then reports exhaustion.
type scriptedSource struct {
	batches [][]Event
	idx     int
	closed  bool
}

func (s *scriptedSource) Poll(_ context.Context) ([]Event, error) {
	if s.idx >= len(s.batches) {
		return nil, nil
	}
	b := s.batches[s.idx]
	s.idx++
	return b, nil
}

func (s *scriptedSource) Close() error {
	s.closed = true
	return nil
}

// scriptedFactory is a SubscriptionSourceFactory that hands out scripted sources.
type scriptedFactory struct {
	batches [][]Event
	opened  *scriptedSource
}

func (f *scriptedFactory) Open(_ []string) (SubscriptionSource, error) {
	f.opened = &scriptedSource{batches: f.batches}
	return f.opened, nil
}

// advancingSource simulates the passage of time for the heartbeat/lifetime
// tests: each poll advances the shared clock by step seconds and returns no
// events (timeout).
type advancingSource struct {
	clock *int64
	step  int64
	polls int
}

func (s *advancingSource) Poll(_ context.Context) ([]Event, error) {
	if s.polls <= 0 {
		return nil, nil
	}
	s.polls--
	*s.clock += s.step
	return []Event{}, nil
}

func (s *advancingSource) Close() error { return nil }

type advancingFactory struct {
	clock *int64
	step  int64
	polls int
}

func (f *advancingFactory) Open(_ []string) (SubscriptionSource, error) {
	return &advancingSource{clock: f.clock, step: f.step, polls: f.polls}, nil
}

func newTestHub(store Store, node string, factory SubscriptionSourceFactory) *SseHub {
	h := NewHub(store, node, factory)
	h.newConnID = func() string { return "conn-test" }
	return h
}

func TestAuthorizeChannels(t *testing.T) {
	h := newTestHub(NewMemStore(), "node-a", &scriptedFactory{})

	alice := int64(42)
	bob := int64(7)

	// Anonymous subscription to any personal channel -> forbidden.
	if err := h.authorizeChannels([]string{"user:42"}, nil); Code(err) != CodeForbidden {
		t.Errorf("guest user:42 code = %q, want %q", Code(err), CodeForbidden)
	}
	// Subscribing another user's personal channel -> forbidden.
	if err := h.authorizeChannels([]string{"user:42"}, &bob); Code(err) != CodeForbidden {
		t.Errorf("bob->user:42 code = %q, want %q", Code(err), CodeForbidden)
	}
	// Own personal channel -> ok.
	if err := h.authorizeChannels([]string{"user:42"}, &alice); err != nil {
		t.Errorf("alice->user:42 error = %v, want nil", err)
	}
	// Public room channel for a guest -> ok.
	if err := h.authorizeChannels([]string{"room:vod:1001"}, nil); err != nil {
		t.Errorf("guest->room:vod:1001 error = %v, want nil", err)
	}
	// Mixed: own personal + public -> ok.
	if err := h.authorizeChannels([]string{"user:42", "room:vod:1001"}, &alice); err != nil {
		t.Errorf("alice mixed error = %v, want nil", err)
	}
	// Mixed with another user's personal channel -> forbidden.
	if err := h.authorizeChannels([]string{"user:42", "room:vod:1001"}, &bob); Code(err) != CodeForbidden {
		t.Errorf("bob mixed code = %q, want %q", Code(err), CodeForbidden)
	}
	// Empty channel list -> validation_failed.
	if err := h.authorizeChannels(nil, &alice); Code(err) != CodeValidationFailed {
		t.Errorf("empty channels code = %q, want %q", Code(err), CodeValidationFailed)
	}
	// Too many channels -> validation_failed.
	many := make([]string, MaxChannelsPerConnection+1)
	for i := range many {
		many[i] = "room:vod:1"
	}
	if err := h.authorizeChannels(many, nil); Code(err) != CodeValidationFailed {
		t.Errorf("too many channels code = %q, want %q", Code(err), CodeValidationFailed)
	}
	// Malformed channel -> validation_failed.
	if err := h.authorizeChannels([]string{"room:unknownkind:1"}, nil); Code(err) != CodeValidationFailed {
		t.Errorf("bad channel code = %q, want %q", Code(err), CodeValidationFailed)
	}
}

func TestStreamDisabled(t *testing.T) {
	store := NewMemStore()
	h := newTestHub(store, "node-a", &scriptedFactory{})
	sink := NewBufferSink()

	cfg := DefaultConfig()
	cfg.Enabled = false
	err := h.Stream(context.Background(), StreamRequest{Channels: []string{"room:vod:1001"}, Config: cfg}, sink)
	if got := Code(err); got != CodeSSEDisabled {
		t.Fatalf("Stream(disabled) code = %q, want %q", got, CodeSSEDisabled)
	}
	// No slot taken, no frames written.
	if n, _ := NewLimiter(store, "node-a").Count(context.Background(), 0); n != 0 {
		t.Fatalf("disabled stream took %d slots, want 0", n)
	}
	if sink.Body() != "" || sink.Status() != 200 {
		t.Fatalf("disabled stream wrote body/status: %q/%d", sink.Body(), sink.Status())
	}
}

func TestStreamForbiddenBeforeSlot(t *testing.T) {
	store := NewMemStore()
	h := newTestHub(store, "node-a", &scriptedFactory{})
	sink := NewBufferSink()

	err := h.Stream(context.Background(), StreamRequest{
		Channels:      []string{"user:42"},
		CurrentUserID: nil, // guest
		Config:        DefaultConfig(),
	}, sink)
	if got := Code(err); got != CodeForbidden {
		t.Fatalf("Stream(guest user:42) code = %q, want %q", got, CodeForbidden)
	}
	// Forbidden must not consume a connection slot.
	if n, _ := NewLimiter(store, "node-a").Count(context.Background(), 0); n != 0 {
		t.Fatalf("forbidden stream took %d slots, want 0", n)
	}
}

func TestStreamConnectionLimitExceeded(t *testing.T) {
	store := NewMemStore()
	limiter := NewLimiter(store, "node-a")
	ctx := context.Background()

	// Fill the single slot with an existing (live) connection.
	if ok, _ := limiter.Acquire(ctx, "existing", 3600, 1000, 1); !ok {
		t.Fatal("pre-fill Acquire failed")
	}

	h := newTestHub(store, "node-a", &scriptedFactory{})
	h.now = func() int64 { return 1000 }
	sink := NewBufferSink()

	cfg := DefaultConfig()
	cfg.MaxConnections = 1
	err := h.Stream(ctx, StreamRequest{Channels: []string{"room:vod:1001"}, Config: cfg}, sink)
	if got := Code(err); got != CodeSSEConnectionLimitExceeded {
		t.Fatalf("Stream(full) code = %q, want %q", got, CodeSSEConnectionLimitExceeded)
	}
}

func TestReplayFramesNoDupNoLoss(t *testing.T) {
	store := NewMemStore()
	w := NewWindow(store)
	appendEvents(t, w, "room:vod:1001", 10, 11, 12)

	h := newTestHub(store, "node-a", &scriptedFactory{})
	frames, err := h.replayFrames(context.Background(), []string{"room:vod:1001"}, 10)
	if err != nil {
		t.Fatalf("replayFrames error = %v", err)
	}
	if len(frames) != 2 {
		t.Fatalf("replayFrames(10) len = %d, want 2", len(frames))
	}
	want := []string{
		string(frame(Event{ID: 11, Channel: "room:vod:1001", Type: EventTypeDiagnosticTick, Data: map[string]any{"n": int64(11)}})),
		string(frame(Event{ID: 12, Channel: "room:vod:1001", Type: EventTypeDiagnosticTick, Data: map[string]any{"n": int64(12)}})),
	}
	for i := range want {
		if string(frames[i]) != want[i] {
			t.Fatalf("frame[%d] = %q, want %q", i, frames[i], want[i])
		}
	}
}

func TestReplayFramesResyncMarker(t *testing.T) {
	store := NewMemStore()
	w := NewWindow(store)
	// windowSize=3 -> after 5 appends trim=2, window keeps [3,4,5].
	for i := int64(1); i <= 5; i++ {
		if err := w.Append(context.Background(), Event{ID: i, Channel: "room:vod:1001", Type: EventTypeDiagnosticTick, Data: map[string]any{"n": i}}, 3, DefaultWindowTTLSec); err != nil {
			t.Fatalf("Append(%d) error = %v", i, err)
		}
	}

	h := newTestHub(store, "node-a", &scriptedFactory{})
	frames, err := h.replayFrames(context.Background(), []string{"room:vod:1001"}, 1)
	if err != nil {
		t.Fatalf("replayFrames error = %v", err)
	}
	if len(frames) != 4 {
		t.Fatalf("replayFrames(1) len = %d, want 4 (3 events + resync marker)", len(frames))
	}

	last := string(frames[len(frames)-1])
	if !strings.Contains(last, "event: system.resync_required\n") {
		t.Fatalf("last frame = %q, want event: system.resync_required", last)
	}
	if !strings.Contains(last, `"channel":"room:vod:1001"`) {
		t.Fatalf("resync marker data = %q, want channel room:vod:1001", last)
	}
	// The marker id equals the last replayed event's id (5), not the stale
	// Last-Event-ID (1).
	if !strings.HasPrefix(last, "id: 5\n") {
		t.Fatalf("resync marker id = %q, want id: 5", last)
	}
}

func TestStreamReplayWritesFrames(t *testing.T) {
	store := NewMemStore()
	w := NewWindow(store)
	appendEvents(t, w, "room:vod:1001", 10, 11, 12)

	h := newTestHub(store, "node-a", &scriptedFactory{})
	sink := NewBufferSink()
	lastID := int64(10)

	err := h.Stream(context.Background(), StreamRequest{
		Channels:    []string{"room:vod:1001"},
		LastEventID: &lastID,
		Config:      DefaultConfig(),
	}, sink)
	if err != nil {
		t.Fatalf("Stream error = %v", err)
	}
	body := sink.Body()
	if !strings.Contains(body, "id: 11\n") || !strings.Contains(body, "id: 12\n") {
		t.Fatalf("Stream replay body = %q, want id: 11 and id: 12", body)
	}
	if strings.Contains(body, "id: 10\n") {
		t.Fatalf("Stream replay duplicated event 10 (Last-Event-ID inclusive): %q", body)
	}
	// The slot was released on clean return.
	if n, _ := NewLimiter(store, "node-a").Count(context.Background(), 0); n != 0 {
		t.Fatalf("slot leak after clean Stream = %d, want 0", n)
	}
}

func TestStreamHeartbeatAndLifetime(t *testing.T) {
	store := NewMemStore()
	clock := int64(0)
	factory := &advancingFactory{clock: &clock, step: 15, polls: 100}

	h := newTestHub(store, "node-a", factory)
	h.now = func() int64 { return clock }

	cfg := DefaultConfig()
	cfg.HeartbeatSec = 15
	cfg.MaxLifetimeSec = 45

	sink := NewBufferSink()
	if err := h.Stream(context.Background(), StreamRequest{Channels: []string{"room:vod:1001"}, Config: cfg}, sink); err != nil {
		t.Fatalf("Stream error = %v", err)
	}

	// Three heartbeats (one per 15s of simulated silence), then lifetime cap.
	if got := strings.Count(sink.Body(), heartbeatFrame); got != 3 {
		t.Fatalf("heartbeat count = %d, want 3 (body=%q)", got, sink.Body())
	}
	if n, _ := NewLimiter(store, "node-a").Count(context.Background(), clock); n != 0 {
		t.Fatalf("slot leak after lifetime end = %d, want 0", n)
	}
}

func TestStreamWritesLiveEvents(t *testing.T) {
	store := NewMemStore()
	factory := &scriptedFactory{batches: [][]Event{
		{
			{ID: 20, Channel: "room:vod:1001", Type: EventTypeChatMessageCreated, Data: map[string]any{"content": "a"}},
			{ID: 21, Channel: "room:vod:1001", Type: EventTypeChatMessageCreated, Data: map[string]any{"content": "b"}},
		},
	}}

	h := newTestHub(store, "node-a", factory)
	sink := NewBufferSink()
	if err := h.Stream(context.Background(), StreamRequest{Channels: []string{"room:vod:1001"}, Config: DefaultConfig()}, sink); err != nil {
		t.Fatalf("Stream error = %v", err)
	}
	body := sink.Body()
	if !strings.Contains(body, "id: 20\n") || !strings.Contains(body, "id: 21\n") {
		t.Fatalf("live events body = %q, want id: 20 and id: 21", body)
	}
	if factory.opened == nil || !factory.opened.closed {
		t.Fatal("subscription source was not closed after the loop ended")
	}
}
