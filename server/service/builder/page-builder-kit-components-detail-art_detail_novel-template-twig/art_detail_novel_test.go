package artdetailnoveltemplate

import (
	"bytes"
	"html/template"
	"strings"
	"testing"
)

func renderString(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, Resolve(cfg)); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return buf.String()
}

// collapseWS squashes every run of whitespace to a single space and trims, so
// structural comparisons are insensitive to the cosmetic line-wrapping the Twig
// engine would otherwise introduce.
func collapseWS(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// sampleArt is a fully-populated novel detail record used by the positive
// structural tests.
func sampleArt() Art {
	return Art{
		ArtID:      7,
		ArtName:    "剑来",
		ArtPic:     "/uploads/art/7.jpg",
		ArtBlurb:   "<p>一个小镇少年<b>一步一步</b>成长为剑客。</p>",
		ArtContent: "<p>第一章正文……</p>",
		ArtClass:   "玄幻,热血,剑来",
		ArtTag:     "热血,仙侠",
		ArtHits:    12345,
		ArtUp:      678,
		ArtAuthor:  "烽火戏诸侯",
		ArtFrom:    "来源站",
		ArtTime:    "2026-12-01",
		TypeName:   "玄幻",
		TypeURL:    "/type/2/xuanhuan",
		FavID:      99,
		PageList: []Page{
			{Page: 1, Title: "第一章 少年"},
			{Page: 2, Title: "第二章 出山"},
			{Page: 3},
		},
	}
}

// TestComponentIdentity asserts the metadata matches the v11 component.json.
func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "art_detail_novel" {
		t.Fatalf("ID = %q, want art_detail_novel", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_art_detail_novel" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "detail" || m.Kind != "detail" {
		t.Fatalf("Category/Kind = %q/%q, want detail/detail", m.Category, m.Kind)
	}
	if m.Palette {
		t.Fatalf("Palette = true, want false (full-page detail block)")
	}
	if len(m.PeerStyles) != 0 {
		t.Fatalf("PeerStyles = %v, want empty", m.PeerStyles)
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("Assets = %v, want css=style.css js=script.js", m.Assets)
	}
	if len(m.Context.PageTypes) != 1 || m.Context.PageTypes[0] != "detail" {
		t.Fatalf("PageTypes = %v, want [detail]", m.Context.PageTypes)
	}
	if len(m.Context.Requires) != 0 {
		t.Fatalf("Requires = %v, want empty", m.Context.Requires)
	}
}

// TestSchema asserts the props schema matches component.json: two boolean
// toggles defaulting to true with the show_toc/show_intro traits.
func TestSchema(t *testing.T) {
	s := Schema()
	if len(s) != 2 {
		t.Fatalf("Schema has %d entries, want 2: %v", len(s), s)
	}
	for name, want := range map[string]PropSchema{
		"show_toc":   {Type: "boolean", Default: true, Trait: "show_toc"},
		"show_intro": {Type: "boolean", Default: true, Trait: "show_intro"},
	} {
		got, ok := s[name]
		if !ok {
			t.Fatalf("Schema missing prop %q", name)
		}
		if got.Type != want.Type || got.Default != want.Default || got.Trait != want.Trait {
			t.Fatalf("Schema[%q] = %+v, want %+v", name, got, want)
		}
	}
}

// TestResolveNilPropsDefaultsOn asserts unset show_toc/show_intro default to
// true (the v11 `is defined ? value : true` chain).
func TestResolveNilPropsDefaultsOn(t *testing.T) {
	d := Resolve(Config{Art: Art{ArtID: 1, ArtBlurb: "简介", PageList: []Page{{Page: 1}}}})
	if !d.ShowTOC {
		t.Fatalf("ShowTOC = false, want true (nil show_toc defaults on)")
	}
	if !d.ShowIntro {
		t.Fatalf("ShowIntro = false, want true (nil show_intro defaults on)")
	}
}

// TestResolveExplicitFalseTurnsOff asserts an explicit false is honored (the
// pointer distinguishes it from "unset").
func TestResolveExplicitFalseTurnsOff(t *testing.T) {
	p := DefaultProps()
	p.ShowToc = boolPtr(false)
	p.ShowIntro = boolPtr(false)
	d := Resolve(Config{Props: p, Art: Art{ArtID: 1, ArtBlurb: "简介", ArtContent: "正文", PageList: []Page{{Page: 1}}}})
	if d.ShowTOC {
		t.Fatalf("ShowTOC = true, want false (explicit false)")
	}
	if d.ShowIntro {
		t.Fatalf("ShowIntro = true, want false (explicit false)")
	}
}

// TestResolveEmptyArtRendersNothing asserts art_id 0 produces an empty render
// (the v11 `{% if obj.art_id|default(0) %}` guard).
func TestResolveEmptyArtRendersNothing(t *testing.T) {
	if got := renderString(t, Config{Art: Art{ArtID: 0, ArtName: "x"}}); got != "" {
		t.Fatalf("art_id 0 must render empty, got: %q", got)
	}
}

// TestRenderFullStructure asserts the complete v11 markup structure in document
// order for a populated novel with chapters.
func TestRenderFullStructure(t *testing.T) {
	got := collapseWS(renderString(t, Config{Art: sampleArt()}))
	ordered := []string{
		`<div class="pb-art-detail cinema-stage cinema-stage--novel" data-component="art_detail_novel">`,
		`<header class="media-hero media-hero--novel">`,
		`<div class="media-hero__bg media-hero__bg--novel" style="background-image:url('/uploads/art/7.jpg')" aria-hidden="true"></div>`,
		`<div class="media-hero__shade media-hero__shade--novel" aria-hidden="true"></div>`,
		`<a class="media-hero__poster media-hero__poster--book is-playable" href="/art/7/1" data-lang-aria-label="manga_read_now" aria-label="开始阅读">`,
		`<img data-cover src="/uploads/art/7.jpg" alt="剑来" width="196" height="261" decoding="async" fetchpriority="high">`,
		`<span class="media-hero__poster-play media-hero__poster-play--read" aria-hidden="true"></span>`,
		`<h1 class="media-hero__title">剑来</h1>`,
		`<a class="media-hero__tag media-hero__tag--type" href="/type/2/xuanhuan">玄幻</a>`,
		`<span class="media-hero__tag media-hero__tag--keyword">热血</span>`,
		`<p class="media-hero__meta">`,
		`<span class="media-hero__meta-author">烽火戏诸侯</span>`,
		`<span class="media-hero__meta-day">2026-12-01</span>`,
		`<ul class="media-hero__stats" data-lang-aria-label="art_detail_data_aria" aria-label="数据">`,
		`<li class="media-hero__stat media-hero__stat--hits">`,
		`<li class="media-hero__stat media-hero__stat--up">`,
		`<li class="media-hero__stat media-hero__stat--ch">`,
		`<p class="media-hero__desc">一个小镇少年 一步一步 成长为剑客。</p>`,
		`<a class="media-hero__play media-hero__play--read" href="/art/7/1" data-lang="manga_read_now">开始阅读</a>`,
		`<div class="media-hero__follow mac_ulog is_fav" data-type="2" data-mid="2" data-id="7" data-uid="99" role="button" tabindex="0" aria-pressed="true">`,
		`<span data-lang="string_isfav">已收藏</span>`,
		`<section class="media-panel media-panel--cinema pb-art-detail__toc" id="media-eps">`,
		`<span data-lang="art_read_toc">目录</span>`,
		`<span data-lang="string_art_toc_total_prefix">共</span> 3 <span data-lang="string_art_toc_total_suffix">章</span>`,
		`<a href="/art/7/1">`,
		`<span class="art-toc__no">1</span>`,
		`<span class="art-toc__title">第一章 少年</span>`,
		`<a href="/art/7/2">`,
		`<span class="art-toc__no">2</span>`,
		`<span class="art-toc__title">第二章 出山</span>`,
		`<a href="/art/7/3">`,
		`<span class="art-toc__no">3</span>`,
		`<span class="art-toc__title"><span data-lang="pb_chapter_n" data-lang-vars='{"n": 3}'>第3章</span></span>`,
		`<section class="media-panel media-panel--cinema pb-art-detail__intro" id="media-intro-blurb">`,
		`<h2 class="media-panel__title" data-lang="string_play_jj">简介</h2>`,
		`<div class="media-panel__body prose">一个小镇少年 一步一步 成长为剑客。</div>`,
	}
	pos := 0
	for _, want := range ordered {
		idx := strings.Index(got[pos:], want)
		if idx < 0 {
			t.Fatalf("structure missing %q\nfull: %s", want, got)
		}
		pos += idx + len(want)
	}
}

// TestRenderStatsValues asserts the three hero stats render their labels, i18n
// keys and values in order.
func TestRenderStatsValues(t *testing.T) {
	got := collapseWS(renderString(t, Config{Art: sampleArt()}))
	for _, want := range []string{
		`<em>12345</em><span class="media-hero__stat-label" data-lang="string_stat_reads">阅读</span>`,
		`<em>678</em><span class="media-hero__stat-label" data-lang="string_stat_likes">点赞</span>`,
		`<em>3</em><span class="media-hero__stat-label" data-lang="string_art_chapter_unit">章</span>`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("stats missing %q\nfull: %s", want, got)
		}
	}
}

// TestRenderKeywordTagsMergeDedupeLimit asserts mac_txt_merge dedupes, drops
// the type-name duplicate and caps at 4 keywords.
func TestRenderKeywordTagsMergeDedupeLimit(t *testing.T) {
	art := sampleArt()
	art.ArtClass = "玄幻,热血,剑来,仙侠,都市,悬疑" // 6 raw tags; 热血 duplicated in ArtTag
	art.ArtTag = "热血,仙侠"
	got := collapseWS(renderString(t, Config{Art: art}))
	// class_tags|slice(0,4) = [玄幻,热血,剑来,仙侠]; 玄幻 is dropped (== type_name),
	// so exactly three keyword spans render. 都市 (5th) and 悬疑 (6th) are sliced.
	kw := []string{"热血", "剑来", "仙侠"}
	for _, k := range kw {
		if !strings.Contains(got, `class="media-hero__tag media-hero__tag--keyword">`+k+`</span>`) {
			t.Fatalf("keyword %q missing\nfull: %s", k, got)
		}
	}
	for _, absent := range []string{"都市", "悬疑"} {
		if strings.Contains(got, absent+"</span>") {
			t.Fatalf("keyword %q must be sliced away (beyond the first 4): %s", absent, got)
		}
	}
	// 玄幻 must appear exactly once (as the type tag, not duplicated as keyword).
	if got != "" && strings.Count(got, ">玄幻</") != 1 {
		t.Fatalf("type name must not be duplicated as keyword: %s", got)
	}
}

// TestRenderAuthorFallsBackToFrom asserts the author falls back to art_from when
// art_author is empty.
func TestRenderAuthorFallsBackToFrom(t *testing.T) {
	art := sampleArt()
	art.ArtAuthor = ""
	got := collapseWS(renderString(t, Config{Art: art}))
	if !strings.Contains(got, `<span class="media-hero__meta-author">来源站</span>`) {
		t.Fatalf("author fallback missing: %s", got)
	}
}

// TestRenderNoPagesShowsContentSection asserts that with no page list and a
// body, the 正文 panel is emitted (raw HTML verbatim) and no TOC is shown.
func TestRenderNoPagesShowsContentSection(t *testing.T) {
	art := sampleArt()
	art.PageList = nil
	got := renderString(t, Config{Art: art})
	if strings.Contains(got, "id=\"media-eps\"") {
		t.Fatalf("TOC must not render without pages: %s", got)
	}
	if !strings.Contains(got, `<div class="media-panel__body prose"><p>第一章正文……</p></div>`) {
		t.Fatalf("raw content section missing: %s", got)
	}
	// The read/favourite play link must not render (no read_url without pages).
	if strings.Contains(got, "is-playable") {
		t.Fatalf("poster must not be playable without pages: %s", got)
	}
	if strings.Contains(got, "media-hero__play") {
		t.Fatalf("read button must not render without pages: %s", got)
	}
}

// TestRenderShowTocFalseFallsToContent asserts show_toc=false skips the TOC and
// falls through to the raw body panel.
func TestRenderShowTocFalseFallsToContent(t *testing.T) {
	p := DefaultProps()
	p.ShowToc = boolPtr(false)
	got := renderString(t, Config{Props: p, Art: sampleArt()})
	if strings.Contains(got, "id=\"media-eps\"") {
		t.Fatalf("TOC must not render when show_toc=false: %s", got)
	}
	if !strings.Contains(got, "id=\"media-intro\"") {
		t.Fatalf("raw content section must render when show_toc=false: %s", got)
	}
}

// TestRenderShowIntroFalseSkipsIntro asserts show_intro=false skips the 简介
// panel but keeps the TOC.
func TestRenderShowIntroFalseSkipsIntro(t *testing.T) {
	p := DefaultProps()
	p.ShowIntro = boolPtr(false)
	got := renderString(t, Config{Props: p, Art: sampleArt()})
	if strings.Contains(got, "id=\"media-intro-blurb\"") {
		t.Fatalf("intro panel must not render when show_intro=false: %s", got)
	}
	if !strings.Contains(got, "id=\"media-eps\"") {
		t.Fatalf("TOC must still render when show_intro=false: %s", got)
	}
}

// TestRenderNotFavourited asserts fav_id 0 renders "收藏", empty data-uid and
// aria-pressed=false.
func TestRenderNotFavourited(t *testing.T) {
	art := sampleArt()
	art.FavID = 0
	got := collapseWS(renderString(t, Config{Art: art}))
	if !strings.Contains(got, `<span data-lang="string_fav">收藏</span>`) {
		t.Fatalf("收藏 label missing: %s", got)
	}
	if !strings.Contains(got, `data-uid="" `) && !strings.Contains(got, `data-uid="" role`) {
		t.Fatalf("data-uid must be empty: %s", got)
	}
	if !strings.Contains(got, `aria-pressed="false"`) {
		t.Fatalf("aria-pressed must be false: %s", got)
	}
	if strings.Contains(got, "is_fav") {
		t.Fatalf("is_fav must not render when not favourited: %s", got)
	}
}

// TestRenderAdSlotsVerbatim asserts the four theme_ads slot HTML blobs are
// emitted verbatim, in order, like Twig's safe-Markup capture.
func TestRenderAdSlotsVerbatim(t *testing.T) {
	cfg := Config{
		Art: sampleArt(),
		Ads: Ads{
			Icon1:   template.HTML(`<div data-slot="icon1">I</div>`),
			All:     template.HTML(`<div data-slot="all">A</div>`),
			ArtW:    template.HTML(`<div data-slot="art_w">W</div>`),
			Banner1: template.HTML(`<div data-slot="banner1">B</div>`),
		},
	}
	got := collapseWS(renderString(t, cfg))
	ordered := []string{
		`<div data-slot="icon1">I</div>`,
		`<div data-slot="all">A</div>`,
		`<div data-slot="art_w">W</div>`,
		`<div data-slot="banner1">B</div>`,
	}
	pos := 0
	for _, want := range ordered {
		idx := strings.Index(got[pos:], want)
		if idx < 0 {
			t.Fatalf("ad slot missing/in-order %q\nfull: %s", want, got)
		}
		pos += idx + len(want)
	}
}

// TestRenderEscapesTitle asserts a hostile title is HTML-escaped in text and
// attribute contexts (no injected markup).
func TestRenderEscapesTitle(t *testing.T) {
	art := sampleArt()
	art.ArtName = `<script>alert(1)</script>&"<b>x</b>"`
	got := renderString(t, Config{Art: art})
	if strings.Contains(got, "<script>") || strings.Contains(got, "<b>") {
		t.Fatalf("hostile title must not inject markup: %s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;") {
		t.Fatalf("title must be escaped: %s", got)
	}
}

// TestRenderRejectsDangerousReadURL asserts a javascript: read URL is filtered
// by the html/template URL-scheme filter.
func TestRenderRejectsDangerousReadURL(t *testing.T) {
	cfg := Config{
		Art: sampleArt(),
		Resolvers: Resolvers{
			ReadURL: func(id, page int) string { return "javascript:alert(1)" },
		},
	}
	got := renderString(t, cfg)
	if strings.Contains(got, "javascript:") {
		t.Fatalf("javascript: read URL must be filtered: %s", got)
	}
	if !strings.Contains(got, "ZgotmplZ") {
		t.Fatalf("expected filtered-URL sentinel: %s", got)
	}
}

// TestRenderRejectsDangerousCoverURL asserts a javascript: cover URL is filtered
// in the img src (URL context) and does not survive the style attr.
func TestRenderRejectsDangerousCoverURL(t *testing.T) {
	cfg := Config{
		Art: sampleArt(),
		Resolvers: Resolvers{
			CoverURL: func(string) string { return "javascript:alert(1)" },
		},
	}
	got := renderString(t, cfg)
	if strings.Contains(got, "javascript:") {
		t.Fatalf("javascript: cover URL must be filtered: %s", got)
	}
	if !strings.Contains(got, "ZgotmplZ") {
		t.Fatalf("expected filtered-URL sentinel: %s", got)
	}
}

// TestRenderDefaultReadURLClampsPage asserts the default read route clamps
// page to >= 1 and returns "" for id < 1.
func TestRenderDefaultReadURLClampsPage(t *testing.T) {
	if got := DefaultReadURL(7, 0); got != "/art/7/1" {
		t.Fatalf("DefaultReadURL(7,0) = %q, want /art/7/1", got)
	}
	if got := DefaultReadURL(7, -3); got != "/art/7/1" {
		t.Fatalf("DefaultReadURL(7,-3) = %q, want /art/7/1", got)
	}
	if got := DefaultReadURL(0, 1); got != "" {
		t.Fatalf("DefaultReadURL(0,1) = %q, want empty", got)
	}
}

// TestPlainTextStripsTagsAndEntities asserts the `plain_text` equivalent:
// entities decoded, tags stripped to a space, whitespace collapsed, trimmed.
func TestPlainTextStripsTagsAndEntities(t *testing.T) {
	cases := []struct{ in, want string }{
		{`<p>hello&nbsp;world</p>`, "hello world"},
		{`a<br>b`, "a b"},
		{`<!-- hidden -->x`, "x"},
		{`&amp;&quot;&#39;`, `&"'`},
		{`  多个   空白  `, "多个 空白"},
		{"", ""},
	}
	for _, c := range cases {
		if got := plainText(c.in); got != c.want {
			t.Fatalf("plainText(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestTxtMerge asserts mac_txt_merge semantics: empty second returns the first,
// merge dedupes preserving first-list order, both-empty returns "".
func TestTxtMerge(t *testing.T) {
	if got := txtMerge("a,b", ""); got != "a,b" {
		t.Fatalf("txtMerge(a,b, '') = %q, want a,b", got)
	}
	if got := txtMerge("a,b", "b,c"); got != "a,b,c" {
		t.Fatalf("txtMerge(a,b | b,c) = %q, want a,b,c", got)
	}
	if got := txtMerge("", ""); got != "" {
		t.Fatalf("txtMerge('', '') = %q, want empty", got)
	}
}

// TestIntroSlicingAndEllipsis asserts the teaser is capped at 160 runes with a
// trailing ellipsis when longer.
func TestIntroSlicingAndEllipsis(t *testing.T) {
	long := strings.Repeat("字", 200)
	art := Art{ArtID: 1, ArtBlurb: long, PageList: []Page{{Page: 1}}}
	d := Resolve(Config{Art: art})
	if runeLen(d.IntroSliced) != 160 {
		t.Fatalf("IntroSliced len = %d, want 160", runeLen(d.IntroSliced))
	}
	if !d.IntroHasMore {
		t.Fatalf("IntroHasMore = false, want true for 200-rune intro")
	}
	got := renderString(t, Config{Art: art})
	if !strings.Contains(got, "…") {
		t.Fatalf("ellipsis missing for over-long intro: %s", got)
	}
}

// TestRenderNoTwigArtifacts asserts no Twig/PHP residue survives in the Go
// output.
func TestRenderNoTwigArtifacts(t *testing.T) {
	got := renderString(t, Config{Art: sampleArt()})
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?php", "mac_url(", "mac_txt_merge", "|raw", "plain_text"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("output must not contain %q: %s", forbidden, got)
		}
	}
}

// TestRenderDeterministic asserts equal input renders byte-identically across
// repeated calls.
func TestRenderDeterministic(t *testing.T) {
	cfg := Config{Art: sampleArt()}
	first := renderString(t, cfg)
	for i := 0; i < 3; i++ {
		if got := renderString(t, cfg); got != first {
			t.Fatalf("render is not deterministic: call %d differs", i+2)
		}
	}
}
