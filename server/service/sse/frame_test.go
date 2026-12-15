package sse

import (
	"strings"
	"testing"
)

func TestFrameFormat(t *testing.T) {
	ev := Event{
		ID:      123,
		Channel: "room:vod:1001",
		Type:    EventTypeResyncRequired,
		Data:    map[string]any{"channel": "room:vod:1001"},
	}
	got := string(frame(ev))
	want := "id: 123\nevent: system.resync_required\ndata: {\"channel\":\"room:vod:1001\"}\n\n"
	if got != want {
		t.Fatalf("frame() = %q, want %q", got, want)
	}
}

func TestFrameDataEscapesCorrectly(t *testing.T) {
	// Go's encoding/json is compact and does not HTML-escape or unicode-escape,
	// matching v11's JSON_UNESCAPED_UNICODE|JSON_UNESCAPED_SLASHES.
	ev := Event{ID: 1, Type: EventTypeDiagnosticTick, Data: map[string]any{"s": "中文/斜杠 <tag>"}}
	got := string(frame(ev))
	if !strings.Contains(got, `"s":"中文/斜杠 <tag>"`) {
		t.Fatalf("frame data = %q, want unescaped unicode/slash", got)
	}
}

func TestHeartbeatFrameConstant(t *testing.T) {
	if heartbeatFrame != ": hb\n\n" {
		t.Fatalf("heartbeatFrame = %q, want %q", heartbeatFrame, ": hb\n\n")
	}
}

func TestBufferSink(t *testing.T) {
	s := NewBufferSink()
	if err := s.Start(200, map[string]string{"Content-Type": "text/event-stream"}); err != nil {
		t.Fatalf("Start error = %v", err)
	}
	if err := s.Write([]byte("id: 1\n\n")); err != nil {
		t.Fatalf("Write error = %v", err)
	}
	if err := s.Write([]byte(": hb\n\n")); err != nil {
		t.Fatalf("Write error = %v", err)
	}
	if got := s.Body(); got != "id: 1\n\n: hb\n\n" {
		t.Fatalf("Body = %q", got)
	}
	if s.Status() != 200 {
		t.Fatalf("Status = %d, want 200", s.Status())
	}
	if s.Headers()["Content-Type"] != "text/event-stream" {
		t.Fatalf("Headers = %v, want Content-Type set", s.Headers())
	}
}
