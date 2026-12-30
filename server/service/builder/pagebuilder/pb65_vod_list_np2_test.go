package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	vodlistnp2 "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-vod_list_np2-template-twig"
)

// TestPB65 is the PB65 entry: it locks the vod_list_np2 component wiring — the
// page-tree -> typed-props -> HTML chain through the vodlistnp2 component —
// under stable sub-test names so `go test -run '^TestPB65$'` selects every case
// instead of matching zero tests.
func TestPB65(t *testing.T) {
	t.Run("props_defaults", testVodListNp2Props)
	t.Run("render_row", testVodListNp2Render)
	t.Run("empty_no_output", testVodListNp2Empty)
	t.Run("sanitizer_preserves", testVodListNp2SanitizerPreserves)
}

func renderVodListNp2Block(t *testing.T, block map[string]any, rt VodListNp2Runtime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderVodListNp2(&buf, block, rt); err != nil {
		t.Fatalf("RenderVodListNp2: %v", err)
	}
	return buf.String()
}

func testVodListNp2Props(t *testing.T) {
	block := map[string]any{"component": "vod_list_np2", "props": map[string]any{"num": 16, "by": "time", "layout": "hscroll", "icon": "film"}}
	p := VodListNp2Props(block)
	if p.Num != 16 || p.By != "time" || p.Layout != "hscroll" || p.Icon != "film" {
		t.Fatalf("props = %+v, want num 16 by time layout hscroll icon film", p)
	}
	// absent props -> defaults.
	if p := VodListNp2Props(map[string]any{"component": "vod_list_np2"}); p.Num != 12 || p.By != "hits" || p.Layout != "grid2" {
		t.Fatalf("absent props = %+v, want defaults", p)
	}
}

func testVodListNp2Render(t *testing.T) {
	rt := VodListNp2Runtime{
		Items:    []vodlistnp2.Item{{VodID: 1, VodName: "电影1", VodPic: "/p/1.jpg", VodHits: 100}},
		ClickURL: func(it vodlistnp2.Item) string { return "/vod/1" },
		URL:      func(route string) string { return "/" + route },
	}
	block := map[string]any{"component": "vod_list_np2", "props": map[string]any{"num": 12}}
	out := renderVodListNp2Block(t, block, rt)
	if !strings.Contains(out, `data-component="vod_list_np2"`) || !strings.Contains(out, "热门推荐") || !strings.Contains(out, "电影1") {
		t.Fatalf("row missing: %s", out)
	}
}

func testVodListNp2Empty(t *testing.T) {
	out := renderVodListNp2Block(t, map[string]any{"component": "vod_list_np2"}, VodListNp2Runtime{})
	if out != "" {
		t.Fatalf("empty items must yield no output, got %q", out)
	}
}

func testVodListNp2SanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "index/index",
		"regions": {
			"content": [{"component": "vod_list_np2", "props": {"num": 12, "by": "hits", "order": "desc", "layout": "grid2", "icon": "fire"}}]
		}
	}`)
	out := s.SanitizePbPage("index/index", page)
	b := blockByComponent(asPage(out), "content", "vod_list_np2")
	if b == nil {
		t.Fatal("vod_list_np2 block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if phpIntCast(props["num"]) != 12 || props["by"] != "hits" || props["layout"] != "grid2" {
		t.Fatalf("sanitized props = %v, want num 12 by hits layout grid2", props)
	}
}
