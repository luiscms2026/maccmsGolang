package pagebuilder

import (
	"bytes"
	"io"
	"strings"
	"testing"

	livelist "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-live_list-template-twig"
)

// TestPB49 is the PB49 entry: it locks the live_list component wiring — the
// page-tree -> typed-props -> HTML chain through the livelist component — under
// stable sub-test names so `go test -run '^TestPB49$'` selects every case
// instead of matching zero tests.
func TestPB49(t *testing.T) {
	t.Run("props_defaults", testLiveListProps)
	t.Run("render_grid", testLiveListRender)
	t.Run("empty_no_grid", testLiveListEmpty)
	t.Run("sanitizer_preserves", testLiveListSanitizerPreserves)
}

func renderLiveListBlock(t *testing.T, block map[string]any, rt LiveListRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderLiveList(&buf, block, rt); err != nil {
		t.Fatalf("RenderLiveList: %v", err)
	}
	return buf.String()
}

func testLiveListProps(t *testing.T) {
	block := map[string]any{"component": "live_list", "props": map[string]any{"num": 16, "paging": true, "card": "poster-v", "cate": 3}}
	p := LiveListProps(block)
	if p.Num != 16 || !p.Paging || p.Card != "poster-v" || p.Cate != 3 {
		t.Fatalf("props = %+v, want num 16 paging true card poster-v cate 3", p)
	}
	// absent props -> defaults (num 8, paging false, card poster-h).
	if p := LiveListProps(map[string]any{"component": "live_list"}); p.Num != 8 || p.Paging || p.Card != "poster-h" {
		t.Fatalf("absent props = %+v, want defaults", p)
	}
}

func testLiveListRender(t *testing.T) {
	rt := LiveListRuntime{
		Items:        []livelist.LiveItem{{LiveID: 1, LiveName: "直播间1"}},
		CoverClasses: func(p livelist.Props) string { return "pb-cover pb-cover--poster-h" },
		Card: func(w io.Writer, it livelist.LiveItem) error {
			_, err := w.Write([]byte("<card>" + it.LiveName + "</card>"))
			return err
		},
		Footer: func(w io.Writer, hasItems, usePaging bool, emptyPreset, emptyTitle, emptyTitleLang string) error {
			_, err := w.Write([]byte("<footer>"))
			return err
		},
	}
	block := map[string]any{"component": "live_list", "props": map[string]any{"num": 8}}
	out := renderLiveListBlock(t, block, rt)
	if !strings.Contains(out, "bili-grid pb-live-list") || !strings.Contains(out, "<card>直播间1</card>") {
		t.Fatalf("grid/card missing: %s", out)
	}
	if !strings.Contains(out, "<footer>") {
		t.Fatalf("footer missing: %s", out)
	}
}

func testLiveListEmpty(t *testing.T) {
	out := renderLiveListBlock(t, map[string]any{"component": "live_list"}, LiveListRuntime{})
	if strings.Contains(out, "bili-grid") {
		t.Fatal("grid must be omitted for empty list")
	}
}

func testLiveListSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "live/show",
		"regions": {
			"content": [{"component": "live_list", "props": {"num": 8, "paging": false, "card": "poster-h", "ratio": "default"}}]
		}
	}`)
	out := s.SanitizePbPage("live/show", page)
	b := blockByComponent(asPage(out), "content", "live_list")
	if b == nil {
		t.Fatal("live_list block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["num"] != 8 || props["card"] != "poster-h" || props["ratio"] != "default" {
		t.Fatalf("sanitized props = %v, want num 8 card poster-h ratio default", props)
	}
}
