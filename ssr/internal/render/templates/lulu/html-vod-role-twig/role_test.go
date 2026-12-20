package vodrole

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

// fullPage returns a populated lulu vod role page for positive-path
// assertions. Title is left empty so DocumentTitle falls back to the faithful
// v11 lulu title block "{page_title} - {site}".
func fullPage() ShowPage {
	return ShowPage{
		SiteName:    "噜噜视频",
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

// TestShowDocumentShell locks the lulu document shell: a standalone HTML
// document with the lulu theme language, mobile viewport, referrer policy and
// theme color, inherited from v11's lulu base layout.
func TestShowDocumentShell(t *testing.T) {
	got := render(t, ShowPage{Vod: Vod{ID: 1, Name: "某剧"}})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("lulu document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover">`) {
		t.Errorf("lulu viewport meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("lulu referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#efe6ed">`) {
		t.Errorf("lulu theme-color meta missing:\n%s", got)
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
	if !strings.Contains(got, `<title>视频详情 - 噜噜视频</title>`) {
		t.Errorf("document title missing (v11 title block fallback):\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">视频详情</span>`) {
		t.Errorf("title-bar text missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-detail__title">视频详情</h1>`) {
		t.Errorf("detail heading missing:\n%s", got)
	}
	// v11 lulu _generic/detail.twig back control: home target + data-k-safe-back
	// hook + chevronL icon (icon.twig, stroke-width 1.8) + page_back label.
	if !strings.Contains(got, `<a class="k-page__back" href="/" data-k-safe-back aria-label="返回">`) {
		t.Errorf("back link missing or wrong target/label (v11 page_back = 返回):\n%s", got)
	}
	if !strings.Contains(got, `<path d="m15 18-6-6 6-6"/>`) {
		t.Errorf("back link chevronL icon missing:\n%s", got)
	}
}

// TestShowMetadata asserts the resolved title/description/keywords/canonical/
// robots/alternates and the vod-derived Open Graph/Twitter cards are rendered.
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

	// Open Graph / Twitter cards (v11 seo_meta.twig → SocialMeta, vod → video.other).
	for _, want := range []string{
		`<meta property="og:type" content="video.other">`,
		`<meta property="og:title" content="某剧">`,
		`<meta property="og:description" content="合成描述">`,
		`<meta property="og:url" content="https://example.test/vod/role/1">`,
		`<meta property="og:image" content="https://example.test/vod/1.jpg">`,
		`<meta name="twitter:card" content="summary_large_image">`,
		`<meta name="twitter:title" content="某剧">`,
		`<meta name="twitter:description" content="合成描述">`,
		`<meta name="twitter:image" content="https://example.test/vod/1.jpg">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("social meta missing %q:\n%s", want, got)
		}
	}
}

// TestShowNoImageOmitsSocialImage asserts a vod without a poster still emits
// og:type/title but omits og:image/twitter:image (v11 SocialMeta skips empty
// images).
func TestShowNoImageOmitsSocialImage(t *testing.T) {
	got := render(t, ShowPage{SiteName: "噜噜视频", Vod: Vod{ID: 1, Name: "某剧"}})

	if strings.Contains(got, "og:image") || strings.Contains(got, "twitter:image") {
		t.Errorf("vod without a poster must not emit og:image/twitter:image:\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:type" content="video.other">`) {
		t.Errorf("og:type must still be present for a named vod:\n%s", got)
	}
}

// TestShowNoVodOmitsSocialMeta asserts a model without a vod emits no social
// cards at all (v11 seo_meta.twig leaves _sm_item null when no entity row has
// a truthy id).
func TestShowNoVodOmitsSocialMeta(t *testing.T) {
	got := render(t, ShowPage{})

	if strings.Contains(got, "og:type") || strings.Contains(got, "twitter:") {
		t.Errorf("an empty vod must not emit social cards:\n%s", got)
	}
}

// TestShowSocialMetaGate locks the faithful id-truthiness gate: v11
// seo_meta.twig only sets _sm_item for an entity row whose id is truthy, and
// SocialMeta::render returns nothing for an empty title. A named vod without an
// id, or a vod with an id but no name, must emit no social cards — even though
// the name field alone is populated in the first case.
func TestShowSocialMetaGate(t *testing.T) {
	nameOnly := render(t, ShowPage{Vod: Vod{Name: "某剧"}})
	if strings.Contains(nameOnly, "og:type") || strings.Contains(nameOnly, "twitter:") {
		t.Errorf("vod without an id must not emit social cards (v11 _sm_item id gate):\n%s", nameOnly)
	}

	idOnly := render(t, ShowPage{Vod: Vod{ID: 1}})
	if strings.Contains(idOnly, "og:type") || strings.Contains(idOnly, "twitter:") {
		t.Errorf("vod with an id but no name must not emit social cards (SocialMeta empty-title short-circuit):\n%s", idOnly)
	}
}

// TestShowRolesCarriedNotRendered locks the faithful v11 lulu gap: the role
// list is carried in the wire model but the lulu vod/role template does not
// draw it (v11 lulu maps neither `vod` nor `roles` into _generic/detail.twig's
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
			t.Errorf("lulu vod role page must not render the role list, but leaked %q:\n%s", leak, got)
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

// TestShowXSSEscaping is the negative example: the vod name, document title,
// description and site name carrying markup are escaped in every context
// (<title>, meta content), never emitted as live HTML.
func TestShowXSSEscaping(t *testing.T) {
	got := render(t, ShowPage{
		SiteName:    "噜噜视频",
		Title:       `<title>注入</title>`,
		Description: `合成 <img src=x onerror=alert(1)> 描述`,
		Keywords:    `电影,<script>alert(2)</script>`,
		Vod:         Vod{ID: 1, Name: `<script>alert(3)</script>`, Pic: `https://example.test/p/1.jpg?x=1&y=2`},
	})

	if strings.Contains(strings.ToLower(got), "<script>alert") {
		t.Errorf("vod name markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `content="&lt;script&gt;alert(3)&lt;/script&gt;"`) {
		t.Errorf("escaped vod name missing from og:title:\n%s", got)
	}
	if strings.Contains(got, `<img src=x`) {
		t.Errorf("description markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `content="合成 &lt;img src=x onerror=alert(1)&gt; 描述"`) {
		t.Errorf("escaped description missing:\n%s", got)
	}
	if strings.Contains(got, `<title>注入</title>`) {
		t.Errorf("document title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `&lt;title&gt;注入&lt;/title&gt;`) {
		t.Errorf("escaped document title missing:\n%s", got)
	}

	// The site name only reaches the <title> via the fallback block (an
	// explicit Title wins), so assert its escaping on a separate render.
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
		SiteName:  "噜噜视频",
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

	unsafe := render(t, ShowPage{SiteName: "噜噜视频", Canonical: "javascript:alert(1)", Vod: Vod{ID: 1, Name: "某剧"}})
	// The canonical <link href> is a URL attribute, so html/template neutralizes
	// the unsafe scheme. The og:url meta `content` attribute is plain text
	// metadata (not a browser-loaded URL), so it is only HTML-escaped there.
	if !strings.Contains(unsafe, `<link rel="canonical" href="#ZgotmplZ">`) {
		t.Errorf("unsafe canonical scheme not neutralized in href:\n%s", unsafe)
	}
}

// TestShowEmptyState asserts the empty model renders the faithful lulu stub
// shell: "视频详情" title/heading and the placeholder poster, without
// JavaScript and without any tags/meta/content blocks.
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

// TestShowTitleFallback locks DocumentTitle/BarTitle against the v11 lulu title
// block and page_title fallback.
func TestShowTitleFallback(t *testing.T) {
	withSite := render(t, ShowPage{SiteName: "噜噜视频", Vod: Vod{ID: 1, Name: "某剧"}})
	if !strings.Contains(withSite, `<title>视频详情 - 噜噜视频</title>`) {
		t.Errorf("title block fallback missing:\n%s", withSite)
	}

	bare := render(t, ShowPage{})
	if !strings.Contains(bare, `<title>视频详情</title>`) {
		t.Errorf("bare title fallback missing:\n%s", bare)
	}

	explicit := render(t, ShowPage{SiteName: "噜噜视频", Title: "显式标题", Vod: Vod{ID: 1, Name: "某剧"}})
	if !strings.Contains(explicit, `<title>显式标题</title>`) {
		t.Errorf("explicit Title must win:\n%s", explicit)
	}
}

func TestDocumentTitleAndBarTitle(t *testing.T) {
	if got := (ShowPage{SiteName: "噜噜视频"}).DocumentTitle(); got != "视频详情 - 噜噜视频" {
		t.Errorf("DocumentTitle() = %q, want %q", got, "视频详情 - 噜噜视频")
	}
	if got := (ShowPage{}).DocumentTitle(); got != "视频详情" {
		t.Errorf("DocumentTitle() empty = %q, want %q", got, "视频详情")
	}
	if got := (ShowPage{SiteName: "噜噜视频", Title: "显式", Vod: Vod{Name: "某剧"}}).DocumentTitle(); got != "显式" {
		t.Errorf("explicit Title must win, got %q", got)
	}
	if got := (ShowPage{}).BarTitle(); got != "视频详情" {
		t.Errorf("BarTitle() empty must default to 视频详情, got %q", got)
	}
	if got := (ShowPage{PageTitle: "自定义"}).BarTitle(); got != "自定义" {
		t.Errorf("explicit PageTitle must win, got %q", got)
	}
}

func TestHasSocialMeta(t *testing.T) {
	if !(ShowPage{Vod: Vod{ID: 1, Name: "某剧"}}).HasSocialMeta() {
		t.Errorf("named vod with id must gate social meta on")
	}
	if (ShowPage{Vod: Vod{Name: "某剧"}}).HasSocialMeta() {
		t.Errorf("vod without id must gate social meta off")
	}
	if (ShowPage{Vod: Vod{ID: 1}}).HasSocialMeta() {
		t.Errorf("vod with empty name must gate social meta off")
	}
	if (ShowPage{Vod: Vod{ID: 1, Name: "   "}}).HasSocialMeta() {
		t.Errorf("vod with whitespace-only name must gate social meta off")
	}
	if (ShowPage{}).HasSocialMeta() {
		t.Errorf("empty page must gate social meta off")
	}
}

// TestShowTemplateName locks the lookup name: ParseFS names the template by its
// base name ("role.html"), which is the exact value the page API must put in
// the template name once the render embed glob includes
// templates/lulu/html-vod-role-twig/*.html. A rename here breaks the lookup.
func TestShowTemplateName(t *testing.T) {
	if roleTmpl.Name() != "role.html" {
		t.Errorf("template base name = %q, want %q", roleTmpl.Name(), "role.html")
	}
	if roleTmpl.Lookup("role.html") == nil {
		t.Errorf("Lookup(%q) is nil", "role.html")
	}
}

// TestShowPageJSONContract locks the wire shape the internal page API must
// produce for the lulu /vod/role page: exact field names and order.
func TestShowPageJSONContract(t *testing.T) {
	p := fullPage()

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"噜噜视频","description":"合成描述","keywords":"电影,动作","canonical":"https://example.test/vod/role/1","robots":"index,follow","lang":"zh-Hans","alternates":[{"lang":"zh-Hans","href":"/vod/role/1"},{"lang":"zh-Hant","href":"/zh-Hant/vod/role/1"}],"page_title":"视频详情","vod":{"id":1,"name":"某剧","pic":"https://example.test/vod/1.jpg"},"total":2,"roles":[{"id":10,"name":"张三","pic":"/pic/10.jpg","actor_name":"李四"}]}`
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
	for _, key := range []string{`"site_name"`, `"title"`, `"description"`, `"keywords"`, `"canonical"`, `"robots"`, `"lang"`, `"alternates"`, `"page_title"`, `"total"`, `"roles"`} {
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
