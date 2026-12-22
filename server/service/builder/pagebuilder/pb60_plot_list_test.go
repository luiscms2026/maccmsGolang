package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	plotlist "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-plot_list-template-twig"
)

// TestPB60 is the PB60 entry: it locks the plot_list component wiring — the
// page-tree -> typed-props -> HTML chain through the plotlist component — under
// stable sub-test names so `go test -run '^TestPB60$'` selects every case
// instead of matching zero tests.
func TestPB60(t *testing.T) {
	t.Run("props_defaults", testPlotListProps)
	t.Run("render_cards", testPlotListRender)
	t.Run("empty_list", testPlotListEmpty)
	t.Run("sanitizer_preserves", testPlotListSanitizerPreserves)
}

func renderPlotListBlock(t *testing.T, block map[string]any, rt PlotListRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderPlotList(&buf, block, rt); err != nil {
		t.Fatalf("RenderPlotList: %v", err)
	}
	return buf.String()
}

func testPlotListProps(t *testing.T) {
	block := map[string]any{"component": "plot_list", "props": map[string]any{"num": 20, "paging": false, "pageurl": "plot/index"}}
	p := PlotListProps(block)
	if p.Num != 20 || p.Paging == nil || *p.Paging != false || p.PageURL != "plot/index" {
		t.Fatalf("props = %+v, want num 20 paging false pageurl plot/index", p)
	}
	// absent props -> defaults (num 30, paging true).
	if p := PlotListProps(map[string]any{"component": "plot_list"}); p.Num != 30 || p.Paging == nil || *p.Paging != true {
		t.Fatalf("absent props = %+v, want defaults", p)
	}
}

func testPlotListRender(t *testing.T) {
	rt := PlotListRuntime{
		Items:     []plotlist.Item{{VodID: 1, VodName: "剧情1"}},
		DetailURL: func(it plotlist.Item) string { return "/plot/1" },
	}
	block := map[string]any{"component": "plot_list", "props": map[string]any{"num": 30}}
	out := renderPlotListBlock(t, block, rt)
	if !strings.Contains(out, `data-component="plot_list"`) || !strings.Contains(out, "剧情1") {
		t.Fatalf("cards missing: %s", out)
	}
}

func testPlotListEmpty(t *testing.T) {
	out := renderPlotListBlock(t, map[string]any{"component": "plot_list"}, PlotListRuntime{})
	if !strings.Contains(out, `data-component="plot_list"`) {
		t.Fatalf("shell missing: %s", out)
	}
}

func testPlotListSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "plot/index",
		"regions": {
			"content": [{"component": "plot_list", "props": {"num": 30, "paging": true, "pageurl": "plot/index"}}]
		}
	}`)
	out := s.SanitizePbPage("plot/index", page)
	b := blockByComponent(asPage(out), "content", "plot_list")
	if b == nil {
		t.Fatal("plot_list block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if phpIntCast(props["num"]) != 30 || props["paging"] != true || props["pageurl"] != "plot/index" {
		t.Fatalf("sanitized props = %v, want num 30 paging true pageurl plot/index", props)
	}
}
