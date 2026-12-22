package pagebuilder

import (
	"bytes"
	"strings"
	"testing"
)

// TestPB23 is the PB23 entry: it locks the spacer component wiring — the
// page-tree -> typed-props -> HTML chain through the spacer component — under
// stable sub-test names so `go test -run '^TestPB23$'` selects every case
// instead of matching zero tests.
func TestPB23(t *testing.T) {
	t.Run("props_defaults_md", testSpacerDefaults)
	t.Run("props_sm_lg", testSpacerSizes)
	t.Run("unknown_size_coerces_md", testSpacerUnknown)
	t.Run("page_tree_find_and_render", testSpacerPage)
	t.Run("sanitizer_preserves", testSpacerSanitizerPreserves)
}

func renderSpacerBlock(t *testing.T, block map[string]any) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderSpacer(&buf, block); err != nil {
		t.Fatalf("RenderSpacer: %v", err)
	}
	return buf.String()
}

func testSpacerDefaults(t *testing.T) {
	out := renderSpacerBlock(t, map[string]any{"component": "spacer"})
	if !strings.Contains(out, `class="pb-spacer"`) || !strings.Contains(out, `height: 24px`) {
		t.Fatalf("defaults: missing md spacer: %s", out)
	}
}

func testSpacerSizes(t *testing.T) {
	cases := map[string]string{"sm": "12px", "md": "24px", "lg": "48px"}
	for size, want := range cases {
		out := renderSpacerBlock(t, map[string]any{"component": "spacer", "props": map[string]any{"size": size}})
		if !strings.Contains(out, "height: "+want) {
			t.Fatalf("size %s must render height %s: %s", size, want, out)
		}
	}
}

func testSpacerUnknown(t *testing.T) {
	// an unknown size falls back to the md height (24px).
	out := renderSpacerBlock(t, map[string]any{"component": "spacer", "props": map[string]any{"size": "hero"}})
	if !strings.Contains(out, "height: 24px") {
		t.Fatalf("unknown size must coerce to 24px: %s", out)
	}
}

func testSpacerPage(t *testing.T) {
	page := mustJSON(t, `{
		"template": "vod/detail",
		"regions": {
			"content": [{"component": "spacer", "props": {"size": "lg"}}]
		}
	}`)
	var buf bytes.Buffer
	found, err := RenderSpacerPage(&buf, page)
	if err != nil || !found {
		t.Fatalf("RenderSpacerPage = (%v, %v), want (true, nil)", found, err)
	}
	if !strings.Contains(buf.String(), "height: 48px") {
		t.Fatalf("page render missing lg spacer: %s", buf.String())
	}
}

func testSpacerSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "vod/detail",
		"regions": {
			"content": [{"component": "spacer", "props": {"size": "md"}}]
		}
	}`)
	out := s.SanitizePbPage("vod/detail", page)
	b := blockByComponent(asPage(out), "content", "spacer")
	if b == nil {
		t.Fatal("spacer block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["size"] != "md" {
		t.Fatalf("sanitized size = %v, want md", props["size"])
	}
}
