package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	plotdetail "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-plot_detail-template-twig"
)

// TestPB34 is the PB34 entry: it locks the plot_detail component wiring — the
// page-tree -> HTML chain through the plotdetail component — under stable
// sub-test names so `go test -run '^TestPB34$'` selects every case instead of
// matching zero tests.
func TestPB34(t *testing.T) {
	t.Run("render_current_plot", testPlotDetailCurrent)
	t.Run("empty_plot_list", testPlotDetailEmpty)
	t.Run("page_clamp", testPlotDetailPageClamp)
	t.Run("prev_next_nav", testPlotDetailNav)
	t.Run("escaping_name", testPlotDetailEscaping)
	t.Run("sanitizer_preserves", testPlotDetailSanitizerPreserves)
}

func renderPlotDetailBlock(t *testing.T, block map[string]any, rt PlotDetailRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderPlotDetail(&buf, block, rt); err != nil {
		t.Fatalf("RenderPlotDetail: %v", err)
	}
	return buf.String()
}

func testPlotDetailCurrent(t *testing.T) {
	rt := PlotDetailRuntime{
		Context: plotdetail.Context{VodID: 9, VodName: "片", Page: 2},
		Plots:   map[int]plotdetail.Plot{1: {Name: "第1集", Detail: "剧情1"}, 2: {Name: "第2集", Detail: "剧情2"}},
	}
	out := renderPlotDetailBlock(t, map[string]any{"component": "plot_detail"}, rt)
	if !strings.Contains(out, `data-component="plot_detail"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	// current page 2 -> 第2集 + 剧情2.
	if !strings.Contains(out, "第2集") || !strings.Contains(out, "剧情2") {
		t.Fatalf("current plot missing: %s", out)
	}
	// episode picker marks page 2 active.
	if !strings.Contains(out, `is-active`) {
		t.Fatal("episode picker must mark the current page active")
	}
}

func testPlotDetailEmpty(t *testing.T) {
	rt := PlotDetailRuntime{Context: plotdetail.Context{VodID: 9}}
	out := renderPlotDetailBlock(t, map[string]any{"component": "plot_detail"}, rt)
	// no plots -> fallback title + empty summary.
	if !strings.Contains(out, `data-lang="plot_cur_episode_default"`) {
		t.Fatal("empty plots must render the 本集剧情 fallback")
	}
	if !strings.Contains(out, `data-lang="plot_no_summary"`) {
		t.Fatal("empty detail must render the 本集暂无剧情简介 fallback")
	}
}

func testPlotDetailPageClamp(t *testing.T) {
	// page < 1 clamps to 1 (plots[1] shown).
	rt := PlotDetailRuntime{
		Context: plotdetail.Context{VodID: 9, Page: 0},
		Plots:   map[int]plotdetail.Plot{1: {Name: "第1集", Detail: "剧情1"}},
	}
	out := renderPlotDetailBlock(t, map[string]any{"component": "plot_detail"}, rt)
	if !strings.Contains(out, "第1集") {
		t.Fatal("page 0 must clamp to page 1")
	}
}

func testPlotDetailNav(t *testing.T) {
	rt := PlotDetailRuntime{
		Context: plotdetail.Context{VodID: 9, Page: 2},
		Plots:   map[int]plotdetail.Plot{1: {Name: "1"}, 2: {Name: "2"}, 3: {Name: "3"}},
	}
	out := renderPlotDetailBlock(t, map[string]any{"component": "plot_detail"}, rt)
	// page 2 has both prev (page 1) and next (page 3).
	if !strings.Contains(out, `data-lang="pb_prev_ep"`) || !strings.Contains(out, `data-lang="pb_next_ep"`) {
		t.Fatal("page 2 must render both prev and next")
	}
	// page 1 has no prev.
	rt.Context.Page = 1
	out = renderPlotDetailBlock(t, map[string]any{"component": "plot_detail"}, rt)
	if strings.Contains(out, `data-lang="pb_prev_ep"`) {
		t.Fatal("page 1 must not render prev")
	}
}

func testPlotDetailEscaping(t *testing.T) {
	rt := PlotDetailRuntime{
		Context: plotdetail.Context{VodID: 9},
		Plots:   map[int]plotdetail.Plot{1: {Name: `<script>alert(1)</script>`, Detail: "<b>x</b>"}},
	}
	out := renderPlotDetailBlock(t, map[string]any{"component": "plot_detail"}, rt)
	if strings.Contains(out, `<script>`) {
		t.Fatal("plot name must be HTML-escaped")
	}
	if strings.Contains(out, "<b>") {
		t.Fatal("plot detail must be HTML-escaped")
	}
}

func testPlotDetailSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "plot/detail",
		"regions": {
			"content": [{"component": "plot_detail", "props": {}}]
		}
	}`)
	out := s.SanitizePbPage("plot/detail", page)
	b := blockByComponent(asPage(out), "content", "plot_detail")
	if b == nil {
		t.Fatal("plot_detail block dropped from content")
	}
	if b["component"] != "plot_detail" {
		t.Fatalf("component = %v, want plot_detail", b["component"])
	}
}
