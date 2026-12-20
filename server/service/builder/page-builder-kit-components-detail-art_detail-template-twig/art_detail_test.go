package artdetailtemplate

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

// sampleArt is a fully-populated article detail record used by the positive
// structural tests.
func sampleArt() Art {
	return Art{
		ArtID:      7,
		TypeID:     2,
		ArtName:    "剑来",
		ArtPic:     "/uploads/art/7.jpg",
		ArtBlurb:   "<p>一个小镇少年<b>一步一步</b>成长为剑客。</p>",
		ArtContent: "<p>第一章正文……</p>",
		ArtClass:   "玄幻,热血,剑来",
		ArtTag:     "热血,仙侠",
		ArtHits:    12345,
		ArtRemarks: "共12章",
		ArtAuthor:  "烽火戏诸侯",
		ArtFrom:    "来源站",
		ArtTime:    "2026-12-01",
		TypeName:   "玄幻",
		TypeURL:    "/type/2/xuanhuan",
		FavID:      99,
		LikeID:     5,
		LikeCount:  678,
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
	if m.ID != "art_detail" {
		t.Fatalf("ID = %q, want art_detail", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_art_detail" {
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
// toggles defaulting to true, the card enum (poster-h/poster-v default
// poster-v) and the ratio string (default "default").
func TestSchema(t *testing.T) {
	s := Schema()
	if len(s) != 4 {
		t.Fatalf("Schema has %d entries, want 4: %v", len(s), s)
	}
	card, ok := s["card"]
	if !ok || card.Type != "enum" || card.Default != "poster-v" || card.Trait != "card" {
		t.Fatalf("Schema[card] = %+v, want enum/poster-v/card", card)
	}
	if len(card.Values) != 2 || card.Values[0] != "poster-h" || card.Values[1] != "poster-v" {
		t.Fatalf("Schema[card].Values = %v, want [poster-h poster-v]", card.Values)
	}
	for name, want := range map[string]PropSchema{
		"show_toc":   {Type: "boolean", Default: true, Trait: "show_toc"},
		"show_intro": {Type: "boolean", Default: true, Trait: "show_intro"},
		"ratio":      {Type: "string", Default: "default", Trait: "cover_ratio"},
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

// TestSchemaExcludesShowCover asserts the template-only show_cover prop is not
// part of the component.json schema (the designer cannot see it).
func TestSchemaExcludesShowCover(t *testing.T) {
	if _, ok := Schema()["show_cover"]; ok {
		t.Fatalf("show_cover must not be in Schema() (not declared in component.json)")
	}
}

// TestValidateCardRejectsUnknown asserts the strict card enum check rejects an
// unknown value (the render-time counterpart coerces instead).
func TestValidateCardRejectsUnknown(t *testing.T) {
	if err := (Props{Card: "poster-h"}).Validate(); err != nil {
		t.Fatalf("valid card rejected: %v", err)
	}
	if err := (Props{Card: "poster-v"}).Validate(); err != nil {
		t.Fatalf("valid card rejected: %v", err)
	}
	if err := (Props{Card: ""}).Validate(); err != nil {
		t.Fatalf("unset card rejected: %v", err)
	}
	if err := (Props{Card: "foo"}).Validate(); err == nil {
		t.Fatalf("unknown card must be rejected")
	}
}

// TestResolveNilPropsDefaultsOn asserts unset show_toc/show_intro/show_cover
// default to true (the v11 `is defined ? value : true` chain).
func TestResolveNilPropsDefaultsOn(t *testing.T) {
	d := Resolve(Config{Art: Art{ArtID: 1, ArtBlurb: "简介", ArtPic: "x.jpg", PageList: []Page{{Page: 1}}}})
	if !d.ShowTOC {
		t.Fatalf("ShowTOC = false, want true (nil show_toc defaults on)")
	}
	if !d.ShowIntro {
		t.Fatalf("ShowIntro = false, want true (nil show_intro defaults on)")
	}
	if !d.HasCover {
		t.Fatalf("HasCover = false, want true (nil show_cover defaults on with a cover pic)")
	}
}

// TestResolveExplicitFalseTurnsOff asserts an explicit false is honored (the
// pointer distinguishes it from "unset").
func TestResolveExplicitFalseTurnsOff(t *testing.T) {
	p := DefaultProps()
	p.ShowToc = boolPtr(false)
	p.ShowIntro = boolPtr(false)
	p.ShowCover = boolPtr(false)
	d := Resolve(Config{Props: p, Art: Art{ArtID: 1, ArtBlurb: "简介", ArtPic: "x.jpg", ArtContent: "正文", PageList: []Page{{Page: 1}}}})
	if d.ShowTOC {
		t.Fatalf("ShowTOC = true, want false (explicit false)")
	}
	if d.ShowIntro {
		t.Fatalf("ShowIntro = true, want false (explicit false)")
	}
	if d.HasCover {
		t.Fatalf("HasCover = true, want false (explicit show_cover=false)")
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
// order for a populated article with chapters.
func TestRenderFullStructure(t *testing.T) {
	got := collapseWS(renderString(t, Config{Art: sampleArt()}))
	ordered := []string{
		`<div class="pb-art-detail cinema-stage cinema-stage--novel pb-art-detail--layout-v10 content-detail-app pb-art-detail--has-cover pb-cover pb-cover--poster-v pb-cover--ratio-3-4" data-component="art_detail" data-mac-art-detail data-mac-art-id="7">`,
		`<header class="media-hero media-hero--novel pb-art-detail__hero-cinema">`,
		`<div class="media-hero__bg media-hero__bg--novel" style="background-image:url('/uploads/art/7.jpg')" aria-hidden="true"></div>`,
		`<div class="media-hero__shade media-hero__shade--novel" aria-hidden="true"></div>`,
		`<nav class="media-hero__crumb" aria-label="breadcrumb">`,
		`<a href="/" data-lang="string_home">首页</a>`,
		`<a href="/art" data-lang="string_art">小说</a>`,
		`<a href="/type/2/xuanhuan">玄幻</a>`,
		`<span class="media-hero__crumb-cur">剑来</span>`,
		`<a class="media-hero__poster media-hero__poster--book is-playable" data-cover-kind="book" data-cover-auto="fit" data-cover-fit="contain" href="/art/7/1" data-lang-aria-label="manga_read_now" aria-label="开始阅读">`,
		`<img src="/uploads/art/7.jpg" alt="剑来" width="196" height="261" decoding="async" fetchpriority="high" data-cover`,
		`<span class="media-hero__poster-play media-hero__poster-play--read" aria-hidden="true"></span>`,
		`<h1 class="media-hero__title">剑来</h1>`,
		`<a class="media-hero__tag media-hero__tag--type" href="/type/2/xuanhuan">玄幻</a>`,
		`<span class="media-hero__tag media-hero__tag--keyword">热血</span>`,
		`<li class="media-hero__stat media-hero__stat--hits">`,
		`<li class="media-hero__stat media-hero__stat--ch">`,
		`<p class="media-hero__meta"><span>烽火戏诸侯</span><span><span data-lang="art_remarks_chapter_total" data-lang-arg="12">共12章</span></span><span>2026-12-01</span></p>`,
		`<p class="media-hero__desc">一个小镇少年 一步一步 成长为剑客。</p>`,
		`<p class="media-hero__read-progress" data-mac-art-read-progress hidden>`,
		`<a class="media-hero__play media-hero__play--read" href="/art/7/1" data-mac-art-read-btn>`,
		`<img class="ts-icon ts-icon--img ts-icon--channel-art media-hero__play-ico" src="page-builder-components/art_detail/icons/channel-art.svg" alt="" aria-hidden="true" decoding="async" />`,
		`<span data-lang="art_start_read" data-mac-art-read-btn-label>开始阅读</span>`,
		`<div class="media-hero__follow mac_ulog is_fav" data-type="2" data-mid="2" data-id="7" data-uid="99" role="button" tabindex="0">`,
		`<span data-lang="string_isfav">已收藏</span>`,
		`<div class="media-hero__follow media-hero__like mac_ulog is_fav" data-type="6" data-mid="2" data-id="7" data-uid="5" data-lang-on="string_detail_up_done" data-lang-off="string_stat_likes" role="button" tabindex="0">`,
		`<span data-lang="string_detail_up_done">已赞</span>`,
		`<em class="mac_ulog_count">678</em>`,
		`<section class="media-panel media-panel--cinema pb-art-detail__intro pb-art-detail__intro-v10" id="media-intro-blurb">`,
		`<h2 class="media-panel__title" data-lang="string_vod_introduction">剧情介绍</h2>`,
		`<section class="media-panel media-panel--cinema pb-art-detail__toc" id="media-eps">`,
		`<span data-lang="art_read_toc">目录</span>`,
		`<span data-lang="art_read_chapter_total">共</span> 3 <span data-lang="art_read_chapter_unit">章</span>`,
		`<li class="art-toc__item" data-mac-art-toc-item data-page="1">`,
		`<a href="/art/7/1">`,
		`<span class="art-toc__no">1</span>`,
		`<span class="art-toc__title">第一章 少年</span>`,
		`<a href="/art/7/3">`,
		`<span class="art-toc__no">3</span>`,
		`<span class="art-toc__title"><span data-lang="pb_chapter_n" data-lang-vars='{"n": 3}'>第3章</span></span>`,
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

// TestRenderStatsValues asserts the two hero stats render their labels, i18n
// keys and values in order (hits then ch, no "up" stat).
func TestRenderStatsValues(t *testing.T) {
	got := collapseWS(renderString(t, Config{Art: sampleArt()}))
	for _, want := range []string{
		`<em>12345</em><span class="media-hero__stat-label" data-lang="string_stat_reads">阅读</span>`,
		`<em>3</em><span class="media-hero__stat-label" data-lang="string_art_chapter_unit">章</span>`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("stats missing %q\nfull: %s", want, got)
		}
	}
	if strings.Contains(got, `class="media-hero__stat media-hero__stat--up"`) {
		t.Fatalf("art_detail must not render an 'up' hero stat: %s", got)
	}
}

// TestRenderKeywordTagsMergeDedupeLimit asserts mac_txt_merge dedupes, drops
// the type-name duplicate and caps at 4 keywords.
func TestRenderKeywordTagsMergeDedupeLimit(t *testing.T) {
	art := sampleArt()
	art.ArtClass = "玄幻,热血,剑来,仙侠,都市,悬疑"
	art.ArtTag = "热血,仙侠"
	got := collapseWS(renderString(t, Config{Art: art}))
	for _, k := range []string{"热血", "剑来", "仙侠"} {
		if !strings.Contains(got, `class="media-hero__tag media-hero__tag--keyword">`+k+`</span>`) {
			t.Fatalf("keyword %q missing\nfull: %s", k, got)
		}
	}
	for _, absent := range []string{"都市", "悬疑"} {
		if strings.Contains(got, absent+"</span>") {
			t.Fatalf("keyword %q must be sliced away (beyond the first 4): %s", absent, got)
		}
	}
	if strings.Contains(got, `media-hero__tag--keyword">玄幻</span>`) {
		t.Fatalf("type name must not be duplicated as keyword: %s", got)
	}
}

// TestRenderAuthorFallsBackToFrom asserts the author falls back to art_from when
// art_author is empty.
func TestRenderAuthorFallsBackToFrom(t *testing.T) {
	art := sampleArt()
	art.ArtAuthor = ""
	got := collapseWS(renderString(t, Config{Art: art}))
	if !strings.Contains(got, `<p class="media-hero__meta"><span>来源站</span>`) {
		t.Fatalf("author fallback missing: %s", got)
	}
}

// TestRenderNoPagesShowsContentSection asserts that with no page list and a
// body, the 正文 panel is emitted (raw HTML verbatim) and no TOC is shown.
func TestRenderNoPagesShowsContentSection(t *testing.T) {
	art := sampleArt()
	art.PageList = nil
	got := renderString(t, Config{Art: art})
	if strings.Contains(got, `id="media-eps"`) {
		t.Fatalf("TOC must not render without pages: %s", got)
	}
	if !strings.Contains(got, `<div class="media-panel__body prose"><p>第一章正文……</p></div>`) {
		t.Fatalf("raw content section missing: %s", got)
	}
	if strings.Contains(got, "is-playable") {
		t.Fatalf("poster must not be playable without pages: %s", got)
	}
	if strings.Contains(got, "media-hero__play") {
		t.Fatalf("read button must not render without pages: %s", got)
	}
	if strings.Contains(got, "data-mac-art-read-progress") {
		t.Fatalf("read progress must not render without pages: %s", got)
	}
}

// TestRenderShowTocFalseFallsToContent asserts show_toc=false skips the TOC and
// falls through to the raw body panel.
func TestRenderShowTocFalseFallsToContent(t *testing.T) {
	p := DefaultProps()
	p.ShowToc = boolPtr(false)
	got := renderString(t, Config{Props: p, Art: sampleArt()})
	if strings.Contains(got, `id="media-eps"`) {
		t.Fatalf("TOC must not render when show_toc=false: %s", got)
	}
	if !strings.Contains(got, `id="media-intro"`) {
		t.Fatalf("raw content section must render when show_toc=false: %s", got)
	}
}

// TestRenderShowIntroFalseSkipsIntro asserts show_intro=false skips the 剧情介绍
// panel but keeps the TOC.
func TestRenderShowIntroFalseSkipsIntro(t *testing.T) {
	p := DefaultProps()
	p.ShowIntro = boolPtr(false)
	got := renderString(t, Config{Props: p, Art: sampleArt()})
	if strings.Contains(got, `id="media-intro-blurb"`) {
		t.Fatalf("intro panel must not render when show_intro=false: %s", got)
	}
	if !strings.Contains(got, `id="media-eps"`) {
		t.Fatalf("TOC must still render when show_intro=false: %s", got)
	}
}

// TestRenderShowCoverFalseTextOnly asserts show_cover=false renders the
// text-only hero (no poster/backdrop, media-hero--novel-text) while keeping the
// content.
func TestRenderShowCoverFalseTextOnly(t *testing.T) {
	p := DefaultProps()
	p.ShowCover = boolPtr(false)
	got := collapseWS(renderString(t, Config{Props: p, Art: sampleArt()}))
	if strings.Contains(got, "media-hero__poster-box") {
		t.Fatalf("poster box must not render when show_cover=false: %s", got)
	}
	if !strings.Contains(got, `class="media-hero media-hero--novel pb-art-detail__hero-cinema media-hero--novel-text"`) {
		t.Fatalf("text-only hero class missing: %s", got)
	}
	if !strings.Contains(got, "pb-art-detail--no-cover") {
		t.Fatalf("no-cover root class missing: %s", got)
	}
	if strings.Contains(got, "pb-art-detail--has-cover") {
		t.Fatalf("has-cover root class must not render when show_cover=false: %s", got)
	}
}

// TestRenderCoverFrameDefaults asserts a fresh block (no card/ratio) falls back
// to the poster-v / 3-4 cover frame.
func TestRenderCoverFrameDefaults(t *testing.T) {
	got := collapseWS(renderString(t, Config{Art: sampleArt()}))
	if !strings.Contains(got, `pb-cover pb-cover--poster-v pb-cover--ratio-3-4`) {
		t.Fatalf("default cover frame missing: %s", got)
	}
}

// TestRenderTypeCoverOverrides asserts mac_type_cover overrides the card/ratio
// (orient h -> poster-h) and a known ratio yields no inline style.
func TestRenderTypeCoverOverrides(t *testing.T) {
	cfg := Config{
		Art: sampleArt(),
		Resolvers: Resolvers{
			TypeCover: func(int) *TypeCover { return &TypeCover{Ratio: "16-9", Orient: OrientHorizontal} },
		},
	}
	got := collapseWS(renderString(t, cfg))
	if !strings.Contains(got, `pb-cover pb-cover--poster-h pb-cover--ratio-16-9 pb-cover--landscape`) {
		t.Fatalf("type-cover landscape frame missing: %s", got)
	}
	// known ratio -> no inline --pb-cover-ratio style.
	if strings.Contains(got, "--pb-cover-ratio") {
		t.Fatalf("known ratio must not emit inline style: %s", got)
	}
}

// TestRenderTypeCoverVertical asserts orient v -> poster-v.
func TestRenderTypeCoverVertical(t *testing.T) {
	cfg := Config{
		Art: sampleArt(),
		Resolvers: Resolvers{
			TypeCover: func(int) *TypeCover { return &TypeCover{Ratio: "2-3", Orient: OrientVertical} },
		},
	}
	got := collapseWS(renderString(t, cfg))
	if !strings.Contains(got, `pb-cover pb-cover--poster-v pb-cover--ratio-2-3`) {
		t.Fatalf("type-cover portrait frame missing: %s", got)
	}
}

// TestRenderCustomRatioStyle asserts a custom (non-known) ratio produces the
// inline --pb-cover-ratio style.
func TestRenderCustomRatioStyle(t *testing.T) {
	got := collapseWS(renderString(t, Config{Props: Props{Card: "poster-h", Ratio: "21-9"}, Art: sampleArt()}))
	if !strings.Contains(got, `style="--pb-cover-ratio: 21 / 9"`) {
		t.Fatalf("custom ratio inline style missing: %s", got)
	}
	if !strings.Contains(got, `pb-cover--landscape`) {
		t.Fatalf("21-9 (w>h) must classify as landscape: %s", got)
	}
}

// TestRenderChapterRemarks asserts the chapter-count remarks render with the
// data-lang key/arg and a plain remark renders verbatim.
func TestRenderChapterRemarks(t *testing.T) {
	art := sampleArt()
	art.ArtRemarks = "共12章"
	got := collapseWS(renderString(t, Config{Art: art}))
	if !strings.Contains(got, `<span data-lang="art_remarks_chapter_total" data-lang-arg="12">共12章</span>`) {
		t.Fatalf("chapter-count remarks missing: %s", got)
	}
	art.ArtRemarks = "每周三更新"
	got2 := collapseWS(renderString(t, Config{Art: art}))
	if !strings.Contains(got2, `<span>每周三更新</span>`) {
		t.Fatalf("plain remarks missing: %s", got2)
	}
	if strings.Contains(got2, "art_remarks_chapter") {
		t.Fatalf("plain remarks must not get a chapter-count data-lang: %s", got2)
	}
}

// TestRenderNotFavouritedOrLiked asserts fav/like id 0 renders the off labels
// and empty data-uid.
func TestRenderNotFavouritedOrLiked(t *testing.T) {
	art := sampleArt()
	art.FavID = 0
	art.LikeID = 0
	got := collapseWS(renderString(t, Config{Art: art}))
	if !strings.Contains(got, `<span data-lang="string_fav">收藏</span>`) {
		t.Fatalf("收藏 label missing: %s", got)
	}
	if !strings.Contains(got, `<span data-lang="string_stat_likes">点赞</span>`) {
		t.Fatalf("点赞 label missing: %s", got)
	}
	if !strings.Contains(got, `data-uid="" data-lang-on="string_detail_up_done"`) {
		t.Fatalf("like data-uid must be empty: %s", got)
	}
	if strings.Contains(got, `class="media-hero__follow media-hero__like mac_ulog is_fav"`) {
		t.Fatalf("like is_fav must not render when not liked: %s", got)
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
// in the img src and the CSS background contexts.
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

// TestPlainTextStripsTagsAndEntities asserts the `plain_text` equivalent.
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

// TestTxtMerge asserts mac_txt_merge semantics.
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

// TestIntroSlicingAndEllipsis asserts the teaser is capped at 200 runes with a
// trailing ellipsis when longer.
func TestIntroSlicingAndEllipsis(t *testing.T) {
	long := strings.Repeat("字", 210)
	art := Art{ArtID: 1, ArtBlurb: long, PageList: []Page{{Page: 1}}}
	d := Resolve(Config{Art: art})
	if runeLen(d.IntroSliced) != 200 {
		t.Fatalf("IntroSliced len = %d, want 200", runeLen(d.IntroSliced))
	}
	if !d.IntroHasMore {
		t.Fatalf("IntroHasMore = false, want true for 210-rune intro")
	}
	got := renderString(t, Config{Art: art})
	if !strings.Contains(got, "…") {
		t.Fatalf("ellipsis missing for over-long intro: %s", got)
	}
}

// TestIntroFallsBackToContent asserts that with no pages and an empty blurb, the
// intro (and teaser) falls back to the plain-text body.
func TestIntroFallsBackToContent(t *testing.T) {
	art := Art{ArtID: 1, ArtBlurb: "", ArtContent: "<p>正文简介</p>"}
	got := collapseWS(renderString(t, Config{Art: art}))
	if !strings.Contains(got, `>正文简介</`) {
		t.Fatalf("intro must fall back to body plain-text: %s", got)
	}
}

// TestCoverClassesAndStyle asserts the macro equivalents directly.
func TestCoverClassesAndStyle(t *testing.T) {
	if got := coverClasses("poster-v", "3-4"); got != "pb-cover pb-cover--poster-v pb-cover--ratio-3-4" {
		t.Fatalf("coverClasses(poster-v, 3-4) = %q", got)
	}
	if got := coverClasses("poster-h", "16-9"); got != "pb-cover pb-cover--poster-h pb-cover--ratio-16-9 pb-cover--landscape" {
		t.Fatalf("coverClasses(poster-h, 16-9) = %q", got)
	}
	if got := coverClasses("foo", ""); got != "pb-cover pb-cover--poster-h" {
		t.Fatalf("coverClasses(foo, '') = %q, want coerced poster-h", got)
	}
	if got := coverStyle("3-4"); got != "" {
		t.Fatalf("coverStyle(3-4) = %q, want empty (known ratio)", got)
	}
	if got := coverStyle("21-9"); got != "--pb-cover-ratio: 21 / 9" {
		t.Fatalf("coverStyle(21-9) = %q", got)
	}
}

// TestRenderNoTwigArtifacts asserts no Twig/PHP residue survives in the Go
// output.
func TestRenderNoTwigArtifacts(t *testing.T) {
	got := renderString(t, Config{Art: sampleArt()})
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?php", "mac_url(", "mac_txt_merge", "|raw", "plain_text", "mac_type_cover"} {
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
