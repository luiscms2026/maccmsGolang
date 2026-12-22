package pagebuilder

import (
	"bytes"
	"io"
	"strings"
	"testing"

	artlist "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-art_list-template-twig"
)

// TestPB41 is the PB41 entry: it locks the art_list component wiring — the
// page-tree -> typed-props -> HTML chain through the artlist component — under
// stable sub-test names so `go test -run '^TestPB41$'` selects every case
// instead of matching zero tests.
func TestPB41(t *testing.T) {
	t.Run("props_defaults", testArtListDefaults)
	t.Run("render_grid_items", testArtListGrid)
	t.Run("render_list_rows", testArtListRows)
	t.Run("empty_footer", testArtListEmpty)
	t.Run("sanitizer_preserves", testArtListSanitizerPreserves)
}

func renderArtListBlock(t *testing.T, block map[string]any, rt ArtListRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderArtList(&buf, block, rt); err != nil {
		t.Fatalf("RenderArtList: %v", err)
	}
	return buf.String()
}

func artListCard(t *testing.T) artlist.CardRenderer {
	return func(w io.Writer, item any) error {
		t.Helper()
		_, err := io.WriteString(w, "<card/>")
		return err
	}
}

func artListRow(t *testing.T) artlist.RowRenderer {
	return func(w io.Writer, item any, opts artlist.RowOpts) error {
		t.Helper()
		_, err := io.WriteString(w, "<row/>")
		return err
	}
}

func testArtListDefaults(t *testing.T) {
	rt := ArtListRuntime{Items: []any{map[string]any{"type_id": 1}}, Card: artListCard(t)}
	out := renderArtListBlock(t, map[string]any{"component": "art_list"}, rt)
	if !strings.Contains(out, `<card/>`) {
		t.Fatalf("defaults: missing card: %s", out)
	}
	if !strings.Contains(out, "bili-grid pb-art-list") {
		t.Fatalf("defaults: missing grid container: %s", out)
	}
}

func testArtListGrid(t *testing.T) {
	rt := ArtListRuntime{Items: []any{map[string]any{"type_id": 1}, map[string]any{"type_id": 1}}, Card: artListCard(t)}
	out := renderArtListBlock(t, map[string]any{"component": "art_list"}, rt)
	if strings.Count(out, "<card/>") != 2 {
		t.Fatalf("expected 2 cards: %s", out)
	}
}

func testArtListRows(t *testing.T) {
	block := map[string]any{"component": "art_list", "props": map[string]any{"render": "list"}}
	rt := ArtListRuntime{Items: []any{map[string]any{"type_id": 1}}, Row: artListRow(t)}
	out := renderArtListBlock(t, block, rt)
	if !strings.Contains(out, "<row/>") {
		t.Fatalf("list rows missing: %s", out)
	}
	if !strings.Contains(out, "rows--art-text") {
		t.Fatal("rows--art-text container missing")
	}
}

func testArtListEmpty(t *testing.T) {
	rt := ArtListRuntime{Empty: func(w io.Writer, p artlist.EmptyProps) error {
		_, err := io.WriteString(w, "["+p.Title+"]")
		return err
	}}
	out := renderArtListBlock(t, map[string]any{"component": "art_list"}, rt)
	if !strings.Contains(out, "[暂无内容]") {
		t.Fatalf("default empty title missing: %s", out)
	}
}

func testArtListSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "art/index",
		"regions": {
			"content": [{"component": "art_list", "props": {"type": 0, "num": 8, "by": "time", "order": "desc", "render": "grid", "card": "poster-v", "ratio": "3-4"}}]
		}
	}`)
	out := s.SanitizePbPage("art/index", page)
	b := blockByComponent(asPage(out), "content", "art_list")
	if b == nil {
		t.Fatal("art_list block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["num"] != 8 || props["by"] != "time" || props["render"] != "grid" {
		t.Fatalf("sanitized props = %v, want num 8 by time render grid", props)
	}
}
