package page_test

import (
	"encoding/json"
	"html/template"
	"reflect"
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

func mustMarshal(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(b)
}

// TestModelMarshalFullContract locks the wire contract of the internal page
// model for a fully populated legal "miss" response: exact field names,
// declaration order and omitempty behaviour. Both the internal page API and the
// html/template renderer depend on this shape, so a rename or reorder breaks
// the contract and must fail here.
func TestModelMarshalFullContract(t *testing.T) {
	m := page.Model{
		Template:    "detail",
		Title:       "示例影片",
		Description: "示例描述",
		Canonical:   "https://example.test/vod/42.html",
		Robots:      "index,follow",
		Data: page.Data{
			Items: []page.Item{
				{Title: "第一集", URL: "/play/42-1.html"},
				{Title: "第二集"}, // empty URL must be omitted
			},
			Prev: "/vod/page/1.html",
			Next: "/vod/page/3.html",
		},
	}

	got := mustMarshal(t, m)
	want := `{"template":"detail","title":"示例影片","description":"示例描述","canonical":"https://example.test/vod/42.html","robots":"index,follow","data":{"items":[{"title":"第一集","url":"/play/42-1.html"},{"title":"第二集"}],"prev":"/vod/page/1.html","next":"/vod/page/3.html"}}`
	if got != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", got, want)
	}
}

// TestModelMarshalMinimalContract locks the contract for a legal response that
// omits every optional field. Template, Title and Data are required: even when
// Data holds nothing it must still be emitted as {} (the field is not
// omitempty), so the renderer can rely on its presence.
func TestModelMarshalMinimalContract(t *testing.T) {
	m := page.Model{Template: "page.html", Title: "首页"}

	got := mustMarshal(t, m)
	want := `{"template":"page.html","title":"首页","data":{}}`
	if got != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", got, want)
	}
}

// TestModelUnmarshalRoundTripContract decodes a legal wire payload exactly as
// the internal page API produces it, verifies every field lands in the typed
// model, and asserts that re-marshaling reproduces the original wire form.
func TestModelUnmarshalRoundTripContract(t *testing.T) {
	wire := `{"template":"detail","title":"示例影片","description":"示例描述","canonical":"https://example.test/vod/42.html","robots":"index,follow","data":{"items":[{"title":"第一集","url":"/play/42-1.html"},{"title":"第二集"}],"prev":"/vod/page/1.html","next":"/vod/page/3.html"}}`

	var got page.Model
	if err := json.Unmarshal([]byte(wire), &got); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}

	want := page.Model{
		Template:    "detail",
		Title:       "示例影片",
		Description: "示例描述",
		Canonical:   "https://example.test/vod/42.html",
		Robots:      "index,follow",
		Data: page.Data{
			Items: []page.Item{
				{Title: "第一集", URL: "/play/42-1.html"},
				{Title: "第二集"},
			},
			Prev: "/vod/page/1.html",
			Next: "/vod/page/3.html",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("unmarshal mismatch:\n got: %+v\nwant: %+v", got, want)
	}

	if re := mustMarshal(t, got); re != wire {
		t.Errorf("round-trip mismatch:\n got: %s\nwant: %s", re, wire)
	}
}

// TestModelUnmarshalMinimalContract decodes a minimal legal response (optional
// fields absent) and verifies they land as zero values, not parse errors.
func TestModelUnmarshalMinimalContract(t *testing.T) {
	wire := `{"template":"page.html","title":"首页","data":{}}`

	var got page.Model
	if err := json.Unmarshal([]byte(wire), &got); err != nil {
		t.Fatalf("unmarshal minimal response: %v", err)
	}

	if got.Template != "page.html" || got.Title != "首页" {
		t.Errorf("required fields wrong: %+v", got)
	}
	if got.Description != "" || got.Canonical != "" || got.Robots != "" {
		t.Errorf("optional SEO fields must be empty: %+v", got)
	}
	if got.Data.Items != nil || got.Data.Prev != "" || got.Data.Next != "" {
		t.Errorf("optional data fields must be empty: %+v", got.Data)
	}
}

// TestChannelNavMarshalContract locks the channel_nav field: it is carried as
// a raw HTML string (template.HTML) that round-trips through JSON unchanged
// (encoding/json escapes the markup on the wire and the decoder restores it),
// and is omitted when empty (so the F00 no-wiring page model stays byte-stable).
func TestChannelNavMarshalContract(t *testing.T) {
	const nav = `<nav class="bili-channel" data-channel-nav>...</nav>`
	m := page.Model{Template: "page.html", Title: "首页", Data: page.Data{ChannelNav: template.HTML(nav)}}

	got := mustMarshal(t, m)
	if !strings.Contains(got, `"channel_nav":`) {
		t.Errorf("channel_nav field missing from wire form: %s", got)
	}

	var back page.Model
	if err := json.Unmarshal([]byte(got), &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.Data.ChannelNav != template.HTML(nav) {
		t.Errorf("channel_nav round-trip = %q, want %q", back.Data.ChannelNav, nav)
	}
}
