package plotdetail

import (
	"bytes"
	"strings"
	"testing"
)

// TestD06 is the D06 (builder) entry for this component slice. `go test -run
// '^TestD06$'` selects every case below instead of silently matching zero.
func TestD06(t *testing.T) {
	t.Run("schema_matches_component_json", testSchema)
	t.Run("component_meta_matches_component_json", testComponentMeta)
	t.Run("default_props_empty", testDefaultProps)
	t.Run("render_positive_middle_page", testRenderMiddlePage)
	t.Run("render_positive_first_page_no_prev", testRenderFirstPage)
	t.Run("render_positive_last_page_no_next", testRenderLastPage)
	t.Run("render_positive_ep_name_fallback_to_page", testRenderEpNameFallback)
	t.Run("render_negative_empty_plots", testRenderEmptyPlots)
	t.Run("render_negative_page_below_one_clamped", testRenderPageClamped)
	t.Run("render_negative_page_out_of_range_falls_back", testRenderPageOutOfRange)
	t.Run("render_negative_empty_name_and_detail_fallbacks", testRenderEmptyCur)
	t.Run("render_negative_escapes_xss", testRenderEscape)
	t.Run("url_default_omits_page_one", testDefaultPlotURL)
}

func render(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render() error: %v", err)
	}
	return buf.String()
}

// baseConfig returns a Config with a 3-episode plot list for vod 42.
func baseConfig() Config {
	cfg := DefaultConfig()
	cfg.Context = Context{VodID: 42, VodPic: "cover.jpg", VodName: "测试剧集", Page: 2}
	cfg.Plots = map[int]Plot{
		1: {Name: "第1集", Detail: "第一集剧情简介"},
		2: {Name: "第2集", Detail: "第二集剧情简介"},
		3: {Name: "第3集", Detail: "第三集剧情简介"},
	}
	return cfg
}

func testSchema(t *testing.T) {
	s := Schema()
	if len(s) != 0 {
		t.Fatalf("Schema() = %d entries, want 0 (component.json props = {})", len(s))
	}
	if err := DefaultProps().Validate(); err != nil {
		t.Fatalf("DefaultProps().Validate() = %v, want nil", err)
	}
}

func testComponentMeta(t *testing.T) {
	m := Component()
	if m.ID != "plot_detail" {
		t.Fatalf("ID = %q, want plot_detail", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_plot_detail" {
		t.Fatalf("LabelKey = %q, want admin/themedesign/pb_block_plot_detail", m.LabelKey)
	}
	if m.Category != "detail" || m.Kind != "detail" || m.Palette {
		t.Fatalf("category/kind/palette = %q/%q/%v, want detail/detail/false", m.Category, m.Kind, m.Palette)
	}
	if got := m.Assets["css"]; got != "style.css" {
		t.Fatalf("assets.css = %q, want style.css", got)
	}
	if got := m.Assets["js"]; got != "script.js" {
		t.Fatalf("assets.js = %q, want script.js", got)
	}
	if len(m.Props) != 0 {
		t.Fatalf("meta props = %d, want 0", len(m.Props))
	}
	if len(m.Context.PageTypes) != 1 || m.Context.PageTypes[0] != "detail" {
		t.Fatalf("pageTypes = %v, want [detail]", m.Context.PageTypes)
	}
	if len(m.Context.Requires) != 1 || m.Context.Requires[0] != "vod" {
		t.Fatalf("requires = %v, want [vod]", m.Context.Requires)
	}
}

func testDefaultProps(t *testing.T) {
	if DefaultProps() != (Props{}) {
		t.Fatalf("DefaultProps() should be the zero Props")
	}
}

func testRenderMiddlePage(t *testing.T) {
	out := render(t, baseConfig())

	for _, want := range []string{
		`<div class="pb-plot-detail" data-component="plot_detail">`,
		`class="pb-plot-detail__panel pb-plot-detail__media"`,
		`class="pb-plot-detail__cover"><img class="" data-original="cover.jpg" src="/page-builder-components/_shared/img/cover-fallback.svg" alt="测试剧集">`,
		// current episode (page 2) name + body.
		`<h2 class="pb-plot-detail__panel-title">第2集</h2>`,
		`<div class="pb-plot-detail__body">第二集剧情简介</div>`,
		// prev + next both present on the middle page (prev → page 1 omits
		// the ?page=1 query, matching V10UrlBuilder::clean).
		`class="pb-plot-detail__btn pb-plot-detail__btn--ghost" href="/plot/42" data-lang="pb_prev_ep">上一集</a>`,
		`class="pb-plot-detail__btn" href="/plot/42?page=3" data-lang="pb_next_ep">下一集</a>`,
		// episode picker.
		`data-lang="string_vod_bfdz">选集</h2>`,
		`class="pb-plot-detail__ep" href="/plot/42">第1集</a>`,
		`class="pb-plot-detail__ep is-active" href="/plot/42?page=2">第2集</a>`,
		`class="pb-plot-detail__ep" href="/plot/42?page=3">第3集</a>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("middle-page output missing %q:\n%s", want, out)
		}
	}
	// The summary/empty fallbacks must not leak into the middle-page output.
	if strings.Contains(out, "本集暂无剧情简介") || strings.Contains(out, "plot_cur_episode_default") {
		t.Errorf("unexpected fallback in middle-page output:\n%s", out)
	}
}

func testRenderFirstPage(t *testing.T) {
	cfg := baseConfig()
	cfg.Context.Page = 1
	out := render(t, cfg)

	if !strings.Contains(out, `class="pb-plot-detail__ep is-active" href="/plot/42">第1集</a>`) {
		t.Errorf("first page should mark episode 1 active (page=1 URL):\n%s", out)
	}
	if strings.Contains(out, "pb_prev_ep") {
		t.Errorf("first page must not render a prev button:\n%s", out)
	}
	if !strings.Contains(out, `href="/plot/42?page=2" data-lang="pb_next_ep">下一集</a>`) {
		t.Errorf("first page should render the next button:\n%s", out)
	}
}

func testRenderLastPage(t *testing.T) {
	cfg := baseConfig()
	cfg.Context.Page = 3
	out := render(t, cfg)

	if strings.Contains(out, "pb_next_ep") {
		t.Errorf("last page must not render a next button:\n%s", out)
	}
	if !strings.Contains(out, `href="/plot/42?page=2" data-lang="pb_prev_ep">上一集</a>`) {
		t.Errorf("last page should render the prev button:\n%s", out)
	}
}

func testRenderEpNameFallback(t *testing.T) {
	cfg := baseConfig()
	cfg.Plots[2] = Plot{Detail: "只有简介没有集名"}
	out := render(t, cfg)

	// ep.name empty → fall back to the page number as the link text.
	if !strings.Contains(out, `href="/plot/42?page=2">2</a>`) {
		t.Errorf("empty ep.name should fall back to the page number:\n%s", out)
	}
	// The episode list still has three <a> entries (the container div is
	// .pb-plot-detail__eps, which must not be counted).
	if c := strings.Count(out, "<a class=\"pb-plot-detail__ep"); c != 3 {
		t.Errorf("expected 3 episode entries, got %d:\n%s", c, out)
	}
}

func testRenderEmptyPlots(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Context = Context{VodID: 7, VodPic: "x.jpg", VodName: "无剧情"}
	out := render(t, cfg)

	// No plots: no episode picker, no nav, default title + empty summary.
	if strings.Contains(out, "string_vod_bfdz") || strings.Contains(out, "pb-plot-detail__eps") {
		t.Errorf("empty plots must not render the episode picker:\n%s", out)
	}
	if strings.Contains(out, "pb-plot-detail__nav") && strings.Contains(out, "pb-plot-detail__btn") {
		t.Errorf("empty plots must not render prev/next buttons:\n%s", out)
	}
	for _, want := range []string{
		`data-lang="plot_cur_episode_default">本集剧情</span>`,
		`class="pb-plot-detail__empty" data-lang="plot_no_summary">本集暂无剧情简介</p>`,
		// cover still renders.
		`data-original="x.jpg"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("empty-plots output missing %q:\n%s", want, out)
		}
	}
}

func testRenderPageClamped(t *testing.T) {
	cfg := baseConfig()
	cfg.Context.Page = 0 // param.page < 1 → clamp to 1
	out := render(t, cfg)

	if !strings.Contains(out, `class="pb-plot-detail__ep is-active" href="/plot/42">第1集</a>`) {
		t.Errorf("page<1 should clamp to page 1:\n%s", out)
	}
	if !strings.Contains(out, `<h2 class="pb-plot-detail__panel-title">第1集</h2>`) {
		t.Errorf("clamped page should render episode 1 title:\n%s", out)
	}
}

func testRenderPageOutOfRange(t *testing.T) {
	cfg := baseConfig()
	cfg.Context.Page = 99 // beyond range → cur falls back to plots[1]
	out := render(t, cfg)

	// cur = plots[1], so title/body come from episode 1.
	if !strings.Contains(out, `<h2 class="pb-plot-detail__panel-title">第1集</h2>`) {
		t.Errorf("out-of-range page should fall back to episode 1 title:\n%s", out)
	}
	// Neither prev nor next renders: the template's `is defined` checks fail for
	// both page 98 and page 100 (the list keys are 1..3), so the nav is empty.
	if strings.Contains(out, "pb_next_ep") || strings.Contains(out, "pb_prev_ep") {
		t.Errorf("out-of-range page must not render prev/next buttons:\n%s", out)
	}
	// No episode is marked active (page 99 matches none of 1..3).
	if strings.Contains(out, "is-active") {
		t.Errorf("out-of-range page should not mark any episode active:\n%s", out)
	}
}

func testRenderEmptyCur(t *testing.T) {
	cfg := baseConfig()
	cfg.Plots[2] = Plot{} // empty name + detail
	out := render(t, cfg)

	if !strings.Contains(out, `data-lang="plot_cur_episode_default">本集剧情</span>`) {
		t.Errorf("empty cur.name should render the default title span:\n%s", out)
	}
	if !strings.Contains(out, `class="pb-plot-detail__empty" data-lang="plot_no_summary">本集暂无剧情简介</p>`) {
		t.Errorf("empty cur.detail should render the empty summary paragraph:\n%s", out)
	}
	if strings.Contains(out, "<script") {
		t.Errorf("output should not contain raw script tags:\n%s", out)
	}
}

func testRenderEscape(t *testing.T) {
	cfg := baseConfig()
	cfg.Context.VodName = `<img src=x onerror=alert(1)>`
	cfg.Context.VodPic = `"><svg onload=alert(1)>`
	cfg.Plots[2] = Plot{Name: `<b>第2集</b>`, Detail: `<script>alert(1)</script>剧情`}
	out := render(t, cfg)

	for _, forbidden := range []string{
		`<script>alert(1)</script>`,
		`<img src=x onerror=alert(1)>`,
		`<b>第2集</b>`,
		`"><svg onload=alert(1)>`,
	} {
		if strings.Contains(out, forbidden) {
			t.Errorf("hostile input was not escaped: %q present in:\n%s", forbidden, out)
		}
	}
	// The escaped text must still be present in its neutralized form.
	if !strings.Contains(out, "第2集") {
		t.Errorf("escaped episode name should still contain the text:\n%s", out)
	}
}

func testDefaultPlotURL(t *testing.T) {
	cases := []struct {
		vodID int
		page  int
		want  string
	}{
		{42, 1, "/plot/42"},
		{42, 0, "/plot/42"}, // page <= 1 omits the query
		{42, -3, "/plot/42"},
		{42, 2, "/plot/42?page=2"},
		{7, 10, "/plot/7?page=10"},
	}
	for _, c := range cases {
		if got := DefaultPlotURL(c.vodID, c.page); got != c.want {
			t.Errorf("DefaultPlotURL(%d, %d) = %q, want %q", c.vodID, c.page, got, c.want)
		}
	}
}
