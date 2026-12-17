package responses

import (
	"bytes"
	"strings"
	"testing"
)

func TestFrameWriterSequenceAndFormat(t *testing.T) {
	var buf bytes.Buffer
	fw := NewFrameWriter(&buf, nil)

	if err := fw.Emit(EventResponseCreated, map[string]any{"response": map[string]any{"id": "r1"}}); err != nil {
		t.Fatalf("Emit: %v", err)
	}
	if err := fw.Emit(EventCompleted, map[string]any{"response": map[string]any{"id": "r1", "status": "completed"}}); err != nil {
		t.Fatalf("Emit: %v", err)
	}

	out := buf.String()
	if !strings.Contains(out, "event: response.created\ndata: ") {
		t.Fatalf("missing event line:\n%s", out)
	}
	if !strings.Contains(out, `"sequence_number":0`) {
		t.Fatalf("missing sequence_number 0:\n%s", out)
	}
	if !strings.Contains(out, `"sequence_number":1`) {
		t.Fatalf("missing sequence_number 1:\n%s", out)
	}
	if !strings.Contains(out, `"type":"response.created"`) {
		t.Fatalf("missing type in data JSON:\n%s", out)
	}
	// Each frame ends with a blank line (SSE terminator).
	if !strings.Contains(out, "\n\n") {
		t.Fatalf("missing blank-line frame terminator:\n%q", out)
	}
}

func TestFrameWriterAborts(t *testing.T) {
	var buf bytes.Buffer
	aborted := false
	fw := NewFrameWriter(&buf, func() bool { return aborted })

	if err := fw.Emit("a", map[string]any{}); err != nil {
		t.Fatalf("first Emit: %v", err)
	}
	aborted = true
	if err := fw.Emit("b", map[string]any{}); err != ErrClientDisconnected {
		t.Fatalf("aborted Emit err = %v, want ErrClientDisconnected", err)
	}
}

func TestMarshalJSONNoHTMLEscape(t *testing.T) {
	raw, err := marshalJSON(map[string]any{"a": "<b>&", "c": "雪/山"})
	if err != nil {
		t.Fatalf("marshalJSON: %v", err)
	}
	s := string(raw)
	if strings.Contains(s, `\u003c`) || strings.Contains(s, `\u0026`) {
		t.Fatalf("HTML escaped, want raw: %s", s)
	}
	if !strings.Contains(s, "<b>&") {
		t.Fatalf("missing raw <b>&: %s", s)
	}
	if !strings.Contains(s, "雪/山") {
		t.Fatalf("unicode/slash escaped, want raw: %s", s)
	}
}
