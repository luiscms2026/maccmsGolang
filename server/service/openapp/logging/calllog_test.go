package logging

import (
	"context"
	"errors"
	"testing"
)

// TestLogCallAccumulatesMember locks the write side: LogCall encodes the six
// dimensions into the v11 member string and increments "count" by 1; a second
// identical call accumulates to count=2 (the flusher later expands it).
func TestLogCallAccumulatesMember(t *testing.T) {
	buf := newMemBuffer()
	cl := NewCallLogger(buf)

	e := CallLogEvent{
		AppID:      7,
		AppKey:     "deadbeef",
		Method:     "GET",
		Path:       "/openapi/v1/content/vod",
		StatusCode: 200,
		IP:         "203.0.113.5",
	}
	if err := cl.LogCall(context.Background(), e); err != nil {
		t.Fatalf("LogCall 1 = %v", err)
	}
	if err := cl.LogCall(context.Background(), e); err != nil {
		t.Fatalf("LogCall 2 = %v", err)
	}
	want := member(e)
	if got := buf.member(want); got != 2 {
		t.Fatalf("member %q count = %d, want 2", want, got)
	}
}

// TestLogCallNilBufferFailsClosed locks the wiring precondition.
func TestLogCallNilBufferFailsClosed(t *testing.T) {
	cl := NewCallLogger(nil)
	err := cl.LogCall(context.Background(), CallLogEvent{AppID: 1})
	if !errors.Is(err, errNilBuffer) {
		t.Fatalf("LogCall(nil buffer) err = %v, want errNilBuffer", err)
	}
}

// TestLogCallBufferErrorSurfaces proves a real CounterBuffer failure is not
// swallowed (the caller treats it as non-fatal by contract, but it must be
// visible).
func TestLogCallBufferErrorSurfaces(t *testing.T) {
	buf := newMemBuffer()
	buf.err = errors.New("valkey down")
	cl := NewCallLogger(buf)
	if err := cl.LogCall(context.Background(), CallLogEvent{AppID: 1}); err == nil {
		t.Fatal("LogCall = nil, want buffer error surfaced")
	}
}

// TestMemberEncodingShape locks the exact member layout: path is base64-encoded
// and placed last so any '|' in the path survives the 6-segment decode.
func TestMemberEncodingShape(t *testing.T) {
	e := CallLogEvent{AppID: 7, AppKey: "deadbeef", Method: "GET", Path: "a|b", StatusCode: 200, IP: "1.2.3.4"}
	got := member(e)
	want := "7|deadbeef|GET|200|1.2.3.4|YXxi" // base64("a|b") = "YXxi"
	if got != want {
		t.Fatalf("member = %q, want %q", got, want)
	}
}

// TestSplitMemberRoundTrip proves decode inverts encode, including a path with
// a pipe and a non-ASCII path.
func TestSplitMemberRoundTrip(t *testing.T) {
	for _, path := range []string{"/openapi/v1/content/vod", "a|b", "/内容/检索"} {
		e := CallLogEvent{AppID: 9, AppKey: "cafebabe", Method: "POST", Path: path, StatusCode: 429, IP: "2001:db8::1"}
		got, ok := splitMember(member(e))
		if !ok {
			t.Fatalf("splitMember(%q) ok = false", path)
		}
		if got != e {
			t.Fatalf("splitMember round trip = %+v, want %+v", got, e)
		}
	}
}

// TestSplitMemberMalformed locks the defensive drops: wrong part count or a
// non-numeric app_id / status_code is dropped (ok=false).
func TestSplitMemberMalformed(t *testing.T) {
	for _, m := range []string{
		"",                    // no parts
		"x|k|GET|200|ip|aGk=", // non-numeric app_id
		"1|k|GET|abc|ip|aGk=", // non-numeric status_code
		"1|k|GET|200|ip",      // 5 parts
	} {
		if _, ok := splitMember(m); ok {
			t.Fatalf("splitMember(%q) ok = true, want false", m)
		}
	}
}

// TestSplitMemberInvalidBase64PathFallsBackToEmpty mirrors v11
// base64_decode(..., true) === false → ” (member kept, path empty).
func TestSplitMemberInvalidBase64PathFallsBackToEmpty(t *testing.T) {
	e, ok := splitMember("1|k|GET|200|ip|!!!not-base64!!!")
	if !ok {
		t.Fatal("splitMember(invalid base64) ok = false, want true (member kept)")
	}
	if e.Path != "" {
		t.Fatalf("path = %q, want empty (v11 '' fallback)", e.Path)
	}
	if e.AppID != 1 || e.AppKey != "k" || e.Method != "GET" || e.StatusCode != 200 || e.IP != "ip" {
		t.Fatalf("splitMember dimensions = %+v, want preserved", e)
	}
}
