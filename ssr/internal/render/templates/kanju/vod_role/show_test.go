package vod_role

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p ShowPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// fullPage returns a populated kanju vod role page for positive-path
// assertions. There is no Title override in the kanju model (the kanju title
// block is `{{ _title }} - {{ site.name }}`, no seo_ai.title), so the document
// title always falls back to "视频详情 - {site}".
func fullPage() ShowPage {
	return ShowPage{
		SiteName:    "看剧",
		Description: "合成描述",
		Keywords:    "电影,动作",
		Canonical:   "https://example.test/vod/role/1",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/vod/role/1"},
			{Lang: "zh-Hant", Href: "/zh-Hant/vod/role/1"},
		},
		PageTitle: "视频详情",
		Vod:       Vod{ID: 1, Name: "某剧", Pic: "https://example.test/vod/1.jpg"},
		Total:     2,
		Roles: []Role{
			{ID: 10, Name: "张三", Pic: "/pic/10.jpg", ActorName: "李四"},
		},
	}
}

// TestShowDocumentShell locks the kanju document shell: a standalone HTML
// document with the kanju theme language, mobile viewport, referrer policy and
// theme color, inherited from v11's kanju base layout.
func TestShowDocumentShell(t *testing.T) {
	got := render(t, ShowPage{Vod: Vod{ID: 1, Name: "某剧"}})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("kanju document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover">`) {
		t.Errorf("kanju viewport meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("kanju referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("kanju theme-color meta missing:\n%s", got)
	}
}

// TestShowNoJSFirstScreen asserts the page is a standalone document whose
// title, SEO metadata and the "视频详情" detail shell are server-rendered and
// escaped, with no <script> dependency at all.
func TestShowNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<title>视频详情 - 看剧</title>`) {
		t.Errorf("document title missing (v11 title block fallback):\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">视频详情</span>`) {
		t.Errorf("title-bar text missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-detail__title">视频详情</h1>`) {
		t.Errorf("detail heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-page__back" href="/vod" aria-label="返回">`) {
		t.Errorf("back link missing or wrong label (v11 page_back = 返回):\n%s", got)
	}
	if !strings.Contains(got, `<svg class="k-icon"`) {
		t.Errorf("back chevron icon missing (v11 icon.twig chevronL):\n%s", got)
	}
}

// TestShowMetadata asserts the resolved description/keywords/canonical/robots/
// lang/alternates are rendered.
func TestShowMetadata(t *testing.T) {
	got := render(t, fullPage())

	for _, want := range []string{
		`<meta name="description" content="合成描述">`,
		`<meta name="keywords" content="电影,动作">`,
		`<link rel="canonical" href="https://example.test/vod/role/1">`,
		`<meta name="robots" content="index,follow">`,
		`<html lang="zh-Hans">`,
		`<link rel="alternate" hreflang="zh-Hans" href="/vod/role/1">`,
		`<link rel="alternate" hreflang="zh-Hant" href="/zh-Hant/vod/role/1">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("metadata missing %q:\n%s", want, got)
		}
	}
}

// TestShowNoSocialMeta locks the kanju theme difference: v11's kanju
// seo_meta.twig does NOT call social_meta() (only lulu's does), so the kanju
// vod role page must not emit any Open Graph / Twitter card or JSON-LD, even
// when the parent vod is present.
func TestShowNoSocialMeta(t *testing.T) {
	got := render(t, fullPage())

	for _, forbidden := range []string{
		"og:type",
		"og:title",
		"og:description",
		"og:url",
		"og:image",
		"twitter:",
		"application/ld+json",
	} {
		if strings.Contains(got, forbidden) {
			t.Errorf("kanju vod role page must not emit social meta, but leaked %q:\n%s", forbidden, got)
		}
	}
}

// TestShowRolesCarriedNotRendered locks the faithful v11 kanju gap: the role
// list is carried in the wire model but the kanju vod/role template does not
// draw it (v11 kanju maps neither `vod` nor `roles` into _generic/detail.twig's
// `_it`), so the rendered HTML must not leak role names, role links or the
// "暂无角色" placeholder — while the JSON model still contains the roles for
// future wiring.
func TestShowRolesCarriedNotRendered(t *testing.T) {
	p := fullPage()
	got := render(t, p)

	for _, leak := range []string{
		"张三",       // role name
		"/role/10", // role detail link
		"暂无角色",     // default theme empty-state placeholder
		"饰",        // actor caption marker
		"李四",       // actor name
	} {
		if strings.Contains(got, leak) {
			t.Errorf("kanju vod role page must not render the role list, but leaked %q:\n%s", leak, got)
		}
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(b), `"roles":[{"id":10,"name":"张三","pic":"/pic/10.jpg","actor_name":"李四"}]`) {
		t.Errorf("roles must still be carried in the wire model:\n%s", b)
	}
	if !strings.Contains(string(b), `"total":2`) {
		t.Errorf("total must still be carried in the wire model:\n%s", b)
	}
}

// TestShowXSSEscaping is the negative example: the description, keywords and
// site name carrying markup are escaped in every context (<title>, meta
// content), never emitted as live HTML.
func TestShowXSSEscaping(t *testing.T) {
	got := render(t, ShowPage{
		SiteName:    "看剧",
		Description: `合成 <img src=x onerror=alert(1)> 描述`,
		Keywords:    `电影,<script>alert(2)</script>`,
		Vod:         Vod{ID: 1, Name: `<script>alert(3)</script>`, Pic: `https://example.test/p/1.jpg?x=1&y=2`},
	})

	if strings.Contains(strings.ToLower(got), "<script>alert") {
		t.Errorf("vod name/description/keywords markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, `<img src=x`) {
		t.Errorf("description markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `content="合成 &lt;img src=x onerror=alert(1)&gt; 描述"`) {
		t.Errorf("escaped description missing:\n%s", got)
	}
	if !strings.Contains(got, `content="电影,&lt;script&gt;alert(2)&lt;/script&gt;"`) {
		t.Errorf("escaped keywords missing:\n%s", got)
	}

	// The site name reaches the <title> via the fallback block; assert its
	// escaping on a separate render.
	siteGot := render(t, ShowPage{SiteName: `<b>站</b> & 续`, Vod: Vod{ID: 1, Name: "某剧"}})
	if strings.Contains(siteGot, "<b>站</b>") {
		t.Errorf("site name markup was not escaped:\n%s", siteGot)
	}
	if !strings.Contains(siteGot, `&lt;b&gt;站&lt;/b&gt; &amp; 续`) {
		t.Errorf("escaped site name missing from <title>:\n%s", siteGot)
	}
}

// TestShowLinkEscaping asserts URL-bearing attributes are context-escaped and
// unsafe schemes are neutralized by html/template (never emitted as executable
// javascript:).
func TestShowLinkEscaping(t *testing.T) {
	got := render(t, ShowPage{
		SiteName:  "看剧",
		Canonical: "https://example.test/vod/role/1?a=1&b=2",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/vod/role/1?x=1&y=2"},
		},
		Vod: Vod{ID: 1, Name: "某剧"},
	})

	if !strings.Contains(got, `href="https://example.test/vod/role/1?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/role/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in alternate href not escaped:\n%s", got)
	}

	unsafe := render(t, ShowPage{SiteName: "看剧", Canonical: "javascript:alert(1)", Vod: Vod{ID: 1, Name: "某剧"}})
	if !strings.Contains(unsafe, `<link rel="canonical" href="#ZgotmplZ">`) {
		t.Errorf("unsafe canonical scheme not neutralized in href:\n%s", unsafe)
	}
}

// TestShowEmptyState asserts the empty model renders the faithful kanju stub
// shell: "视频详情" title/heading and the placeholder poster, without
// JavaScript and without any tags/meta/content/related blocks.
func TestShowEmptyState(t *testing.T) {
	got := render(t, ShowPage{})

	if !strings.Contains(got, `<title>视频详情</title>`) {
		t.Errorf("empty title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-detail__title">视频详情</h1>`) {
		t.Errorf("empty h1 fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `src="`+PlaceholderPoster+`"`) {
		t.Errorf("empty poster placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-detail__tags") {
		t.Errorf("empty model must not render a tags block:\n%s", got)
	}
	if strings.Contains(got, "k-detail__sub") {
		t.Errorf("empty model must not render a meta/blurb line:\n%s", got)
	}
	if strings.Contains(got, "k-detail__content") {
		t.Errorf("empty model must not render a content block:\n%s", got)
	}
	if strings.Contains(got, "k-sec") || strings.Contains(got, "k-grid") {
		t.Errorf("empty model must not render a related grid:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestShowMissingDataEmptyState is the negative example for missing data: a
// degenerate model (no vod, no roles, no metadata) still renders a valid,
// escaped document — it must not panic or emit broken HTML.
func TestShowMissingDataEmptyState(t *testing.T) {
	got := render(t, ShowPage{})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<title>视频详情</title>`) {
		t.Errorf("fallback title missing on degenerate model:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">视频详情</span>`) {
		t.Errorf("fallback title-bar missing on degenerate model:\n%s", got)
	}
	if !strings.Contains(got, `src="`+PlaceholderPoster+`"`) {
		t.Errorf("placeholder poster missing on degenerate model:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("degenerate first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestShowTitleFallback locks DocumentTitle/BarTitle against the v11 kanju title
// block and page_title fallback. The kanju title block has no seo_ai.title
// override, so the title always falls back to "视频详情 - {site}".
func TestShowTitleFallback(t *testing.T) {
	withSite := render(t, ShowPage{SiteName: "看剧", Vod: Vod{ID: 1, Name: "某剧"}})
	if !strings.Contains(withSite, `<title>视频详情 - 看剧</title>`) {
		t.Errorf("title block fallback missing:\n%s", withSite)
	}

	bare := render(t, ShowPage{})
	if !strings.Contains(bare, `<title>视频详情</title>`) {
		t.Errorf("bare title fallback missing:\n%s", bare)
	}
}

func TestDocumentTitleAndBarTitle(t *testing.T) {
	if got := (ShowPage{SiteName: "看剧"}).DocumentTitle(); got != "视频详情 - 看剧" {
		t.Errorf("DocumentTitle() = %q, want %q", got, "视频详情 - 看剧")
	}
	if got := (ShowPage{}).DocumentTitle(); got != "视频详情" {
		t.Errorf("DocumentTitle() empty = %q, want %q", got, "视频详情")
	}
	if got := (ShowPage{}).BarTitle(); got != "视频详情" {
		t.Errorf("BarTitle() empty must default to 视频详情, got %q", got)
	}
	if got := (ShowPage{PageTitle: "自定义"}).BarTitle(); got != "自定义" {
		t.Errorf("explicit PageTitle must win, got %q", got)
	}
}

// TestShowTemplateName locks the lookup name: ParseFS names the template by its
// base name ("show.html"), which is the exact value the page API must put in
// the template name once the render embed glob includes templates/kanju/
// vod_role/*. A rename here breaks the lookup.
func TestShowTemplateName(t *testing.T) {
	if showTmpl.Name() != "show.html" {
		t.Errorf("template base name = %q, want %q", showTmpl.Name(), "show.html")
	}
	if showTmpl.Lookup("show.html") == nil {
		t.Errorf("Lookup(%q) is nil", "show.html")
	}
}

// TestShowPageJSONContract locks the wire shape the internal page API must
// produce for the kanju /vod/role page: exact field names and order.
func TestShowPageJSONContract(t *testing.T) {
	p := fullPage()

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"看剧","description":"合成描述","keywords":"电影,动作","canonical":"https://example.test/vod/role/1","robots":"index,follow","lang":"zh-Hans","alternates":[{"lang":"zh-Hans","href":"/vod/role/1"},{"lang":"zh-Hant","href":"/zh-Hant/vod/role/1"}],"page_title":"视频详情","vod":{"id":1,"name":"某剧","pic":"https://example.test/vod/1.jpg"},"total":2,"roles":[{"id":10,"name":"张三","pic":"/pic/10.jpg","actor_name":"李四"}]}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back ShowPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestShowPageJSONOmittedWhenEmpty locks the omitempty shape for unset fields.
func TestShowPageJSONOmittedWhenEmpty(t *testing.T) {
	b, err := json.Marshal(ShowPage{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got := string(b)
	for _, key := range []string{`"site_name"`, `"description"`, `"keywords"`, `"canonical"`, `"robots"`, `"lang"`, `"alternates"`, `"page_title"`, `"total"`, `"roles"`} {
		if strings.Contains(got, key) {
			t.Errorf("unset field %s must be omitted, got: %s", key, got)
		}
	}
	// The vod field is always present (empty row), matching the shared shell
	// contract that the controller always supplies a vod row; the zero-value
	// id/name are omitted.
	if !strings.Contains(got, `"vod":{}`) {
		t.Errorf("vod must always be emitted, got: %s", got)
	}
}
