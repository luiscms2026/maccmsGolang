package artdetail

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// render executes the default theme art detail template for p and returns HTML.
func render(t *testing.T, p DetailPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// fullPage returns a synthetic art detail page exercising every rendered block.
func fullPage() DetailPage {
	return DetailPage{
		SiteName:    "默认站",
		Title:       "示例小说 - 默认站",
		Description: "示例小说的描述",
		Keywords:    "玄幻,热血",
		Canonical:   "https://example.test/art/2.html",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Art: Art{
			ID:               2,
			Name:             "示例小说",
			Sub:              "第一卷",
			Pic:              "https://example.test/upload/cover.jpg",
			TypeName:         "玄幻",
			ChapterCount:     3,
			Remarks:          "已完结",
			Author:           "作者甲",
			Hits:             1024,
			UpdatedAt:        "2024-06-01",
			Tags:             []string{"玄幻", "热血"},
			Blurb:            "一段简介 <b>文字</b> & 更多",
			AccessRestricted: false,
			Up:               12,
			Pages: []Chapter{
				{Page: 1, Title: "第一章 序"},
				{Page: 2, Title: "第二章 起"},
				{Page: 3},
			},
		},
		Prev: &Sibling{ID: 1, Name: "前一篇", URL: "/art/1.html"},
		Next: &Sibling{ID: 3, Name: "后一篇", URL: "/art/3.html"},
	}
}

// TestArtDetailDocumentShell locks the default theme document shell: a
// standalone HTML document with the default theme language, mobile viewport and
// the v11 art-detail-csr-body body class plus data-detail-id.
func TestArtDetailDocumentShell(t *testing.T) {
	got := render(t, DetailPage{SiteName: "默认站", Art: Art{ID: 2, Name: "示例小说"}})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default theme document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="viewport" content="width=device-width, initial-scale=1.0">`) {
		t.Errorf("default theme viewport meta missing:\n%s", got)
	}
	if !strings.Contains(got, `class="art-detail-csr-body" data-detail-id="2"`) {
		t.Errorf("art-detail-csr-body body class / data-detail-id missing:\n%s", got)
	}
}

// TestArtDetailNoJSFirstScreen asserts the page is a standalone document whose
// title and art name are server-rendered and escaped, with no <script>
// dependency at all.
func TestArtDetailNoJSFirstScreen(t *testing.T) {
	const name = `合成 <小说> "标题" & 详情`
	got := render(t, DetailPage{Title: "合成标题", Art: Art{ID: 2, Name: name}})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;小说&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<h1 class=\"content-detail-title\">"+escaped) {
		t.Errorf("escaped art name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<小说>") {
		t.Errorf("raw art name markup was not escaped:\n%s", got)
	}
}

// TestArtDetailTitleFallback asserts TitleOr resolves the document title from
// Title, else art name + site name, else site name alone.
func TestArtDetailTitleFallback(t *testing.T) {
	cases := []struct {
		name string
		p    DetailPage
		want string
	}{
		{"explicit", DetailPage{Title: "T", SiteName: "S", Art: Art{Name: "N"}}, "T"},
		{"name-site", DetailPage{SiteName: "S", Art: Art{Name: "N"}}, "N - S"},
		{"name-only", DetailPage{Art: Art{Name: "N"}}, "N"},
		{"site-only", DetailPage{SiteName: "S"}, "S"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.p.TitleOr(); got != tc.want {
				t.Errorf("TitleOr() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestArtDetailMetadata asserts description, keywords, canonical, robots and
// the v11 SocialMeta Open Graph / Twitter Card tags (og:type=article) render.
func TestArtDetailMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<title>示例小说 - 默认站</title>`) {
		t.Errorf("document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="示例小说的描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="玄幻,热血">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/art/2.html">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:type" content="article">`) {
		t.Errorf("og:type must be article, not video:\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:title" content="示例小说">`) {
		t.Errorf("og:title missing (must be art name, not document title):\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:url" content="https://example.test/art/2.html">`) {
		t.Errorf("og:url missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:image" content="https://example.test/upload/cover.jpg">`) {
		t.Errorf("og:image missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="twitter:card" content="summary_large_image">`) {
		t.Errorf("twitter:card missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="twitter:title" content="示例小说">`) {
		t.Errorf("twitter:title missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "ld+json") {
		t.Errorf("JSON-LD structured data must be omitted (D05 H.3 pending):\n%s", got)
	}
}

// TestArtDetailHeroEscapes asserts the cover, kicker, byline and tags render
// and escape correctly.
func TestArtDetailHeroEscapes(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<img class="art-novel-cover__img" src="https://example.test/upload/cover.jpg" alt="" width="72" height="96" loading="lazy">`) {
		t.Errorf("cover image missing:\n%s", got)
	}
	if !strings.Contains(got, "<span>玄幻</span>") {
		t.Errorf("type name missing:\n%s", got)
	}
	if !strings.Contains(got, "<span>3章</span>") {
		t.Errorf("chapter badge missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="art-novel-kicker__status is-end">已完结</span>`) {
		t.Errorf("ended status badge missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="content-detail-title">示例小说 <small>第一卷</small></h1>`) {
		t.Errorf("title/subtitle missing:\n%s", got)
	}
	if !strings.Contains(got, "作者 <strong>作者甲</strong>") {
		t.Errorf("author missing:\n%s", got)
	}
	if !strings.Contains(got, "阅读 <strong>1024</strong>") {
		t.Errorf("hits missing:\n%s", got)
	}
	if !strings.Contains(got, "<time>2024-06-01</time>") {
		t.Errorf("date missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="cd-tag">玄幻</span>`) || !strings.Contains(got, `<span class="cd-tag">热血</span>`) {
		t.Errorf("tags missing:\n%s", got)
	}
}

// TestArtDetailOngoingStatus asserts the is-ongoing class renders for a
// non-完结 remark and the status badge is absent when remarks is empty.
func TestArtDetailOngoingStatus(t *testing.T) {
	got := render(t, DetailPage{Art: Art{ID: 2, Name: "连载中", Remarks: "连载至第5章"}})
	if !strings.Contains(got, `<span class="art-novel-kicker__status is-ongoing">连载至第5章</span>`) {
		t.Errorf("ongoing status badge missing:\n%s", got)
	}

	empty := render(t, DetailPage{Art: Art{ID: 2, Name: "无备注"}})
	if strings.Contains(empty, "art-novel-kicker__status") {
		t.Errorf("status badge must be absent without remarks:\n%s", empty)
	}
}

// TestArtDetailBlurbEscaped asserts the 简介 blurb is escaped and the 暂无
// fallback appears when empty.
func TestArtDetailBlurbEscaped(t *testing.T) {
	got := render(t, fullPage())
	if !strings.Contains(got, "一段简介 &lt;b&gt;文字&lt;/b&gt; &amp; 更多") {
		t.Errorf("escaped blurb missing:\n%s", got)
	}
	if strings.Contains(got, "<b>文字</b>") {
		t.Errorf("blurb markup was not escaped:\n%s", got)
	}

	empty := render(t, DetailPage{Art: Art{ID: 2, Name: "示例小说"}})
	if !strings.Contains(empty, "暂无") {
		t.Errorf("empty blurb fallback missing:\n%s", empty)
	}
}

// TestArtDetailAccessRestricted asserts the password-gate notice replaces the
// blurb when the article is restricted.
func TestArtDetailAccessRestricted(t *testing.T) {
	got := render(t, DetailPage{Art: Art{ID: 2, Name: "受限小说", AccessRestricted: true, Blurb: "秘密简介"}})

	if !strings.Contains(got, "本文需要密码访问，简介不可见。") {
		t.Errorf("password-gate notice missing:\n%s", got)
	}
	if strings.Contains(got, "<span>秘密简介</span>") {
		t.Errorf("blurb must not render in the body when restricted:\n%s", got)
	}
}

// TestArtDetailReadCTA asserts the 开始阅读 link always renders, pointing at
// the fixed native read route /art/{id}/1.
func TestArtDetailReadCTA(t *testing.T) {
	got := render(t, fullPage())
	if !strings.Contains(got, `<a class="art-novel-read cdb-primary" href="/art/2/1"><span>开始阅读</span></a>`) {
		t.Errorf("开始阅读 CTA missing:\n%s", got)
	}
}

// TestArtDetailLatestUpdate asserts the 最近更新 link renders with the last
// chapter label and fixed read route.
func TestArtDetailLatestUpdate(t *testing.T) {
	got := render(t, fullPage())
	if !strings.Contains(got, `<a class="art-novel-latest" href="/art/2/3">`) {
		t.Errorf("latest chapter link missing:\n%s", got)
	}
	if !strings.Contains(got, "最近更新") {
		t.Errorf("latest label missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="art-novel-latest__chapter">第3章</span>`) {
		t.Errorf("latest chapter fallback label missing:\n%s", got)
	}
}

// TestArtDetailTOC asserts the 目录 renders chapter links with titles, the
// fallback 第N章 label and the name-title link title attribute.
func TestArtDetailTOC(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<h3 class="title">目录</h3>`) {
		t.Errorf("TOC heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/art/2/1" title="示例小说 第一章 序">第一章 序</a>`) {
		t.Errorf("titled chapter link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/art/2/3" title="示例小说">第3章</a>`) {
		t.Errorf("untitled chapter link with 第N章 fallback missing:\n%s", got)
	}
}

// TestArtDetailPageTotalFallback asserts PageTotal falls back to len(Pages)
// when ChapterCount is zero, and the TOC only renders above one page.
func TestArtDetailPageTotalFallback(t *testing.T) {
	p := DetailPage{Art: Art{
		ID:    2,
		Name:  "示例小说",
		Pages: []Chapter{{Page: 1}, {Page: 2}, {Page: 3}},
	}}
	if got := p.Art.PageTotal(); got != 3 {
		t.Errorf("PageTotal() fallback = %d, want 3", got)
	}
	if !p.Art.HasTOC() {
		t.Errorf("HasTOC() must be true with 3 pages")
	}
	got := render(t, p)
	if !strings.Contains(got, `<a href="/art/2/3"`) {
		t.Errorf("latest link must use page_total fallback 3:\n%s", got)
	}
}

// TestArtDetailPrevNext asserts 上一篇/下一篇 render with pre-resolved URLs.
func TestArtDetailPrevNext(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<a class="art_prev" href="/art/1.html"><span>上一篇</span><div class="art_name_prev">前一篇</div></a>`) {
		t.Errorf("prev sibling missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="art_next" href="/art/3.html"><span>下一篇</span><div class="art_name_next">后一篇</div></a>`) {
		t.Errorf("next sibling missing:\n%s", got)
	}

	empty := render(t, DetailPage{Art: Art{ID: 2, Name: "示例小说"}})
	for _, absent := range []string{"上一篇", "下一篇"} {
		if strings.Contains(empty, absent) {
			t.Errorf("empty state must not render %q:\n%s", absent, empty)
		}
	}
}

// TestArtDetailSiblingHrefFallback asserts Href falls back to the factory
// default /art/{id}.html when URL is empty, and "#" for a zero id.
func TestArtDetailSiblingHrefFallback(t *testing.T) {
	if got := (Sibling{ID: 5, Name: "n"}).Href(); got != "/art/5.html" {
		t.Errorf("Href() factory default = %q, want /art/5.html", got)
	}
	if got := (Sibling{Name: "n"}).Href(); got != "#" {
		t.Errorf("Href() zero id = %q, want #", got)
	}
	if got := (Sibling{ID: 5, Name: "n", URL: "/custom"}).Href(); got != "/custom" {
		t.Errorf("Href() pre-resolved = %q, want /custom", got)
	}
}

// TestArtDetailEmptyState asserts a minimal art renders a valid page with
// 佚名 author, 暂无 blurb and the read CTA, still without JavaScript, and no
// latest/TOC/prev/next sections.
func TestArtDetailEmptyState(t *testing.T) {
	got := render(t, DetailPage{SiteName: "默认站", Art: Art{ID: 2, Name: "空态文章"}})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<title>空态文章 - 默认站</title>`) {
		t.Errorf("fallback title missing:\n%s", got)
	}
	if !strings.Contains(got, "作者 <strong>佚名</strong>") {
		t.Errorf("佚名 author fallback missing:\n%s", got)
	}
	if !strings.Contains(got, "开始阅读") {
		t.Errorf("read CTA must render even without pages:\n%s", got)
	}
	for _, absent := range []string{"最近更新", "目录", "上一篇", "下一篇", "art-novel-latest", "art_pren_list"} {
		if strings.Contains(got, absent) {
			t.Errorf("empty state must not render %q:\n%s", absent, got)
		}
	}
}

// TestArtDetailMetaDescriptionDerivation asserts the meta description is
// derived from the blurb (tags stripped, 150-rune cap) when Description is empty.
func TestArtDetailMetaDescriptionDerivation(t *testing.T) {
	p := DetailPage{Art: Art{ID: 2, Name: "n", Blurb: "这是一段 <b>简介</b> 文本"}}
	if got := p.MetaDescription(); got != "这是一段 简介 文本" {
		t.Errorf("MetaDescription() derived = %q", got)
	}

	long := strings.Repeat("长", 200)
	p2 := DetailPage{Art: Art{ID: 2, Name: "n", Blurb: long}}
	if got := p2.MetaDescription(); len([]rune(got)) != 150 {
		t.Errorf("MetaDescription() length = %d, want 150", len([]rune(got)))
	}

	p3 := DetailPage{Description: "预设描述", Art: Art{ID: 2, Name: "n"}}
	if got := p3.MetaDescription(); got != "预设描述" {
		t.Errorf("MetaDescription() pre-resolved = %q, want 预设描述", got)
	}
}

// TestArtDetailLinkEscaping asserts URLs are context-escaped and unsafe schemes
// are neutralized by html/template (never emitted as executable javascript:).
func TestArtDetailLinkEscaping(t *testing.T) {
	got := render(t, DetailPage{
		Title:       "链接页",
		Description: "d&e",
		Canonical:   "https://example.test/art/2.html?a=1&b=2",
		Art: Art{
			ID:   2,
			Name: "链接小说",
			Pic:  "https://example.test/pic.jpg?x=1&y=2",
		},
		Prev: &Sibling{ID: 1, Name: "危险", URL: "javascript:alert(1)"},
	})

	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/art/2.html?a=1&amp;b=2">`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/art/2/1"`) {
		t.Errorf("read CTA href must be the fixed native route:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestDetailPageJSONContract locks the wire shape the internal page API must
// produce: exact field names and a faithful round-trip.
func TestDetailPageJSONContract(t *testing.T) {
	p := DetailPage{
		SiteName:    "默认站",
		Title:       "示例小说 - 默认站",
		Description: "描述",
		Canonical:   "https://example.test/art/2.html",
		Art: Art{
			ID:    2,
			Name:  "示例小说",
			Hits:  1024,
			Tags:  []string{"玄幻"},
			Pages: []Chapter{{Page: 1, Title: "第一章 序"}},
		},
		Prev: &Sibling{ID: 1, Name: "前一篇", URL: "/art/1.html"},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"默认站","title":"示例小说 - 默认站","description":"描述","canonical":"https://example.test/art/2.html","art":{"id":2,"name":"示例小说","hits":1024,"tags":["玄幻"],"pages":[{"page":1,"title":"第一章 序"}]},"prev":{"id":1,"name":"前一篇","url":"/art/1.html"}}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back DetailPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestArtDetailTemplateName locks the lookup name: ParseFS names the template
// by its base name ("detail.html"), which is the exact value the internal page
// API must return in page.Model.Template once the render embed glob includes
// templates/default/art_detail/*.html. A rename here breaks render.Render.
func TestArtDetailTemplateName(t *testing.T) {
	if detailTmpl.Name() != "detail.html" {
		t.Errorf("template base name = %q, want %q", detailTmpl.Name(), "detail.html")
	}
	if detailTmpl.Lookup("detail.html") == nil {
		t.Errorf("Lookup(%q) is nil", "detail.html")
	}
}

// TestArtDetailAlternates locks the hreflang alternates (v11 page.alternates)
// rendered as escaped <link rel="alternate"> entries, absent when none are set.
func TestArtDetailAlternates(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: "默认站",
		Art:      Art{ID: 2, Name: "示例小说"},
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "https://example.test/art/2.html"},
			{Lang: "en", Href: "https://example.test/en/art/2.html"},
		},
	})

	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="https://example.test/art/2.html">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="https://example.test/en/art/2.html">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}

	bare := render(t, DetailPage{SiteName: "默认站", Art: Art{ID: 2, Name: "示例小说"}})
	if strings.Contains(bare, `rel="alternate"`) {
		t.Errorf("alternates must be absent when none are supplied:\n%s", bare)
	}
}

// TestArtDetailPasswordGate locks the v11 art/detail_pwd.twig password wall:
// when Password is set the page renders the 系统提示 title, the noindex robots
// directive, the no-JS password form posting to /api/arts/{id}/password and the
// password tip (获取密码 link / 密码 text), and none of the detail content.
func TestArtDetailPasswordGate(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: "默认站",
		Art:      Art{ID: 2, Name: "示例小说"},
		Password: &PasswordGate{URL: "https://example.test/get", Text: "1234"},
	})

	if !strings.Contains(got, "<title>系统提示 - 示例小说 - 默认站</title>") {
		t.Errorf("gate title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex,nofollow">`) {
		t.Errorf("gate robots noindex missing:\n%s", got)
	}
	if !strings.Contains(got, `<form method="post" action="/api/arts/2/password">`) {
		t.Errorf("gate form action missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="password" name="pwd" placeholder="请在此输入访问密码" autocomplete="off">`) {
		t.Errorf("gate password input missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="https://example.test/get" target="_blank" rel="nofollow noopener">点击获取密码</a>`) {
		t.Errorf("gate get-password link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>密码：</span>1234`) {
		t.Errorf("gate password text missing:\n%s", got)
	}
	// The gate must not render the detail hero/CTA/目录/prev-next.
	for _, banned := range []string{"art-novel-hero", "开始阅读", "art-playlist-panel", "art_pren_list", "content-detail-tags"} {
		if strings.Contains(got, banned) {
			t.Errorf("password gate must not render detail content %q:\n%s", banned, got)
		}
	}
	if strings.Contains(got, `<meta property="og:`) || strings.Contains(got, `<link rel="canonical"`) {
		t.Errorf("password gate must not render social/canonical meta:\n%s", got)
	}
}

// TestArtDetailPasswordGateNoTip locks the gate when neither a get-password URL
// nor a password text is supplied (v11: the controller only fills the fields it
// has).
func TestArtDetailPasswordGateNoTip(t *testing.T) {
	got := render(t, DetailPage{SiteName: "默认站", Art: Art{ID: 2, Name: "示例小说"}, Password: &PasswordGate{}})

	if strings.Contains(got, "点击获取密码") || strings.Contains(got, "密码：") {
		t.Errorf("gate must omit the tip when URL and Text are empty:\n%s", got)
	}
	if !strings.Contains(got, `<form method="post" action="/api/arts/2/password">`) {
		t.Errorf("gate form still expected without a tip:\n%s", got)
	}
}

// TestArtDetailPasswordAction locks the detail-password verify endpoint.
func TestArtDetailPasswordAction(t *testing.T) {
	if got := (Art{ID: 42}).PasswordAction(); got != "/api/arts/42/password" {
		t.Errorf("PasswordAction = %q", got)
	}
}

// TestArtDetailGateTitleFallback locks the gate title join behaviour.
func TestArtDetailGateTitleFallback(t *testing.T) {
	if got := (DetailPage{SiteName: "默认站", Art: Art{Name: "示例小说"}}).GateTitle(); got != "系统提示 - 示例小说 - 默认站" {
		t.Errorf("GateTitle = %q", got)
	}
	if got := (DetailPage{}).GateTitle(); got != "系统提示" {
		t.Errorf("empty GateTitle = %q", got)
	}
}
