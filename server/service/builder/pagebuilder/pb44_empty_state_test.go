package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	emptystate "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-empty_state-template-twig"
)

// TestPB44 is the PB44 entry: it locks the empty_state component wiring — the
// page-tree -> typed-props -> HTML chain through the emptystate component —
// under stable sub-test names so `go test -run '^TestPB44$'` selects every case
// instead of matching zero tests.
func TestPB44(t *testing.T) {
	t.Run("props_defaults", testEmptyStateDefaults)
	t.Run("preset_modifier", testEmptyStatePreset)
	t.Run("cta_render", testEmptyStateCta)
	t.Run("show_art_false", testEmptyStateNoArt)
	t.Run("escaping_title", testEmptyStateEscaping)
	t.Run("sanitizer_preserves", testEmptyStateSanitizerPreserves)
}

func renderEmptyStateBlock(t *testing.T, block map[string]any, rt EmptyStateRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderEmptyState(&buf, block, rt); err != nil {
		t.Fatalf("RenderEmptyState: %v", err)
	}
	return buf.String()
}

func testEmptyStateDefaults(t *testing.T) {
	rt := EmptyStateRuntime{Context: emptystate.Context{Path: "/"}}
	out := renderEmptyStateBlock(t, map[string]any{"component": "empty_state"}, rt)
	if !strings.Contains(out, `data-component="empty_state"`) {
		t.Fatalf("defaults: missing data-component: %s", out)
	}
	// default title 暂无内容.
	if !strings.Contains(out, "暂无内容") {
		t.Fatal("default title 暂无内容 missing")
	}
	// default art (svg).
	if !strings.Contains(out, "pb-empty-state__svg") {
		t.Fatal("default svg art missing")
	}
}

func testEmptyStatePreset(t *testing.T) {
	block := map[string]any{"component": "empty_state", "props": map[string]any{"preset": "filter"}}
	out := renderEmptyStateBlock(t, block, EmptyStateRuntime{Context: emptystate.Context{Path: "/"}})
	if !strings.Contains(out, "pb-empty-state--filter") {
		t.Fatal("preset modifier missing")
	}
}

func testEmptyStateCta(t *testing.T) {
	block := map[string]any{
		"component": "empty_state",
		"props":     map[string]any{"cta_text": "去逛逛", "cta_url": "/home"},
	}
	out := renderEmptyStateBlock(t, block, EmptyStateRuntime{Context: emptystate.Context{Path: "/"}})
	if !strings.Contains(out, `href="/home"`) || !strings.Contains(out, "去逛逛") {
		t.Fatalf("cta missing: %s", out)
	}
}

func testEmptyStateNoArt(t *testing.T) {
	block := map[string]any{"component": "empty_state", "props": map[string]any{"show_art": false}}
	out := renderEmptyStateBlock(t, block, EmptyStateRuntime{Context: emptystate.Context{Path: "/"}})
	if strings.Contains(out, "pb-empty-state__art") {
		t.Fatal("show_art=false must hide the art block")
	}
}

func testEmptyStateEscaping(t *testing.T) {
	block := map[string]any{"component": "empty_state", "props": map[string]any{"title": `<script>alert(1)</script>`}}
	out := renderEmptyStateBlock(t, block, EmptyStateRuntime{Context: emptystate.Context{Path: "/"}})
	if strings.Contains(out, `<script>`) {
		t.Fatal("title must be HTML-escaped")
	}
}

func testEmptyStateSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "vod/search",
		"regions": {
			"content": [{"component": "empty_state", "props": {"title": "暂无内容", "preset": "filter", "show_art": true}}]
		}
	}`)
	out := s.SanitizePbPage("vod/search", page)
	b := blockByComponent(asPage(out), "content", "empty_state")
	if b == nil {
		t.Fatal("empty_state block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["title"] != "暂无内容" || props["preset"] != "filter" {
		t.Fatalf("sanitized props = %v, want title 暂无内容 preset filter", props)
	}
}
