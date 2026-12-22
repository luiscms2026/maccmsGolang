package pagebuilder

import (
	"bytes"
	"io"
	"strings"
	"testing"

	vodlist "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-vod_list-template-twig"
)

// TestPB64 is the PB64 entry: it locks the vod_list component wiring — the
// page-tree -> typed-props -> HTML chain through the vodlist component — under
// stable sub-test names so `go test -run '^TestPB64$'` selects every case
// instead of matching zero tests.
func TestPB64(t *testing.T) {
	t.Run("props_defaults", testVodListProps)
	t.Run("render_grid", testVodListRender)
	t.Run("empty_list", testVodListEmpty)
	t.Run("sanitizer_preserves", testVodListSanitizerPreserves)
}

func renderVodListBlock(t *testing.T, block map[string]any, rt VodListRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderVodList(&buf, block, rt); err != nil {
		t.Fatalf("RenderVodList: %v", err)
	}
	return buf.String()
}

func testVodListProps(t *testing.T) {
	block := map[string]any{"component": "vod_list", "props": map[string]any{"num": 24, "by": "hits", "render": "slider", "card": "poster-v"}}
	p := VodListProps(block)
	if p.Num != 24 || p.By != "hits" || p.Render != "slider" || p.Card != "poster-v" {
		t.Fatalf("props = %+v, want num 24 by hits render slider card poster-v", p)
	}
	// absent props -> defaults (num 12, by time, render grid, card poster-h).
	if p := VodListProps(map[string]any{"component": "vod_list"}); p.Num != 12 || p.By != "time" || p.Render != "grid" || p.Card != "poster-h" {
		t.Fatalf("absent props = %+v, want defaults", p)
	}
}

func testVodListRender(t *testing.T) {
	rt := VodListRuntime{
		Items:        []vodlist.Item{1, 2},
		CoverClasses: func(card, ratio string) string { return "pb-cover" },
		Card: func(w io.Writer, it vodlist.Item) error {
			_, err := w.Write([]byte("<card>"))
			return err
		},
	}
	block := map[string]any{"component": "vod_list", "props": map[string]any{"num": 12}}
	out := renderVodListBlock(t, block, rt)
	if !strings.Contains(out, "bili-grid pb-vod-list") || !strings.Contains(out, "<card><card>") {
		t.Fatalf("grid/cards missing: %s", out)
	}
}

func testVodListEmpty(t *testing.T) {
	out := renderVodListBlock(t, map[string]any{"component": "vod_list"}, VodListRuntime{})
	if strings.Contains(out, "bili-grid") {
		t.Fatal("grid must be omitted for empty list")
	}
}

func testVodListSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "vod/show",
		"regions": {
			"content": [{"component": "vod_list", "props": {"num": 12, "by": "time", "order": "desc", "render": "grid", "card": "poster-h", "ratio": "default"}}]
		}
	}`)
	out := s.SanitizePbPage("vod/show", page)
	b := blockByComponent(asPage(out), "content", "vod_list")
	if b == nil {
		t.Fatal("vod_list block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if phpIntCast(props["num"]) != 12 || props["by"] != "time" || props["render"] != "grid" || props["card"] != "poster-h" {
		t.Fatalf("sanitized props = %v, want num 12 by time render grid card poster-h", props)
	}
}
