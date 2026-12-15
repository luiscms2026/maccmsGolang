package sse

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

// stepStore records the order of the three publish steps and can be made to
// fail at a named step, to prove the three-step pipeline and its short-circuit.
type stepStore struct {
	Store
	steps  []string
	failAt string
}

func (s *stepStore) Sequence(ctx context.Context) (int64, error) {
	s.steps = append(s.steps, "sequence")
	if s.failAt == "sequence" {
		return 0, errors.New("valkey down")
	}
	return s.Store.Sequence(ctx)
}

func (s *stepStore) WindowAppend(ctx context.Context, channel string, ev Event, windowSize, ttlSec int) error {
	s.steps = append(s.steps, "window")
	if s.failAt == "window" {
		return errors.New("valkey down")
	}
	return s.Store.WindowAppend(ctx, channel, ev, windowSize, ttlSec)
}

func (s *stepStore) Publish(ctx context.Context, channel, payload string) error {
	s.steps = append(s.steps, "publish")
	if s.failAt == "publish" {
		return errors.New("valkey down")
	}
	return s.Store.Publish(ctx, channel, payload)
}

func TestPublishThreeStepOrder(t *testing.T) {
	inner := NewMemStore()
	rec := &stepStore{Store: inner}
	p := NewPublisher(rec, DefaultWindowSize, DefaultWindowTTLSec)
	ctx := context.Background()

	ev, err := p.Publish(ctx, "room:vod:1001", EventTypeChatMessageCreated, map[string]any{"content": "hi"})
	if err != nil {
		t.Fatalf("Publish error = %v", err)
	}
	if ev.ID != 1 {
		t.Fatalf("first published id = %d, want 1", ev.ID)
	}

	// The three steps ran in order: allocate id -> write window -> publish.
	if len(rec.steps) != 3 || rec.steps[0] != "sequence" || rec.steps[1] != "window" || rec.steps[2] != "publish" {
		t.Fatalf("step order = %v, want [sequence window publish]", rec.steps)
	}

	// The event landed in the replay window (id allocated before append).
	w := NewWindow(inner)
	res, err := w.Since(ctx, "room:vod:1001", 0)
	if err != nil {
		t.Fatalf("Since error = %v", err)
	}
	if len(res.Events) != 1 || res.Events[0].ID != 1 || res.Events[0].Type != EventTypeChatMessageCreated {
		t.Fatalf("window events = %+v, want single id=1 chat event", res.Events)
	}

	// The PUBLISH payload carries the same id/channel/type/data.
	pubs := inner.Published()
	if len(pubs) != 1 || pubs[0].Channel != "room:vod:1001" {
		t.Fatalf("published = %+v, want one room:vod:1001 message", pubs)
	}
	var decoded Event
	if err := json.Unmarshal([]byte(pubs[0].Payload), &decoded); err != nil {
		t.Fatalf("published payload is not JSON: %v", err)
	}
	if decoded.ID != 1 || decoded.Channel != "room:vod:1001" || decoded.Type != EventTypeChatMessageCreated {
		t.Fatalf("published payload = %+v, want id=1/room:vod:1001/chat", decoded)
	}
	if got := decoded.Data["content"]; got != "hi" {
		t.Fatalf("published data content = %v, want hi", got)
	}
}

func TestPublishMonotonicIDs(t *testing.T) {
	store := NewMemStore()
	p := NewPublisher(store, DefaultWindowSize, DefaultWindowTTLSec)
	ctx := context.Background()

	var prev int64
	for i := 0; i < 5; i++ {
		ev, err := p.Publish(ctx, "room:vod:1001", EventTypeDiagnosticTick, map[string]any{"i": i})
		if err != nil {
			t.Fatalf("Publish(%d) error = %v", i, err)
		}
		if ev.ID <= prev {
			t.Fatalf("publish ids not strictly increasing: %d then %d", prev, ev.ID)
		}
		prev = ev.ID
	}
}

func TestPublishInvalidInputConsumesNoID(t *testing.T) {
	store := NewMemStore()
	p := NewPublisher(store, DefaultWindowSize, DefaultWindowTTLSec)
	ctx := context.Background()

	if _, err := p.Publish(ctx, "room:unknownkind:1", EventTypeDiagnosticTick, nil); err == nil {
		t.Fatal("invalid channel: want error, got nil")
	} else if Code(err) != "" {
		t.Fatalf("invalid channel returned *Error code %q, want plain programming error", Code(err))
	}

	if _, err := p.Publish(ctx, "room:vod:1", "not.a.type", nil); err == nil {
		t.Fatal("invalid event type: want error, got nil")
	} else if Code(err) != "" {
		t.Fatalf("invalid event type returned *Error code %q, want plain programming error", Code(err))
	}

	// Neither rejected call consumed an id or wrote anything.
	ev, err := p.Publish(ctx, "room:vod:1", EventTypeDiagnosticTick, nil)
	if err != nil {
		t.Fatalf("valid publish error = %v", err)
	}
	if ev.ID != 1 {
		t.Fatalf("valid publish id = %d, want 1 (rejected calls must not consume ids)", ev.ID)
	}
	if pubs := store.Published(); len(pubs) != 1 {
		t.Fatalf("published messages = %d, want 1 (rejected calls must not publish)", len(pubs))
	}
}

func TestPublishDependencyFailure(t *testing.T) {
	for _, step := range []string{"sequence", "window", "publish"} {
		t.Run(step, func(t *testing.T) {
			rec := &stepStore{Store: NewMemStore(), failAt: step}
			p := NewPublisher(rec, DefaultWindowSize, DefaultWindowTTLSec)
			_, err := p.Publish(context.Background(), "room:vod:1001", EventTypeDiagnosticTick, nil)
			if got := Code(err); got != CodeDependencyUnavailable {
				t.Fatalf("Publish code = %q, want %q", got, CodeDependencyUnavailable)
			}
		})
	}

	// A failure at the window step must not broadcast (no half-written state).
	rec := &stepStore{Store: NewMemStore(), failAt: "window"}
	p := NewPublisher(rec, DefaultWindowSize, DefaultWindowTTLSec)
	_, _ = p.Publish(context.Background(), "room:vod:1001", EventTypeDiagnosticTick, nil)
	if len(rec.steps) != 2 || rec.steps[1] != "window" {
		t.Fatalf("window failure steps = %v, want [sequence window] (no publish)", rec.steps)
	}
}
