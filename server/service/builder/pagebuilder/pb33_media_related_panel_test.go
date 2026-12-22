package pagebuilder

import (
	"bytes"
	"io"
	"strings"
	"testing"

	mediarelatedpanel "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-media_related_panel-template-twig"
)

// TestPB33 is the PB33 entry: it locks the media_related_panel component wiring
// — the page-tree -> typed-props -> HTML chain through the mediarelatedpanel
// component — under stable sub-test names so `go test -run '^TestPB33$'`
// selects every case instead of matching zero tests.
func TestPB33(t *testing.T) {
	t.Run("props_defaults", testRelatedDefaults)
	t.Run("render_items", testRelatedItems)
	t.Run("empty_items", testRelatedEmpty)
	t.Run("bind_art_rows", testRelatedArtRows)
	t.Run("escaping_title", testRelatedEscaping)
	t.Run("sanitizer_preserves", testRelatedSanitizerPreserves)
}

func renderRelatedBlock(t *testing.T, block map[string]any, rt MediaRelatedPanelRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderMediaRelatedPanel(&buf, block, rt); err != nil {
		t.Fatalf("RenderMediaRelatedPanel: %v", err)
	}
	return buf.String()
}

func relatedCard(t *testing.T) mediarelatedpanel.CardRenderer {
	return func(w io.Writer, kind mediarelatedpanel.CardKind, item any, opts mediarelatedpanel.CardOpts) error {
		t.Helper()
		_, err := io.WriteString(w, string(kind))
		return err
	}
}

func testRelatedDefaults(t *testing.T) {
	rt := MediaRelatedPanelRuntime{Subject: mediarelatedpanel.Subject{VodID: 1}, Items: []any{map[string]any{"id": 1}}, Card: relatedCard(t)}
	out := renderRelatedBlock(t, map[string]any{"component": "media_related_panel"}, rt)
	if !strings.Contains(out, `data-component="media_related_panel"`) {
		t.Fatalf("defaults: missing data-component: %s", out)
	}
	// default title 相关推荐.
	if !strings.Contains(out, "相关推荐") {
		t.Fatal("default title 相关推荐 missing")
	}
	// default bind vod -> vod_card.
	if !strings.Contains(out, "vod_card") {
		t.Fatal("default bind vod must render vod_card")
	}
}

func testRelatedItems(t *testing.T) {
	rt := MediaRelatedPanelRuntime{
		Subject: mediarelatedpanel.Subject{VodID: 1},
		Items:   []any{map[string]any{"id": 1}, map[string]any{"id": 2}},
		Card:    relatedCard(t),
	}
	out := renderRelatedBlock(t, map[string]any{"component": "media_related_panel"}, rt)
	if strings.Count(out, "vod_card") != 2 {
		t.Fatalf("expected 2 vod cards, got %d\n%s", strings.Count(out, "vod_card"), out)
	}
}

func testRelatedEmpty(t *testing.T) {
	rt := MediaRelatedPanelRuntime{Subject: mediarelatedpanel.Subject{VodID: 1}, Empty: func(w io.Writer) error { _, err := io.WriteString(w, "<empty/>"); return err }}
	out := renderRelatedBlock(t, map[string]any{"component": "media_related_panel"}, rt)
	if !strings.Contains(out, "<empty/>") {
		t.Fatalf("empty state missing: %s", out)
	}
}

func testRelatedArtRows(t *testing.T) {
	block := map[string]any{"component": "media_related_panel", "props": map[string]any{"bind": "art", "layout": "rows"}}
	rt := MediaRelatedPanelRuntime{
		Subject: mediarelatedpanel.Subject{ArtID: 2},
		Items:   []any{map[string]any{"id": 1}},
		Card:    relatedCard(t),
	}
	out := renderRelatedBlock(t, block, rt)
	if !strings.Contains(out, "art_row") {
		t.Fatalf("bind=art+rows must render art_row: %s", out)
	}
	if !strings.Contains(out, "rows--art-related") {
		t.Fatal("art rows container class missing")
	}
}

func testRelatedEscaping(t *testing.T) {
	rt := MediaRelatedPanelRuntime{
		Subject: mediarelatedpanel.Subject{VodID: 1},
		Items:   []any{map[string]any{"id": 1}},
		Card:    relatedCard(t),
	}
	block := map[string]any{"component": "media_related_panel", "props": map[string]any{"title": `<script>alert(1)</script>`}}
	out := renderRelatedBlock(t, block, rt)
	if strings.Contains(out, `<script>`) {
		t.Fatal("title must be HTML-escaped")
	}
}

func testRelatedSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "vod/detail",
		"regions": {
			"content": [{"component": "media_related_panel", "props": {"title": "相关推荐", "num": 10, "bind": "vod", "by": "hits", "relation": true}}]
		}
	}`)
	out := s.SanitizePbPage("vod/detail", page)
	b := blockByComponent(asPage(out), "content", "media_related_panel")
	if b == nil {
		t.Fatal("media_related_panel block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["bind"] != "vod" || props["num"] != 10 || props["by"] != "hits" {
		t.Fatalf("sanitized props = %v, want bind vod num 10 by hits", props)
	}
}
