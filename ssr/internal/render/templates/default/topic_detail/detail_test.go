package topicdetail

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// sampleTopic returns a well-formed topic with two related items (one vod, one
// art) for the positive cases.
func sampleTopic() Topic {
	return Topic{
		ID:      1,
		Name:    "年度盘点",
		Sub:     "2025 合集",
		Pic:     "/pic/t1.jpg",
		Blurb:   "精选年度佳作[em:1]合集说明",
		Content: "<p>正文段落</p><img src=\"/pic/body.jpg\">",
		Hits:    12345,
		Up:      67,
		Fav:     89,
	}
}

func sampleItems() []RelatedItem {
	return []RelatedItem{
		{Mid: 1, ID: 10, Name: "影片甲", Pic: "/pic/v1.jpg", Hits: 100, UpdatedAt: "2025-12-01"},
		{Mid: 2, ID: 20, Name: "文章乙", Pic: "/pic/a1.jpg", Hits: 0, UpdatedAt: "2025-12-02"},
	}
}

// TestRenderTopicDetailNoJSFirstScreen locks the default theme topic detail
// first screen: a standalone document whose title, description, keywords,
// canonical and body attributes are server-rendered, with no <script>.
func TestRenderTopicDetailNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "默认站",
		Canonical: "https://example.test/topic/1",
		Lang:      "zh-Hans",
		Topic:     sampleTopic(),
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<body id="topicDetailPage" class="topic-detail-body topic_wrap">`) {
		t.Errorf("v11 body id + class missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="topic-detail-root" data-detail-id="1">`) {
		t.Errorf("v11 topic-detail-root + data-detail-id missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>年度盘点 - 默认站</title>") {
		t.Errorf("document title missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/topic/1"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `lang="zh-Hans"`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
}

// TestRenderTopicDetailTitleAndMeta locks the v11 title block and the
// seo_des/seo_key → topicd_des/topicd_key fallback chains.
func TestRenderTopicDetailTitleAndMeta(t *testing.T) {
	got := render(t, Page{
		SiteName:   "默认站",
		TopicdName: "专题",
		TopicdDes:  "站点专题描述",
		TopicdKey:  "站点专题关键词",
		Topic: Topic{
			ID:       1,
			Name:     "年度盘点",
			SeoTitle: "自定义标题",
			SeoDes:   "自定义描述",
			SeoKey:   "自定义关键词",
		},
	})

	if !strings.Contains(got, "<title>自定义标题_专题 - 默认站</title>") {
		t.Errorf("title with seo_title + topicd_name suffix missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="自定义描述">`) {
		t.Errorf("seo_des description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="自定义关键词">`) {
		t.Errorf("seo_key keywords meta missing:\n%s", got)
	}

	// Fallback: seo_title/seo_des/seo_key empty → name + topicd_*.
	got = render(t, Page{
		SiteName:   "默认站",
		TopicdName: "专题",
		TopicdDes:  "站点专题描述",
		TopicdKey:  "站点专题关键词",
		Topic:      Topic{ID: 1, Name: "年度盘点"},
	})
	if !strings.Contains(got, "<title>年度盘点_专题 - 默认站</title>") {
		t.Errorf("title fallback (name + topicd_name) missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="站点专题描述">`) {
		t.Errorf("topicd_des fallback description missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="站点专题关键词">`) {
		t.Errorf("topicd_key fallback keywords missing:\n%s", got)
	}
}

// TestRenderTopicDetailSocialMeta locks the v11 SocialMeta Open Graph / Twitter
// Card tags (og:type=article) and the intentional JSON-LD omission (D05 H.3).
func TestRenderTopicDetailSocialMeta(t *testing.T) {
	got := render(t, Page{
		SiteName:  "默认站",
		Canonical: "https://example.test/topic/1",
		Topic: Topic{
			ID:       1,
			Name:     "年度盘点",
			SeoTitle: "盘点标题",
			SeoDes:   "盘点描述",
			Pic:      "/pic/t1.jpg",
		},
	})

	if !strings.Contains(got, `<meta property="og:type" content="article">`) {
		t.Errorf("og:type must be article:\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:title" content="盘点标题">`) {
		t.Errorf("og:title (seo_title) missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:description" content="盘点描述">`) {
		t.Errorf("og:description missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:url" content="https://example.test/topic/1">`) {
		t.Errorf("og:url missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:image" content="/pic/t1.jpg">`) {
		t.Errorf("og:image missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="twitter:card" content="summary_large_image">`) {
		t.Errorf("twitter:card missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="twitter:title" content="盘点标题">`) {
		t.Errorf("twitter:title missing:\n%s", got)
	}
	if strings.Contains(got, "application/ld+json") {
		t.Errorf("JSON-LD structured data must be omitted (D05 H.3 pending):\n%s", got)
	}
}

// TestRenderTopicDetailSocialDescriptionFallback locks the og:description
// fallback: when seo_des/topicd_des are empty the blurb (stripped, ≤150 runes)
// feeds og:description/twitter:description.
func TestRenderTopicDetailSocialDescriptionFallback(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Topic: Topic{
			ID:    1,
			Name:  "年度盘点",
			Blurb: "<b>精选</b>年度佳作合集说明",
		},
	})

	if !strings.Contains(got, `<meta property="og:description" content="精选年度佳作合集说明">`) {
		t.Errorf("og:description blurb fallback missing:\n%s", got)
	}
	// The <meta name="description"> has no blurb fallback in v11, so it is absent.
	if strings.Contains(got, `<meta name="description" content="精选年度佳作合集说明">`) {
		t.Errorf("plain description meta must not fall back to blurb:\n%s", got)
	}
}

// TestRenderTopicDetailHero locks the server-rendered hero: cover, scrim,
// appbar (inert back button + title), the 合集 badge and the h1 + subtitle.
func TestRenderTopicDetailHero(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Topic: sampleTopic()})

	if !strings.Contains(got, `<img class="topic-detail-hero-img" src="/pic/t1.jpg" alt="年度盘点" width="1200" height="360" loading="lazy" decoding="async">`) {
		t.Errorf("hero cover img missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="topic-detail-appbar-title" id="topicDetailAppbarTitle">年度盘点</p>`) {
		t.Errorf("appbar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" class="topic-detail-appbar-back" id="topicDetailAppbarBack" title="返回"`) {
		t.Errorf("appbar back button missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="string_topic_feed_badge" class="topic-detail-hero-badge">合集</span>`) {
		t.Errorf("hero 合集 badge missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="topic-detail-title">年度盘点 <small>2025 合集</small></h1>`) {
		t.Errorf("h1 title + subtitle missing:\n%s", got)
	}
}

// TestRenderTopicDetailBlurbEmReplace locks the v11 `blurb|em_replace` (no
// |raw) behaviour: the [em:N] marker expands to an <img> string that is then
// escaped, so it never becomes a live image.
func TestRenderTopicDetailBlurbEmReplace(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Topic:    Topic{ID: 1, Name: "年度盘点", Blurb: "简介[em:1]说明"},
	})

	if !strings.Contains(got, "&lt;img src=") {
		t.Errorf("em_replace <img> must be escaped:\n%s", got)
	}
	if strings.Contains(got, `<img src="/static/images/face/1.gif"`) {
		t.Errorf("em_replace <img> must not render as a live image:\n%s", got)
	}
	if !strings.Contains(got, "简介") || !strings.Contains(got, "说明") {
		t.Errorf("blurb text around the marker missing:\n%s", got)
	}
}

// TestRenderTopicDetailContent locks the 正文 rendering: rich content is emitted
// as escaped plain text (the documented divergence from v11 |raw).
func TestRenderTopicDetailContent(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Topic:    Topic{ID: 1, Name: "年度盘点", Content: "<p>正文</p><img src=x>"},
	})

	if !strings.Contains(got, `class="topic-detail-desc topic-detail-desc--plain"`) {
		t.Errorf("content wrapper missing:\n%s", got)
	}
	if !strings.Contains(got, "&lt;p&gt;正文&lt;/p&gt;") {
		t.Errorf("content <p> must be escaped plain text:\n%s", got)
	}
	if strings.Contains(got, "<img src=x>") {
		t.Errorf("content must not emit raw HTML:\n%s", got)
	}
	// The content wrapper is followed by the trailing <hr>.
	if strings.Count(got, `<hr class="topic-detail-divider">`) < 2 {
		t.Errorf("content trailing <hr> missing:\n%s", got)
	}
}

// TestRenderTopicDetailStats locks the stats row: hits with data-mac-hits, the
// inert up/fav stat links with mid=3 hooks and the svg icons.
func TestRenderTopicDetailStats(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Topic: sampleTopic()})

	if !strings.Contains(got, `<span class="topic-detail-stat-val" data-mac-hits="hits">12345</span>`) {
		t.Errorf("hits stat missing:\n%s", got)
	}
	if !strings.Contains(got, `class="topic-detail-stat topic-detail-stat--up js-topic-stat-up digg_link" href="#" role="button" aria-label="点赞专题" data-aria-label="ui_ebefeb0370" data-id="1" data-mid="3" data-type="up"`) {
		t.Errorf("up stat link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="topic-detail-stat-val digg_num">67</span>`) {
		t.Errorf("up count missing:\n%s", got)
	}
	if !strings.Contains(got, `class="topic-detail-stat topic-detail-stat--fav js-topic-stat-fav mac_ulog" href="#" role="button" tabindex="0" aria-label="收藏专题" data-aria-label="ui_3e45b19be2" data-id="1" data-mid="3" data-type="2" data-uid=""`) {
		t.Errorf("fav stat link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="topic-detail-stat-val">89</span>`) {
		t.Errorf("fav count missing:\n%s", got)
	}
	// v11 `javascript:;` no-op links are neutralized to "#".
	if strings.Contains(got, "javascript:") {
		t.Errorf("v11 javascript:; links must be neutralized:\n%s", got)
	}
}

// TestRenderTopicDetailVodGrid locks the 该专题包含的影片 grid: per-item links
// (vod → url_vod, art → url_art), the lazyload thumb and the 次观看 sub-line.
func TestRenderTopicDetailVodGrid(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Topic: sampleTopic(), Items: sampleItems()})

	if !strings.Contains(got, `<h2 data-lang="string_topic_include" class="topic-detail-vod-heading" id="topicDetailVodHeading">该专题包含的影片</h2>`) {
		t.Errorf("vod section heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="string_topic_feed_badge">合集</span><span class="topic-detail-meta-sep">：</span><span>2</span><span data-lang="string_yingpian">个影片</span>`) {
		t.Errorf("meta line with item count missing:\n%s", got)
	}
	// vod item (mid=1, playlink off) → /vod/10.html
	if !strings.Contains(got, `class="vodlist_thumb lazyload" title="影片甲" data-original="/pic/v1.jpg" style="background-image:url('/theme/default/images/load.gif')"`) {
		t.Errorf("vod item thumb missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="vodlist_title"><a href="/vod/10.html">影片甲</a></div>`) {
		t.Errorf("vod item link (url_vod) missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="vodlist_sub">100 <span data-lang="ui_a97907d085">次观看</span></div>`) {
		t.Errorf("vod item hits sub-line missing:\n%s", got)
	}
	// art item (mid=2) → /art/20.html, and zero hits hides the sub-line.
	if !strings.Contains(got, `<div class="vodlist_title"><a href="/art/20.html">文章乙</a></div>`) {
		t.Errorf("art item link (url_art) missing:\n%s", got)
	}
	if strings.Contains(got, "文章乙</a></div>") && strings.Contains(got, "次观看</span></div>") && strings.Count(got, "次观看") != 1 {
		t.Errorf("zero-hit art item must not render a 次观看 sub-line:\n%s", got)
	}
}

// TestRenderTopicDetailPlaylink locks the v11 `_playlink` toggle: with
// playlink=true a vod item links to url_play(id,1,1) instead of url_vod(id).
func TestRenderTopicDetailPlaylink(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Topic:    Topic{ID: 1, Name: "年度盘点"},
		Items:    []RelatedItem{{Mid: 1, ID: 10, Name: "影片甲", Pic: "/pic/v1.jpg"}},
		Playlink: true,
	})

	if !strings.Contains(got, `<div class="vodlist_title"><a href="/play/10/1/1.html">影片甲</a></div>`) {
		t.Errorf("playlink vod item must link to url_play:\n%s", got)
	}
}

// TestRenderTopicDetailEmptyState locks the empty related-content state: no
// vodlist, the 暂无 placeholder and the zero count meta line.
func TestRenderTopicDetailEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Topic: Topic{ID: 1, Name: "空专题"}})

	if strings.Contains(got, "vodlist") {
		t.Errorf("empty topic must not render the vod grid:\n%s", got)
	}
	if !strings.Contains(got, `<div class="topic-detail-empty" role="status">`) {
		t.Errorf("empty state wrapper missing:\n%s", got)
	}
	if !strings.Contains(got, `<p data-lang="string_type_no_data" class="topic-detail-empty-txt">暂无</p>`) {
		t.Errorf("empty state 暂无 missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>0</span><span data-lang="string_yingpian">个影片</span>`) {
		t.Errorf("zero count meta line missing:\n%s", got)
	}
}

// TestRenderTopicDetailNoPicHero locks the hero when the topic has no cover:
// no <img>, but the scrim/appbar/badge still render.
func TestRenderTopicDetailNoPicHero(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Topic: Topic{ID: 1, Name: "无图专题"}})

	if strings.Contains(got, "topic-detail-hero-img") {
		t.Errorf("no-pic topic must not render the hero cover img:\n%s", got)
	}
	if !strings.Contains(got, `<div class="topic-detail-hero-scrim" aria-hidden="true"></div>`) {
		t.Errorf("hero scrim missing:\n%s", got)
	}
	// og:image / twitter:image are omitted when there is no pic.
	if strings.Contains(got, `<meta property="og:image"`) {
		t.Errorf("og:image must be omitted without a pic:\n%s", got)
	}
}

// TestRenderTopicDetailHitCounters locks the hidden mac_hits spans (mid=3) with
// the v11 data-type hooks.
func TestRenderTopicDetailHitCounters(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Topic: Topic{ID: 7, Name: "计数专题"}})

	for _, typ := range []string{"hits", "hits_day", "hits_week", "hits_month"} {
		want := `class="mac_hits ` + typ + `" data-mid="3" data-id="7" data-type="` + typ + `"`
		if !strings.Contains(got, want) {
			t.Errorf("hit counter span %q missing:\n%s", typ, got)
		}
	}
}

// TestRenderTopicDetailXSSEscaping is the negative case: hostile input in the
// name, sub, blurb, content and item fields must be escaped, never emitted as
// live markup or a script.
func TestRenderTopicDetailXSSEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName: `站<script>alert(1)</script>`,
		Topic: Topic{
			ID:      1,
			Name:    `专题<img src=x onerror=alert(2)>`,
			Sub:     `副题<script>alert(3)</script>`,
			Blurb:   `简介<b onmouseover=alert(4)>危险</b>[em:5]`,
			Content: `正文<img src=x onerror=alert(6)>`,
		},
		Items: []RelatedItem{
			{Mid: 1, ID: 10, Name: `影片<script>alert(7)</script>`, Pic: "/pic/v1.jpg"},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("hostile input produced a live <script> tag:\n%s", got)
	}
	if strings.Contains(got, "<img src=x") {
		t.Errorf("hostile img markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("site name script was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "专题&lt;img") {
		t.Errorf("topic name markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(7)&lt;/script&gt;") {
		t.Errorf("item name script was not escaped:\n%s", got)
	}
	// The blurb [em:5] marker expands then escapes (never a live <img>).
	if strings.Contains(got, `<img src="/static/images/face/5.gif"`) {
		t.Errorf("blurb em_replace must not render a live image:\n%s", got)
	}
}

// TestRenderTopicDetailLinkEscaping asserts URLs are context-escaped and unsafe
// schemes are neutralized by html/template (never emitted as javascript:).
func TestRenderTopicDetailLinkEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "默认站",
		Canonical: "https://example.test/topic/1?a=1&b=2",
		Topic:     Topic{ID: 1, Name: "带参数"},
		Items: []RelatedItem{
			{Mid: 1, ID: 10, Name: "危险", URL: "javascript:alert(1)"},
			{Mid: 2, ID: 20, Name: "带参数", URL: "/art/20.html?x=1&y=2"},
		},
	})

	if !strings.Contains(got, `href="https://example.test/topic/1?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	if !strings.Contains(got, `href="/art/20.html?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
}

// TestRenderTopicDetailTemplateName locks the lookup name: ParseFS names the
// template by its base name ("detail.html"), the name the shared renderer must
// dispatch to once the embed glob includes templates/default/html-topic-detail-twig/*.
func TestRenderTopicDetailTemplateName(t *testing.T) {
	if detailTmpl.Name() != "detail.html" {
		t.Errorf("template base name = %q, want %q", detailTmpl.Name(), "detail.html")
	}
	if detailTmpl.Lookup("detail.html") == nil {
		t.Errorf("Lookup(%q) is nil", "detail.html")
	}
}

// TestItemHref locks the related-item link fallback chain: pre-resolved URL
// wins, otherwise vod (playlink off/on) and art use the factory url_rule
// defaults.
func TestItemHref(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		item RelatedItem
		want string
	}{
		{"explicit", Page{}, RelatedItem{Mid: 1, ID: 10, URL: "/vod/x/10.html"}, "/vod/x/10.html"},
		{"vod-playlink-off", Page{}, RelatedItem{Mid: 1, ID: 10}, "/vod/10.html"},
		{"vod-playlink-on", Page{Playlink: true}, RelatedItem{Mid: 1, ID: 10}, "/play/10/1/1.html"},
		{"art", Page{}, RelatedItem{Mid: 2, ID: 20}, "/art/20.html"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.p.ItemHref(tc.item); got != tc.want {
				t.Errorf("ItemHref() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestDocumentTitle locks the title derivation: seo_title wins, then name; the
// topicd_name suffix and the site name suffix are appended only when present.
func TestDocumentTitle(t *testing.T) {
	if got := (Page{SiteName: "默认站", Topic: Topic{Name: "年度盘点"}}).DocumentTitle(); got != "年度盘点 - 默认站" {
		t.Errorf("DocumentTitle(name) = %q, want 年度盘点 - 默认站", got)
	}
	if got := (Page{SiteName: "默认站", TopicdName: "专题", Topic: Topic{Name: "年度盘点"}}).DocumentTitle(); got != "年度盘点_专题 - 默认站" {
		t.Errorf("DocumentTitle(name+topicd_name) = %q", got)
	}
	if got := (Page{SiteName: "默认站", TopicdName: "专题", Topic: Topic{Name: "年度盘点", SeoTitle: "自定义"}}).DocumentTitle(); got != "自定义_专题 - 默认站" {
		t.Errorf("DocumentTitle(seo_title) = %q", got)
	}
	if got := (Page{Topic: Topic{Name: "年度盘点"}}).DocumentTitle(); got != "年度盘点" {
		t.Errorf("DocumentTitle(no site) = %q, want 年度盘点", got)
	}
}

// TestMetaFallbacks locks the seo_des/seo_key → topicd_des/topicd_key fallbacks
// and the empty result when both are empty.
func TestMetaFallbacks(t *testing.T) {
	p := Page{TopicdDes: "站点描述", TopicdKey: "站点关键词", Topic: Topic{SeoDes: "自定义描述", SeoKey: "自定义关键词"}}
	if got := p.MetaDescription(); got != "自定义描述" {
		t.Errorf("MetaDescription(seo_des) = %q", got)
	}
	if got := p.MetaKeywords(); got != "自定义关键词" {
		t.Errorf("MetaKeywords(seo_key) = %q", got)
	}
	p.Topic = Topic{}
	if got := p.MetaDescription(); got != "站点描述" {
		t.Errorf("MetaDescription(topicd_des) = %q", got)
	}
	if got := p.MetaKeywords(); got != "站点关键词" {
		t.Errorf("MetaKeywords(topicd_key) = %q", got)
	}
	if got := (Page{}).MetaDescription(); got != "" {
		t.Errorf("MetaDescription(empty) = %q, want empty", got)
	}
	if got := (Page{}).MetaKeywords(); got != "" {
		t.Errorf("MetaKeywords(empty) = %q, want empty", got)
	}
}

// TestSocialDescription locks the og:description derivation: meta description
// wins, else blurb stripped of tags and truncated to 150 runes.
func TestSocialDescription(t *testing.T) {
	long := strings.Repeat("字", 200)
	if got := (Page{Topic: Topic{Blurb: "<b>" + long + "</b>"}}).SocialDescription(); got != strings.Repeat("字", 150) {
		t.Errorf("SocialDescription(blurb) = %d runes, want 150", len([]rune(got)))
	}
	if got := (Page{TopicdDes: "显式描述", Topic: Topic{Blurb: "简介"}}).SocialDescription(); got != "显式描述" {
		t.Errorf("SocialDescription(meta desc) = %q, want 显式描述", got)
	}
}

// TestEmReplace locks the [em:N] expansion: digits, a bare [em:], and pass-through.
func TestEmReplace(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"[em:1]", `<img src="/static/images/face/1.gif" border="0"/>`},
		{"a[em:12]b", `a<img src="/static/images/face/12.gif" border="0"/>b`},
		{"[em:]", `<img src="/static/images/face/.gif" border="0"/>`},
		{"plain", "plain"},
	}
	for _, tc := range cases {
		if got := emReplace(tc.in); got != tc.want {
			t.Errorf("emReplace(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for the topic detail must populate, and that it
// round trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		SiteName:   "默认站",
		Canonical:  "https://example.test/topic/1",
		Robots:     "index,follow",
		Lang:       "zh-Hans",
		Alternates: []Alternate{{Lang: "zh-Hans", Href: "/topic/1"}},
		TopicdName: "专题",
		TopicdDes:  "站点描述",
		TopicdKey:  "站点关键词",
		Topic: Topic{
			ID:       1,
			Name:     "年度盘点",
			Sub:      "2025 合集",
			Pic:      "/pic/t1.jpg",
			SeoTitle: "自定义标题",
			SeoDes:   "自定义描述",
			SeoKey:   "自定义关键词",
			Blurb:    "简介",
			Content:  "正文",
			Hits:     12345,
			Up:       67,
			Fav:      89,
		},
		Items: []RelatedItem{
			{Mid: 1, ID: 10, Name: "影片甲", En: "vod-en", Pic: "/pic/v1.jpg", Hits: 100, UpdatedAt: "2025-12-01", URL: "/vod/10.html"},
			{Mid: 2, ID: 20, Name: "文章乙", Pic: "/pic/a1.jpg", UpdatedAt: "2025-12-02"},
		},
		Pagination: Pagination{Page: 1, Limit: 20, Total: 2, TotalPages: 1},
		Playlink:   true,
		LazyImage:  "/theme/default/images/load.gif",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}
