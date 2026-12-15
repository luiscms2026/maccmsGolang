package sse

import (
	"context"
	"errors"
	"testing"
)

// failingWindowStore fails only WindowSince, modeling a Valkey outage during
// Last-Event-ID replay.
type failingWindowStore struct {
	Store
	err error
}

func (s *failingWindowStore) WindowSince(context.Context, string, int64) ([]Event, int64, error) {
	return nil, 0, s.err
}

// recordingSink records whether Start was called.
type recordingSink struct {
	started bool
	writes  int
}

func (s *recordingSink) Start(int, map[string]string) error {
	s.started = true
	return nil
}

func (s *recordingSink) Write([]byte) error {
	s.writes++
	return nil
}

// failingWriteSink fails every frame write, modeling a client disconnect.
type failingWriteSink struct {
	failAt int
	writes int
}

func (s *failingWriteSink) Start(int, map[string]string) error { return nil }

func (s *failingWriteSink) Write([]byte) error {
	s.writes++
	if s.writes >= s.failAt {
		return errors.New("broken pipe")
	}
	return nil
}

func TestStreamReplayDependencyFailureBeforeHeaders(t *testing.T) {
	store := &failingWindowStore{Store: NewMemStore(), err: errors.New("valkey down")}
	h := newTestHub(store, "node-a", &scriptedFactory{})
	sink := &recordingSink{}
	lastID := int64(10)

	err := h.Stream(context.Background(), StreamRequest{
		Channels:    []string{"room:vod:1001"},
		LastEventID: &lastID,
		Config:      DefaultConfig(),
	}, sink)
	if got := Code(err); got != CodeDependencyUnavailable {
		t.Fatalf("Stream replay failure code = %q, want %q", got, CodeDependencyUnavailable)
	}
	if sink.started {
		t.Fatal("sink.Start was called before replay resolved; a dependency failure must map to 503, not a committed 200 stream")
	}
	if n, _ := NewLimiter(store, "node-a").Count(context.Background(), 0); n != 0 {
		t.Fatalf("lease leaked after replay failure: count = %d", n)
	}
}

func TestStreamStopsOnWriteErrorAndReleasesLease(t *testing.T) {
	store := NewMemStore()
	factory := &scriptedFactory{batches: [][]Event{
		{{ID: 20, Channel: "room:vod:1001", Type: EventTypeDiagnosticTick, Data: map[string]any{"n": 20}}},
	}}
	h := newTestHub(store, "node-a", factory)
	h.now = func() int64 { return 1000 }
	sink := &failingWriteSink{failAt: 1}

	_ = h.Stream(context.Background(), StreamRequest{
		Channels: []string{"room:vod:1001"},
		Config:   DefaultConfig(),
	}, sink)
	if sink.writes != 1 {
		t.Fatalf("writes = %d, want 1 (loop must stop at first write error)", sink.writes)
	}
	if n, _ := NewLimiter(store, "node-a").Count(context.Background(), 1000); n != 0 {
		t.Fatalf("lease leaked after sink write failure: count = %d", n)
	}
}
