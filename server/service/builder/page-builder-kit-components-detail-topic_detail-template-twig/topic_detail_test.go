package topicdetail

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"
)

// TestD06 is the D06 (builder) entry for this component slice. `go test -run
// '^TestD06$'` selects every case below instead of silently matching zero.
func TestD06(t *testing.T) {
	t.Run("schema_matches_component_json", testSchema)
	t.Run("component_meta_matches_component_json", testComponentMeta)
	t.Run("default_props", testDefaultProps)
	t.Run("validate_num_bounds_and_sort_enum", testValidate)
	t.Run("normalize_default_chain", testNormalize)
	t.Run("render_positive_full", testRenderFull)
	t.Run("render_positive_fav_state", testRenderFav)
	t.Run("render_positive_data_lang", testRenderDataLang)
	t.Run("render_positive_ads_banner1", testRenderAds)
	t.Run("render_positive_show_intro_false", testRenderShowIntroFalse)
	t.Run("render_positive_vod_sort_disabled", testRenderVodSortDisabled)
	t.Run("render_positive_vod_sort_default_time", testRenderVodSortDefaultTime)
	t.Run("render_positive_num_slice", testRenderNumSlice)
	t.Run("render_positive_vod_sort_fetch_num", testRenderVodSortFetchNum)
	t.Run("render_negative_zero_topic_id", testRenderZeroTopicID)
	t.Run("render_negative_no_optional_sections", testRenderNoOptional)
	t.Run("render_negative_empty_content_hides_intro", testRenderEmptyContent)
	t.Run("render_negative_sort_enabled_no_rel_falls_back", testRenderSortNoRel)
	t.Run("render_negative_escapes_xss", testRenderEscape)
	t.Run("render_positive_content_raw", testRenderContentRaw)
}

func render(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render() error: %v", err)
	}
	return buf.String()
}

func cardResolver() Card {
	return func(w io.Writer, item Item) error {
		_, err := fmt.Fprintf(w, `<article class="pb-vod-card" data-id="%v"></article>`, item)
		return err
	}
}

func artRowResolver() ArtRow {
	return func(w io.Writer, item Item) error {
		_, err := fmt.Fprintf(w, `<a class="pb-art-row pb-art-row--text-only" data-id="%v"></a>`, item)
		return err
	}
}

func adsResolver() Ads {
	return func(w io.Writer, slot string) error {
		_, err := fmt.Fprintf(w, `<div class="pb-theme-ads" data-slot="%s"></div>`, slot)
		return err
	}
}

func vodFeedResolver() VodFeed {
	return func(num int, ids, by string) []Item {
		return []Item{by}
	}
}

func artFeedResolver() ArtFeed {
	return func(num int, ids, by string) []Item {
		return []Item{"art-" + by}
	}
}

// baseConfig returns a Config for a populated topic in the three-tab sort mode
// (VodSort=true, TopicRelVod non-empty) with a deterministic card/row/ads/feed
// resolver set.
func baseConfig() Config {
	cfg := DefaultConfig()
	cfg.Context = Context{
		TopicID:      9,
		TopicPic:     "topic-9.jpg",
		TopicName:    "测试专题",
		TopicSub:     "专题副题",
		TopicContent: "<p>专题介绍</p>",
		TopicHits:    100,
		TopicUp:      10,
		TopicDown:    2,
		TopicCount:   20,
		TopicRelVod:  "1,2,3",
		TopicRelArt:  "4,5",
	}
	cfg.Card = cardResolver()
	cfg.ArtRow = artRowResolver()
	cfg.Ads = adsResolver()
	cfg.VodFeed = vodFeedResolver()
	cfg.ArtFeed = artFeedResolver()
	return cfg
}

func testSchema(t *testing.T) {
	s := Schema()
	if len(s) != 8 {
		t.Fatalf("Schema() = %d entries, want 8", len(s))
	}

	// num: number, default 0, min 0, max 999.
	num, ok := s["num"]
	if !ok {
		t.Fatalf("Schema() missing prop %q", "num")
	}
	if num.Type != "number" || num.Default != DefaultNum {
		t.Errorf("num type/default = %q/%v, want number/0", num.Type, num.Default)
	}
	if num.Min == nil || *num.Min != NumMin || num.Max == nil || *num.Max != NumMax {
		t.Errorf("num min/max = %v/%v, want 0/999", num.Min, num.Max)
	}
	if num.Trait != "count" {
		t.Errorf("num trait = %q, want count", num.Trait)
	}

	// vod_sort_default: enum hits|time|duration, default hits.
	vd, ok := s["vod_sort_default"]
	if !ok {
		t.Fatalf("Schema() missing prop %q", "vod_sort_default")
	}
	if vd.Type != "enum" || vd.Default != DefaultVodSortDefault || vd.Trait != "vod_sort_default" {
		t.Errorf("vod_sort_default type/default/trait = %q/%v/%q, want enum/hits/vod_sort_default",
			vd.Type, vd.Default, vd.Trait)
	}
	if len(vd.Values) != 3 || fmt.Sprint(vd.Values) != "[hits time duration]" {
		t.Errorf("vod_sort_default values = %v, want [hits time duration]", vd.Values)
	}

	// The remaining six props (type + trait).
	checks := []struct {
		name, typ, trait string
		def              any
	}{
		{"show_intro", "boolean", "show_intro", true},
		{"vod_title", "string", "title", VodTitleFallback},
		{"vod_title_lang", "string", "title_lang", DefaultVodTitleLang},
		{"art_title", "string", "title", ArtTitleFallback},
		{"art_title_lang", "string", "title_lang", DefaultArtTitleLang},
		{"vod_sort", "boolean", "vod_sort", true},
	}
	for _, c := range checks {
		e, ok := s[c.name]
		if !ok {
			t.Fatalf("Schema() missing prop %q", c.name)
		}
		if e.Type != c.typ || e.Trait != c.trait || e.Default != c.def {
			t.Errorf("props.%s = %+v, want type=%q trait=%q default=%v", c.name, e, c.typ, c.trait, c.def)
		}
	}
}

func testComponentMeta(t *testing.T) {
	m := Component()
	if m.ID != "topic_detail" {
		t.Fatalf("ID = %q, want topic_detail", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_topic_detail" {
		t.Fatalf("LabelKey = %q, want admin/themedesign/pb_block_topic_detail", m.LabelKey)
	}
	if m.Category != "detail" || m.Kind != "detail" || m.Palette {
		t.Fatalf("category/kind/palette = %q/%q/%v, want detail/detail/false", m.Category, m.Kind, m.Palette)
	}
	if len(m.PeerStyles) != 0 {
		t.Fatalf("peer_styles = %v, want []", m.PeerStyles)
	}
	if got := m.Assets["css"]; got != "style.css" {
		t.Fatalf("assets.css = %q, want style.css", got)
	}
	if got := m.Assets["js"]; got != "script.js" {
		t.Fatalf("assets.js = %q, want script.js", got)
	}
	if len(m.Props) != 8 {
		t.Fatalf("meta props = %d, want 8", len(m.Props))
	}
	if len(m.Context.PageTypes) != 1 || m.Context.PageTypes[0] != "detail" {
		t.Fatalf("pageTypes = %v, want [detail]", m.Context.PageTypes)
	}
	if len(m.Context.Requires) != 0 {
		t.Fatalf("requires = %v, want []", m.Context.Requires)
	}
}

func testDefaultProps(t *testing.T) {
	p := DefaultProps()
	want := Props{
		ShowIntro:      true,
		Num:            0,
		VodTitle:       "专题影片",
		VodTitleLang:   "topic_vod_title",
		ArtTitle:       "相关文章",
		ArtTitleLang:   "string_topic_arts",
		VodSort:        true,
		VodSortDefault: "hits",
	}
	if p != want {
		t.Fatalf("DefaultProps() = %+v, want %+v", p, want)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("DefaultProps().Validate() = %v, want nil", err)
	}
}

func testValidate(t *testing.T) {
	for _, n := range []int{NumMin, 5, NumMax} {
		if err := (Props{Num: n, VodSortDefault: "hits"}).Validate(); err != nil {
			t.Errorf("Props{num:%d}.Validate() = %v, want nil", n, err)
		}
	}
	for _, n := range []int{NumMin - 1, NumMax + 1, -3} {
		if err := (Props{Num: n, VodSortDefault: "hits"}).Validate(); err == nil {
			t.Errorf("Props{num:%d}.Validate() = nil, want error", n)
		}
	}
	for _, k := range []string{"hits", "time", "duration"} {
		if err := (Props{Num: 0, VodSortDefault: k}).Validate(); err != nil {
			t.Errorf("Props{vod_sort_default:%q}.Validate() = %v, want nil", k, err)
		}
	}
	for _, k := range []string{"", "score", "HITS"} {
		if err := (Props{Num: 0, VodSortDefault: k}).Validate(); err == nil {
			t.Errorf("Props{vod_sort_default:%q}.Validate() = nil, want error", k)
		}
	}
}

func testNormalize(t *testing.T) {
	cases := []struct {
		in   Props
		want Props
	}{
		{Props{ShowIntro: false, Num: 0, VodTitle: "", VodTitleLang: "", ArtTitle: "", ArtTitleLang: "", VodSort: false, VodSortDefault: ""},
			Props{ShowIntro: false, Num: 0, VodTitle: VodTitleFallback, VodTitleLang: DefaultVodTitleLang, ArtTitle: ArtTitleFallback, ArtTitleLang: DefaultArtTitleLang, VodSort: false, VodSortDefault: DefaultVodSortDefault}},
		{Props{ShowIntro: true, Num: -5, VodTitle: "自定义", VodTitleLang: "k1", ArtTitle: "A", ArtTitleLang: "k2", VodSort: true, VodSortDefault: "time"},
			Props{ShowIntro: true, Num: -5, VodTitle: "自定义", VodTitleLang: "k1", ArtTitle: "A", ArtTitleLang: "k2", VodSort: true, VodSortDefault: "time"}},
		// invalid vod_sort_default coerced to hits; other zero fields defaulted.
		{Props{VodSortDefault: "score"},
			Props{VodTitle: VodTitleFallback, VodTitleLang: DefaultVodTitleLang, ArtTitle: ArtTitleFallback, ArtTitleLang: DefaultArtTitleLang, VodSortDefault: DefaultVodSortDefault}},
		// whitespace-only title is not "empty" in Twig |default semantics.
		{Props{VodTitle: "  ", VodTitleLang: "x", ArtTitle: " ", ArtTitleLang: "y", VodSortDefault: "duration"},
			Props{VodTitle: "  ", VodTitleLang: "x", ArtTitle: " ", ArtTitleLang: "y", VodSortDefault: "duration"}},
		// num above max is passed through (min/max are schema, not render, bounds).
		{Props{Num: 1500, VodSortDefault: "hits"},
			Props{Num: 1500, VodTitle: VodTitleFallback, VodTitleLang: DefaultVodTitleLang, ArtTitle: ArtTitleFallback, ArtTitleLang: DefaultArtTitleLang, VodSortDefault: "hits"}},
	}
	for i, c := range cases {
		if got := NormalizeProps(c.in); got != c.want {
			t.Errorf("case %d: NormalizeProps(%+v) = %+v, want %+v", i, c.in, got, c.want)
		}
	}
}

func testRenderFull(t *testing.T) {
	out := render(t, baseConfig())

	for _, want := range []string{
		`<div class="pb-topic-detail" data-component="topic_detail">`,
		// breadcrumb.
		`<a href="/" data-lang="string_home">首页</a>`,
		`<a href="/topic" data-lang="string_topic">专题</a>`,
		`<span class="pb-topic-detail__crumb-cur">测试专题</span>`,
		// header.
		`<img data-cover src="topic-9.jpg" alt="测试专题" width="320" height="180" decoding="async" fetchpriority="high">`,
		`<h1 class="pb-topic-detail__title">测试专题</h1>`,
		`<p class="pb-topic-detail__sub">专题副题</p>`,
		// stats (each non-zero row).
		`<li><em>100</em><span data-lang="string_hits">人气</span></li>`,
		`<li><em>10</em><span data-lang="string_up">顶</span></li>`,
		`<li><em>2</em><span data-lang="string_hate">踩</span></li>`,
		`<li><em>20</em><span data-lang="admin/topic/count">收录</span></li>`,
		// follow button (no fav → plain).
		`<div class="pb-topic-detail__follow mac_ulog" data-type="2" data-mid="3" data-id="9" data-uid="" role="button" tabindex="0">`,
		`<span data-lang="string_fav">收藏</span>`,
		// ads banner1.
		`<div class="pb-theme-ads" data-slot="banner1"></div>`,
		// intro (raw content).
		`<section class="pb-topic-detail__panel" id="topic-intro">`,
		`<h2 class="pb-topic-detail__panel-title" data-lang="string_topic_introduction">专题介绍</h2>`,
		`<div class="pb-topic-detail__panel-body prose"><p>专题介绍</p></div>`,
		// vod panel (sort mode).
		`<section class="pb-topic-detail__panel pb-topic-detail__vod pb-cover pb-cover--poster-h pb-cover--landscape" id="topic-vod" data-vod-sort-default="hits">`,
		`<h2 class="pb-topic-detail__panel-title">专题影片</h2>`,
		// three tabs, hits active.
		`<button type="button" class="pb-topic-detail__vod-sort-tab is-on" data-vod-sort="hits" role="tab" aria-selected="true" data-lang="string_topic_vod_sort_hot">热门排行</button>`,
		`<button type="button" class="pb-topic-detail__vod-sort-tab" data-vod-sort="time" role="tab" aria-selected="false" data-lang="string_topic_vod_sort_time">最新更新</button>`,
		`<button type="button" class="pb-topic-detail__vod-sort-tab" data-vod-sort="duration" role="tab" aria-selected="false" data-lang="string_topic_vod_sort_duration">时长排序</button>`,
		// three panels: hits visible, time/duration hidden.
		`<div class="bili-grid pb-topic-detail__grid" data-vod-sort-panel="hits"><article class="pb-vod-card" data-id="hits"></article></div>`,
		`<div class="bili-grid pb-topic-detail__grid" data-vod-sort-panel="time" hidden><article class="pb-vod-card" data-id="time"></article></div>`,
		`<div class="bili-grid pb-topic-detail__grid" data-vod-sort-panel="duration" hidden><article class="pb-vod-card" data-id="duration"></article></div>`,
		// art panel (text-only rows re-fetched by time).
		`<section class="pb-topic-detail__panel pb-topic-detail__art" id="topic-art">`,
		`<h2 class="pb-topic-detail__panel-title">相关文章</h2>`,
		`<a class="pb-art-row pb-art-row--text-only" data-id="art-time"></a>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("full output missing %q:\n%s", want, out)
		}
	}
	// Default LangKnown nil → no data-lang on the panel titles.
	if strings.Contains(out, `data-lang="topic_vod_title"`) || strings.Contains(out, `data-lang="string_topic_arts"`) {
		t.Errorf("nil LangKnown must not emit panel-title data-lang:\n%s", out)
	}
}

func testRenderFav(t *testing.T) {
	cfg := baseConfig()
	cfg.FavID = func(topicID int) int { return 77 }
	out := render(t, cfg)

	for _, want := range []string{
		`<div class="pb-topic-detail__follow mac_ulog is_fav" data-type="2" data-mid="3" data-id="9" data-uid="77" role="button" tabindex="0">`,
		`<span data-lang="string_isfav">已收藏</span>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("fav output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, `data-lang="string_fav"`) {
		t.Errorf("fav state must not render the non-fav label:\n%s", out)
	}
}

func testRenderDataLang(t *testing.T) {
	cfg := baseConfig()
	cfg.LangKnown = func(title, lang string) bool { return true }
	out := render(t, cfg)

	for _, want := range []string{
		`<h2 class="pb-topic-detail__panel-title" data-lang="topic_vod_title">专题影片</h2>`,
		`<h2 class="pb-topic-detail__panel-title" data-lang="string_topic_arts">相关文章</h2>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("known i18n key should emit data-lang, missing %q:\n%s", want, out)
		}
	}

	cfg.LangKnown = func(title, lang string) bool { return false }
	out = render(t, cfg)
	if strings.Contains(out, `data-lang="topic_vod_title"`) || strings.Contains(out, `data-lang="string_topic_arts"`) {
		t.Errorf("unknown i18n key must not emit panel-title data-lang:\n%s", out)
	}
	if !strings.Contains(out, `<h2 class="pb-topic-detail__panel-title">专题影片</h2>`) {
		t.Errorf("title should still render without data-lang:\n%s", out)
	}
}

func testRenderAds(t *testing.T) {
	cfg := baseConfig()
	var got []string
	cfg.Ads = func(w io.Writer, slot string) error {
		got = append(got, slot)
		_, err := fmt.Fprintf(w, `<div class="pb-theme-ads" data-slot="%s"></div>`, slot)
		return err
	}
	render(t, cfg)

	if len(got) != 1 || got[0] != "banner1" {
		t.Fatalf("Ads slot calls = %v, want [banner1]", got)
	}

	// nil resolver renders no ads.
	cfg = baseConfig()
	cfg.Ads = nil
	out := render(t, cfg)
	if strings.Contains(out, "pb-theme-ads") {
		t.Errorf("nil Ads must render nothing:\n%s", out)
	}
}

func testRenderShowIntroFalse(t *testing.T) {
	cfg := baseConfig()
	cfg.Props.ShowIntro = false
	out := render(t, cfg)

	if strings.Contains(out, "topic-intro") || strings.Contains(out, "专题介绍") {
		t.Errorf("show_intro=false must hide the intro panel:\n%s", out)
	}
	if !strings.Contains(out, `id="topic-vod"`) || !strings.Contains(out, `id="topic-art"`) {
		t.Errorf("show_intro=false should not drop the vod/art panels:\n%s", out)
	}
}

func testRenderVodSortDisabled(t *testing.T) {
	cfg := baseConfig()
	cfg.Props.VodSort = false
	out := render(t, cfg)

	// No sort tablist / default marker; single grid with the re-fetched time
	// list (pre-filled VodList is empty + rel ids present).
	if strings.Contains(out, "data-vod-sort") || strings.Contains(out, `role="tablist"`) {
		t.Errorf("vod_sort=false must not render sort tabs/markers:\n%s", out)
	}
	if !strings.Contains(out, `<div class="bili-grid pb-topic-detail__grid"><article class="pb-vod-card" data-id="time"></article></div>`) {
		t.Errorf("vod_sort=false should render a single time list grid:\n%s", out)
	}
}

func testRenderVodSortDefaultTime(t *testing.T) {
	cfg := baseConfig()
	cfg.Props.VodSortDefault = "time"
	out := render(t, cfg)

	if !strings.Contains(out, `data-vod-sort-default="time"`) {
		t.Errorf("vod_sort_default=time should mark the section default:\n%s", out)
	}
	// time tab active, hits tab inactive.
	if !strings.Contains(out, `<button type="button" class="pb-topic-detail__vod-sort-tab is-on" data-vod-sort="time" role="tab" aria-selected="true" data-lang="string_topic_vod_sort_time">最新更新</button>`) {
		t.Errorf("time tab should be active:\n%s", out)
	}
	if !strings.Contains(out, `<button type="button" class="pb-topic-detail__vod-sort-tab" data-vod-sort="hits" role="tab" aria-selected="false" data-lang="string_topic_vod_sort_hot">热门排行</button>`) {
		t.Errorf("hits tab should be inactive:\n%s", out)
	}
	// time panel visible, hits panel hidden.
	if !strings.Contains(out, `<div class="bili-grid pb-topic-detail__grid" data-vod-sort-panel="time"><article class="pb-vod-card" data-id="time"></article></div>`) {
		t.Errorf("time panel should be visible:\n%s", out)
	}
	if !strings.Contains(out, `<div class="bili-grid pb-topic-detail__grid" data-vod-sort-panel="hits" hidden><article class="pb-vod-card" data-id="hits"></article></div>`) {
		t.Errorf("hits panel should be hidden:\n%s", out)
	}
}

func testRenderNumSlice(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Context = Context{TopicID: 2, TopicName: "T", VodList: []Item{101, 202, 303}}
	cfg.Props.VodSort = false
	cfg.Props.Num = 2
	cfg.Card = cardResolver()
	out := render(t, cfg)

	if !strings.Contains(out, `data-id="101"`) || !strings.Contains(out, `data-id="202"`) {
		t.Errorf("num=2 should keep the first two items:\n%s", out)
	}
	if strings.Contains(out, `data-id="303"`) {
		t.Errorf("num=2 should drop the third item:\n%s", out)
	}
}

func testRenderVodSortFetchNum(t *testing.T) {
	// positive num caps the sort-mode re-fetch.
	cfg := baseConfig()
	cfg.Props.Num = 5
	var calls []int
	cfg.VodFeed = func(num int, ids, by string) []Item {
		calls = append(calls, num)
		return []Item{by}
	}
	render(t, cfg)
	if len(calls) != 3 {
		t.Fatalf("sort mode VodFeed calls = %d, want 3", len(calls))
	}
	for _, n := range calls {
		if n != 5 {
			t.Errorf("sort mode VodFeed num = %d, want 5", n)
		}
	}

	// default num=0 → fetch_num 999.
	cfg = baseConfig()
	calls = nil
	cfg.VodFeed = func(num int, ids, by string) []Item {
		calls = append(calls, num)
		return []Item{by}
	}
	render(t, cfg)
	for _, n := range calls {
		if n != 999 {
			t.Errorf("default num VodFeed num = %d, want 999", n)
		}
	}
}

func testRenderZeroTopicID(t *testing.T) {
	cfg := baseConfig()
	cfg.Context.TopicID = 0
	out := render(t, cfg)
	if out != "" {
		t.Fatalf("zero TopicID should render nothing, got:\n%s", out)
	}
}

func testRenderNoOptional(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Context = Context{TopicID: 5, TopicPic: "t5.jpg", TopicName: "无名专题"}
	out := render(t, cfg)

	for _, want := range []string{
		`data-component="topic_detail"`,
		`<span class="pb-topic-detail__crumb-cur">无名专题</span>`,
		`<img data-cover src="t5.jpg" alt="无名专题"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no-optional output missing %q:\n%s", want, out)
		}
	}
	for _, forbidden := range []string{
		"topic-intro", "topic-vod", "topic-art",
		"pb-theme-ads", "pb-topic-detail__sub", "is_fav",
	} {
		if strings.Contains(out, forbidden) {
			t.Errorf("no-optional output must not contain %q:\n%s", forbidden, out)
		}
	}
	// The stats <ul> is always emitted (v11), but with zero stats no <li> rows.
	if !strings.Contains(out, `<ul class="pb-topic-detail__stats">`) {
		t.Errorf("stats ul should always render:\n%s", out)
	}
	for _, label := range []string{"人气", "顶", "踩", "收录"} {
		if strings.Contains(out, label) {
			t.Errorf("zero stats must not emit the %q row:\n%s", label, out)
		}
	}
}

func testRenderEmptyContent(t *testing.T) {
	cfg := baseConfig()
	cfg.Context.TopicContent = "   \n\t  " // whitespace-only → intro hidden
	out := render(t, cfg)

	if strings.Contains(out, "topic-intro") {
		t.Errorf("whitespace-only topic_content must hide the intro panel:\n%s", out)
	}
}

func testRenderSortNoRel(t *testing.T) {
	// vod_sort=true but no related-vod ids → single-list fallback (v11 sets
	// vod_sort_enabled=false in that branch).
	cfg := DefaultConfig()
	cfg.Context = Context{TopicID: 7, TopicName: "T", VodList: []Item{"v1"}}
	cfg.Card = cardResolver()
	out := render(t, cfg)

	if strings.Contains(out, "data-vod-sort") || strings.Contains(out, `role="tablist"`) {
		t.Errorf("sort without rel ids must fall back to single list:\n%s", out)
	}
	if !strings.Contains(out, `<div class="bili-grid pb-topic-detail__grid"><article class="pb-vod-card" data-id="v1"></article></div>`) {
		t.Errorf("single-list fallback missing the pre-filled card:\n%s", out)
	}
}

func testRenderEscape(t *testing.T) {
	cfg := baseConfig()
	cfg.Context.TopicName = `<img src=x onerror=alert(1)>`
	cfg.Context.TopicPic = `"><svg onload=alert(1)>`
	cfg.Context.TopicSub = `<script>alert(1)</script>`
	cfg.Context.TopicContent = ""
	out := render(t, cfg)

	for _, forbidden := range []string{
		`<img src=x onerror=alert(1)>`,
		`"><svg onload=alert(1)>`,
		`<script>alert(1)</script>`,
	} {
		if strings.Contains(out, forbidden) {
			t.Errorf("hostile input was not escaped: %q present in:\n%s", forbidden, out)
		}
	}
	if !strings.Contains(out, "&lt;img") || !strings.Contains(out, "&lt;script") {
		t.Errorf("expected escaped entities (&lt;img / &lt;script) in output:\n%s", out)
	}
}

func testRenderContentRaw(t *testing.T) {
	cfg := baseConfig()
	cfg.Context.TopicContent = `<p>富文本 <b>加粗</b></p>`
	out := render(t, cfg)

	// v11 `{{ obj.topic_content|raw }}`: content is emitted verbatim (admin-authored
	// rich text), unlike topic_name which is escaped.
	if !strings.Contains(out, `<div class="pb-topic-detail__panel-body prose"><p>富文本 <b>加粗</b></p></div>`) {
		t.Errorf("topic_content should be emitted raw:\n%s", out)
	}
}
