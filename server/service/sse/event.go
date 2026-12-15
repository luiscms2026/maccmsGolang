package sse

import (
	"bytes"
	"encoding/json"
)

// Event is one SSE event. ID is the global monotonic id (never per-channel),
// shared across all channels so a connection's single Last-Event-ID value can
// be compared across channels. Data is the business payload; it is marshalled
// to JSON exactly once when framed or written to the window/pub-sub.
type Event struct {
	ID      int64          `json:"id"`
	Channel string         `json:"channel"`
	Type    string         `json:"type"`
	Data    map[string]any `json:"data"`
}

// ReplayResult is EventWindow.Since's return: the in-window events newer than
// the given Last-Event-ID (ascending by id) plus whether the replay point has
// already rolled out of the window (resync required).
type ReplayResult struct {
	Events         []Event
	ResyncRequired bool
}

// marshalJSON renders v as compact JSON with HTML escaping disabled, matching
// v11's JSON_UNESCAPED_UNICODE|JSON_UNESCAPED_SLASHES (PHP json_encode never
// HTML-escapes <>&; Go's json.Marshal does, so we use an encoder with
// SetEscapeHTML(false)). The JSON decodes identically either way, but the wire
// bytes match v11.
func marshalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// marshalPayload renders the full event (id/channel/type/data) as the JSON used
// both for the window data hash and the Pub/Sub payload.
func marshalPayload(ev Event) ([]byte, error) {
	return marshalJSON(ev)
}

// unmarshalPayload decodes a window/pub-sub payload back into an Event. It uses
// json.Number for any Data values so large integers (e.g. an entity id in a
// business payload) survive the round-trip with full precision — Go's default
// map[string]any decode turns every number into float64, which corrupts ids
// above 2^53 (mirrors PHP json_decode preserving ints).
func unmarshalPayload(raw []byte) (Event, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var ev Event
	if err := dec.Decode(&ev); err != nil {
		return Event{}, err
	}
	return ev, nil
}
