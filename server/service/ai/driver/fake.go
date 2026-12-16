package driver

import "context"

// FakeDriver is the in-memory AiDriverInterface / StreamingDriverInterface
// stand-in (v11 FakeAiDriver). Tests bind it instead of the production client
// so no real outbound call is ever made, and it records every request it
// receives for shape assertions. A zero FakeDriver returns an empty Result and
// nil error; set Result / Err / StreamEvents / StreamErr to script a scenario.
//
// FakeDriver is not concurrency-safe: tests drive it single-threaded. It is a
// test stand-in and must never be used to persist or send anything.
type FakeDriver struct {
	// Result is returned by Complete (and by Stream after its events) when the
	// corresponding error is nil.
	Result Result
	// Err is returned by Complete when non-nil.
	Err error
	// StreamErr is returned by Stream when non-nil (before any event).
	StreamErr error
	// StreamEvents is the event sequence Stream delivers before returning.
	StreamEvents []Event

	// Calls records every Complete request, in order.
	Calls []Request
	// StreamCalls records every Stream request, in order.
	StreamCalls []Request
}

// Complete implements Driver. It records the request and returns the configured
// result or error; it never sends anything.
func (f *FakeDriver) Complete(_ context.Context, req Request) (Result, error) {
	f.Calls = append(f.Calls, req)
	if f.Err != nil {
		return Result{}, f.Err
	}
	return f.Result, nil
}

// Stream implements StreamingDriver. It records the request, returns StreamErr
// if set, then delivers StreamEvents to onEvent in order and returns Result. An
// onEvent error aborts the delivery and is returned unchanged.
func (f *FakeDriver) Stream(_ context.Context, req Request, onEvent func(Event) error) (Result, error) {
	f.StreamCalls = append(f.StreamCalls, req)
	if f.StreamErr != nil {
		return Result{}, f.StreamErr
	}
	for _, ev := range f.StreamEvents {
		if onEvent != nil {
			if err := onEvent(ev); err != nil {
				return Result{}, err
			}
		}
	}
	return f.Result, nil
}

// DefaultStreamEvents builds the canonical fake stream sequence for r: one
// text_delta carrying the whole text (if non-empty), one usage event carrying
// the token count, and a terminal done event carrying the finish reason. It is a
// convenience for tests that only need a well-formed stream.
func DefaultStreamEvents(r Result) []Event {
	events := make([]Event, 0, 3)
	if r.Text != "" {
		events = append(events, Event{Type: EventTextDelta, Text: r.Text})
	}
	events = append(events, Event{Type: EventUsage, OutputTokens: r.OutputTokens})
	events = append(events, Event{Type: EventDone, FinishReason: r.FinishReason})
	return events
}

var _ Driver = (*FakeDriver)(nil)
var _ StreamingDriver = (*FakeDriver)(nil)
