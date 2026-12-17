package responses

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// EventWriter is the SSE event output boundary (v11 AiResponseEventWriter).
// Each Emit renders one frame `event: <type>` + `data: <JSON>` where the JSON
// carries `type` and a monotonically increasing `sequence_number`, then the
// payload; it returns ErrClientDisconnected once the underlying sink reports
// the client aborted.
type EventWriter interface {
	Emit(typ string, data map[string]any) error
}

// FrameWriter is the production EventWriter: it formats the SSE frame, writes
// it to w and then consults aborted (which may be nil) — if aborted reports
// true, Emit returns ErrClientDisconnected so the caller stops and rolls back.
type FrameWriter struct {
	w       io.Writer
	aborted func() bool
	seq     int
}

// NewFrameWriter returns a FrameWriter writing to w. aborted is the
// client-disconnect probe (v11 connection_aborted()); nil means never aborted.
func NewFrameWriter(w io.Writer, aborted func() bool) *FrameWriter {
	return &FrameWriter{w: w, aborted: aborted}
}

// Emit implements EventWriter: sequence_number starts at 0 and increments by
// one per emitted frame (v11 AiResponseEventWriter::$sequence++). The data
// payload is merged first and `type`/`sequence_number` are set last so a data
// key can never shadow them (v11's `+` keeps the left-hand keys).
func (f *FrameWriter) Emit(typ string, data map[string]any) error {
	payload := make(map[string]any, len(data)+2)
	for k, v := range data {
		payload[k] = v
	}
	payload["type"] = typ
	payload["sequence_number"] = f.seq
	f.seq++
	raw, err := marshalJSON(payload)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(f.w, "event: %s\ndata: %s\n\n", typ, raw); err != nil {
		return err
	}
	if f.aborted != nil && f.aborted() {
		return ErrClientDisconnected
	}
	return nil
}

// marshalJSON renders v as compact JSON with HTML escaping disabled, matching
// v11's JSON_UNESCAPED_UNICODE|JSON_UNESCAPED_SLASHES (PHP json_encode never
// HTML-escapes <>&; Go's json.Marshal does, so an encoder with
// SetEscapeHTML(false) is used). Go already emits raw UTF-8 and never escapes
// `/`, and invalid UTF-8 is replaced with U+FFFD by the encoder, covering
// JSON_INVALID_UTF8_SUBSTITUTE.
func marshalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}
