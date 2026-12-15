package sse

import (
	"context"
	"fmt"
)

// EventPublisher is the single business-side entry point for publishing SSE
// events (later task packs: chatroom, danmaku, follow, pm, notify all call
// this). It guarantees the three steps always happen together, so there is no
// half-written state where an event is broadcast but missing from the replay
// window, or in the window but not broadcast:
//
//  1. allocate a global monotonic id (Valkey INCR sse:seq),
//  2. write the event into the per-channel replay window,
//  3. PUBLISH to the channel's subscribers.
//
// Channel/event-type validation happens before the id is consumed: a format
// violation is a programming error (returned as a plain error, not an *Error),
// because the caller here is internal business code, not direct user input
// (mirroring v11's InvalidArgumentException vs ApiException split).
type EventPublisher struct {
	store        Store
	window       *EventWindow
	windowSize   int
	windowTTLSec int
}

// NewPublisher returns an EventPublisher backed by store with the given window
// retention. Pass DefaultWindowSize / DefaultWindowTTLSec for the task defaults
// (200 / 3600).
func NewPublisher(store Store, windowSize, windowTTLSec int) *EventPublisher {
	return &EventPublisher{
		store:        store,
		window:       NewWindow(store),
		windowSize:   windowSize,
		windowTTLSec: windowTTLSec,
	}
}

// Publish allocates an id, writes the window entry and broadcasts the event.
// It returns the published event (with its assigned id) so callers that do
// consume the id (e.g. audit) can use it.
func (p *EventPublisher) Publish(ctx context.Context, channel, eventType string, data map[string]any) (Event, error) {
	if !Registry.IsValidChannelFormat(channel) {
		return Event{}, fmt.Errorf("invalid sse channel: %s", channel)
	}
	if !Registry.IsValidEventType(eventType) {
		return Event{}, fmt.Errorf("invalid sse event type: %s", eventType)
	}

	id, err := p.store.Sequence(ctx)
	if err != nil {
		return Event{}, dependencyError(err)
	}

	ev := Event{ID: id, Channel: channel, Type: eventType, Data: data}

	if err := p.window.Append(ctx, ev, p.windowSize, p.windowTTLSec); err != nil {
		return Event{}, dependencyError(err)
	}

	payload, err := marshalPayload(ev)
	if err != nil {
		return Event{}, err
	}
	if err := p.store.Publish(ctx, channel, string(payload)); err != nil {
		return Event{}, dependencyError(err)
	}

	return ev, nil
}
