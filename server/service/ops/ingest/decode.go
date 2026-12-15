package ingest

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"
)

// Top-level key whitelists (v11 Analytics controller array_diff_key).
var (
	pvAllowedKeys = map[string]bool{
		"session_id": true, "route": true, "content_ref": true, "source": true,
	}
	heartbeatAllowedKeys = map[string]bool{
		"session_id": true, "route": true,
	}
	eventsAllowedKeys = map[string]bool{
		"session_id": true, "events": true,
	}
)

// RouteMaxRunes is the route length cap (v11 AnalyticsPvValidate route.max:255).
const RouteMaxRunes = 255

// ContentRefMaxRunes / SourceMaxRunes are the optional-field caps (v11
// AnalyticsPvValidate content_ref.max:100 / source.max:100).
const (
	ContentRefMaxRunes = 100
	SourceMaxRunes     = 100
)

// DecodePV strictly decodes a `POST /api/pv` body: it must be a JSON object
// whose keys are within {session_id, route, content_ref, source}; session_id,
// when present, must match the `^[0-9a-f]{32}$` pattern; route is required
// (non-empty, <= 255 runes); content_ref/source are optional strings (<= 100
// runes). Every rejection maps to validation_failed.
func DecodePV(raw json.RawMessage) (PVRequest, error) {
	obj, err := decodeObject(raw)
	if err != nil {
		return PVRequest{}, ErrNotObject
	}
	if err := rejectUnknownKeys(obj, pvAllowedKeys); err != nil {
		return PVRequest{}, err
	}

	sessionID, err := optionalSessionID(obj)
	if err != nil {
		return PVRequest{}, err
	}
	route, err := requiredRoute(obj)
	if err != nil {
		return PVRequest{}, err
	}
	contentRef, err := optionalField(obj, "content_ref", ContentRefMaxRunes)
	if err != nil {
		return PVRequest{}, err
	}
	source, err := optionalField(obj, "source", SourceMaxRunes)
	if err != nil {
		return PVRequest{}, err
	}

	return PVRequest{SessionID: sessionID, Route: route, ContentRef: contentRef, Source: source}, nil
}

// DecodeHeartbeat strictly decodes a `POST /api/heartbeat` body: same shape
// rules as DecodePV but the whitelist is only {session_id, route}.
func DecodeHeartbeat(raw json.RawMessage) (HeartbeatRequest, error) {
	obj, err := decodeObject(raw)
	if err != nil {
		return HeartbeatRequest{}, ErrNotObject
	}
	if err := rejectUnknownKeys(obj, heartbeatAllowedKeys); err != nil {
		return HeartbeatRequest{}, err
	}

	sessionID, err := optionalSessionID(obj)
	if err != nil {
		return HeartbeatRequest{}, err
	}
	route, err := requiredRoute(obj)
	if err != nil {
		return HeartbeatRequest{}, err
	}

	return HeartbeatRequest{SessionID: sessionID, Route: route}, nil
}

// DecodeEvents strictly decodes a `POST /api/events` body: a JSON object whose
// keys are within {session_id, events}; session_id, when present, must match
// the pattern; events must be a non-empty JSON array. Per-event name/property
// validation and the batch caps are deferred to RecordEvents (they read
// Config).
func DecodeEvents(raw json.RawMessage) (EventsRequest, error) {
	obj, err := decodeObject(raw)
	if err != nil {
		return EventsRequest{}, ErrNotObject
	}
	if err := rejectUnknownKeys(obj, eventsAllowedKeys); err != nil {
		return EventsRequest{}, err
	}

	sessionID, err := optionalSessionID(obj)
	if err != nil {
		return EventsRequest{}, err
	}

	eventsRaw, ok := obj["events"]
	if !ok {
		return EventsRequest{}, ErrEventsRequired
	}
	t := bytes.TrimSpace(eventsRaw)
	if len(t) == 0 || t[0] != '[' {
		return EventsRequest{}, ErrEventsRequired
	}
	var elements []json.RawMessage
	if err := json.Unmarshal(t, &elements); err != nil {
		return EventsRequest{}, ErrEventsRequired
	}
	if len(elements) == 0 {
		return EventsRequest{}, ErrEventsRequired
	}

	return EventsRequest{SessionID: sessionID, Events: elements}, nil
}

// decodeObject decodes raw as a JSON object, rejecting arrays, null and
// scalars (v11's is_array + non-list per-request check).
func decodeObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '{' {
		return nil, errors.New("not a JSON object")
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(t, &m); err != nil {
		return nil, err
	}
	return m, nil
}

// rejectUnknownKeys returns ErrUnknownKey when obj contains any key outside
// the whitelist (v11 array_diff_key).
func rejectUnknownKeys(obj map[string]json.RawMessage, allowed map[string]bool) error {
	for k := range obj {
		if !allowed[k] {
			return ErrUnknownKey
		}
	}
	return nil
}

// optionalSessionID decodes an optional session_id. Absent means ""; a present
// value must be a JSON string matching the `^[0-9a-f]{32}$` pattern (a JSON
// null is rejected, mirroring v11's is_string guard in the validate rule).
func optionalSessionID(obj map[string]json.RawMessage) (string, error) {
	raw, ok := obj["session_id"]
	if !ok {
		return "", nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil || !IsValidSessionID(s) {
		return "", ErrSessionIDFormat
	}
	return s, nil
}

// requiredRoute decodes the required route: present, a JSON string, non-empty
// and at most RouteMaxRunes runes (v11 AnalyticsPvValidate route rule).
func requiredRoute(obj map[string]json.RawMessage) (string, error) {
	raw, ok := obj["route"]
	if !ok {
		return "", ErrRouteRequired
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", ErrRouteType
	}
	if s == "" {
		return "", ErrRouteRequired
	}
	if utf8.RuneCountInString(s) > RouteMaxRunes {
		return "", ErrRouteTooLong
	}
	return s, nil
}

// optionalField decodes an optional string field. Absent means ""; a present
// value must be a JSON string (an explicit null is rejected, matching the
// relations package's null-is-a-type-error convention) of at most maxLen runes.
func optionalField(obj map[string]json.RawMessage, key string, maxLen int) (string, error) {
	raw, ok := obj[key]
	if !ok {
		return "", nil
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return "", ErrFieldType
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", ErrFieldType
	}
	if utf8.RuneCountInString(s) > maxLen {
		return "", ErrFieldTooLong
	}
	return s, nil
}

// normalizedEvent is a validated, ready-to-write event.
type normalizedEvent struct {
	name           string
	propertiesJSON string
}

// validateEvent validates one raw event object: name must be a JSON string and
// pass the allow-list (or v10 regex), properties must be a JSON object whose
// keys are whitelisted (when EventsWhitelist is on) and whose serialized size
// fits EventPropsMaxBytes. Extra keys in the event object are ignored (v11
// reads only name/properties).
func validateEvent(raw json.RawMessage, cfg Config) (normalizedEvent, error) {
	obj, err := decodeObject(raw)
	if err != nil {
		return normalizedEvent{}, ErrEventProps
	}

	nameRaw, ok := obj["name"]
	if !ok {
		return normalizedEvent{}, ErrEventName
	}
	var name string
	if err := json.Unmarshal(nameRaw, &name); err != nil {
		return normalizedEvent{}, ErrEventName
	}
	if !eventNameAllowed(name, cfg) {
		return normalizedEvent{}, ErrEventNameNotAllowed
	}

	propsRaw, hasProps := obj["properties"]
	propsJSON := "{}"
	if hasProps {
		if bytes.Equal(bytes.TrimSpace(propsRaw), []byte("null")) {
			return normalizedEvent{}, ErrEventProps
		}
		if err := validateProperties(propsRaw, cfg); err != nil {
			return normalizedEvent{}, err
		}
		propsJSON = string(bytes.TrimSpace(propsRaw))
	}

	return normalizedEvent{name: name, propertiesJSON: propsJSON}, nil
}

// validateProperties checks one event's properties value: it must be a JSON
// object; when the whitelist switch is on every property key must be in
// EventPropKeys; and its serialized size must not exceed EventPropsMaxBytes.
func validateProperties(raw json.RawMessage, cfg Config) error {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return ErrEventProps
	}
	if cfg.EventsWhitelist {
		allowed := make(map[string]bool, len(cfg.EventPropKeys))
		for _, k := range cfg.EventPropKeys {
			allowed[k] = true
		}
		for k := range m {
			if !allowed[k] {
				return ErrEventProps
			}
		}
	}
	if len(raw) > cfg.EventPropsMaxBytes {
		return ErrEventProps
	}
	return nil
}

// eventNameAllowed mirrors v11 AnalyticsIngestService::eventNameAllowed: with
// the whitelist switch on it requires membership in Events; off it applies the
// v10 regex `/^[a-z0-9_:\-\.]{1,48}$/` against the lowercased name.
func eventNameAllowed(name string, cfg Config) bool {
	if cfg.EventsWhitelist {
		for _, allowed := range cfg.Events {
			if name == allowed {
				return true
			}
		}
		return false
	}

	lower := strings.ToLower(name)
	if len(lower) == 0 || len(lower) > 48 {
		return false
	}
	for i := 0; i < len(lower); i++ {
		c := lower[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == ':' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

// batchBytes is the serialized size of the events array, computed from the raw
// elements (v11 strlen(json_encode(array_values($events)))).
func batchBytes(events []json.RawMessage) int {
	n := 2 // [ ]
	for i, e := range events {
		if i > 0 {
			n++ // comma
		}
		n += len(e)
	}
	return n
}
