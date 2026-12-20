package voddown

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

// fullPage returns a populated down page for positive-path assertions.
func fullPage() Page {
	return Page{
		SiteName:    "噜噜视频",
		Title:       "视频详情 - 噜噜视频",
		Description: "合成描述",
		Keywords:    "电影,下载",
		Canonical:   "https://example.test/down/1/1/1",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/down/1/1/1"},
			{Lang: "zh-Hant", Href: "/zh-Hant/down/1/1/1"},
		},
		PageTitle: "视频详情",
		Vod: Vod{
			ID:       1,
			Name:     "第一集",
			Pic:      "https://example.test/poster/1.jpg",
			PicThumb: "https://example.test/poster/1_t.jpg",
		},
	}
}

// TestRenderNoJSFirstScreen asserts the lulu vod down first screen is a
// standalone HTML document whose title, SEO metadata, back bar and the generic
// detail card are served server-side, without any <script> dependency.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">视频详情</span>`) {
		t.Errorf("title-bar text missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-detail__title">视频详情</h1>`) {
		t.Errorf("detail card h1 missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-page__back" href="/" data-k-safe-back aria-label="返回">返回</a>`) {
		t.Errorf("back link missing or wrong shape (v11 page_back = 返回):\n%s", got)
	}
}

// TestRenderMetadata asserts the document shell metadata matches v11.
func TestRenderMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "<title>视频详情 - 噜噜视频</title>") {
		t.Errorf("title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="电影,下载">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/down/1/1/1">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/down/1/1/1">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hant" href="/zh-Hant/down/1/1/1">`) {
		t.Errorf("zh-Hant alternate missing:\n%s", got)
	}
}

// TestRenderSocialMetaFromVod asserts v11 seo_meta.twig reads the public `vod`
// row and emits a video.other social card even though the generic detail body
// does not render the vod.
func TestRenderSocialMetaFromVod(t *testing.T) {
	got := render(t, fullPage())

	for _, want := range []string{
		`<meta property="og:type" content="video.other">`,
		`<meta property="og:title" content="第一集">`,
		`<meta property="og:description" content="合成描述">`,
		`<meta property="og:url" content="https://example.test/down/1/1/1">`,
		`<meta property="og:image" content="https://example.test/poster/1.jpg">`,
		`<meta name="twitter:card" content="summary_large_image">`,
		`<meta name="twitter:title" content="第一集">`,
		`<meta name="twitter:description" content="合成描述">`,
		`<meta name="twitter:image" content="https://example.test/poster/1.jpg">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("social meta missing %q:\n%s", want, got)
		}
	}
}

// TestRenderNoVodOmitsSocialMeta asserts a page without a vod (or with an
// empty vod name) emits no social card, matching seo_meta.twig's `_sm_item is
// not null` gate.
func TestRenderNoVodOmitsSocialMeta(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})
	if strings.Contains(got, "og:") || strings.Contains(got, "twitter:") {
		t.Errorf("a page without a vod must not emit social meta:\n%s", got)
	}
}

// TestRenderEmptyCardFidelity is the core v11-fidelity assertion: the lulu
// down page sets page_title but no `item`, so the generic detail card is empty
// — it must render the placeholder poster, the "视频详情" heading and nothing
// else (no remarks badge, tags, meta, blurb/sub, content or related grid), and
// must not render the default-theme download-url list / episode navigation /
// down_gate panel.
func TestRenderEmptyCardFidelity(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `src="`+PlaceholderPoster+`"`) {
		t.Errorf("placeholder poster missing:\n%s", got)
	}
	if !strings.Contains(got, `alt="视频详情"`) {
		t.Errorf("poster alt must fall back to the page title (empty row name):\n%s", got)
	}

	for _, absent := range []string{
		"k-lcard__tag",      // remarks badge
		"k-detail__tags",    // tags block
		"k-detail__sub",     // year·area / blurb sub line
		"k-detail__content", // content block
		"k-sec",             // related grid section
		"k-grid",            // related grid
		"downer-list",       // default-theme download-url list
		"downer-url",        // default-theme download line
		"downer-current",    // default-theme current episode
		"down_gate",         // down_gate panel
		"copyright_notice",  // closed-gate notice
	} {
		if strings.Contains(got, absent) {
			t.Errorf("empty down card must not render %q:\n%s", absent, got)
		}
	}
}

// TestRenderEmptyState locks the server-rendered empty shell: a missing-everything
// page renders the back bar, the placeholder poster and the "视频详情" heading,
// with no JavaScript and no metadata tags.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, "<title>视频详情</title>") {
		t.Errorf("empty down title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-detail__title">视频详情</h1>`) {
		t.Errorf("empty down h1 fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `src="`+PlaceholderPoster+`"`) {
		t.Errorf("empty placeholder poster missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("empty lang default missing:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderMetadataOmitted locks the v11 metadata shape: with no
// description/keywords/canonical/robots/alternates the corresponding tags are
// absent (the lulu down stub never sets a robots meta).
func TestRenderMetadataOmitted(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	for _, absent := range []string{
		`name="description"`,
		`name="keywords"`,
		`rel="canonical"`,
		`name="robots"`,
		`rel="alternate"`,
	} {
		if strings.Contains(got, absent) {
			t.Errorf("%s must be absent when the field is empty:\n%s", absent, got)
		}
	}
	if !strings.Contains(got, "<title>视频详情 - 噜噜视频</title>") {
		t.Errorf("composed title missing:\n%s", got)
	}
}

// TestRenderEscapesContent asserts the title, site name, page title,
// description, keywords, canonical and vod name are escaped contextually
// (XSS) — injected markup must never emit raw tags or an inline script.
func TestRenderEscapesContent(t *testing.T) {
	const evil = `<script>alert("x")</script> & 详情`
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Title:       evil,
		Description: `<meta name="x" content="y">`,
		Keywords:    "A&B,<危险>",
		Canonical:   "https://example.test/down/1/1/1?a=1&b=2",
		Vod: Vod{
			ID:   1,
			Name: evil,
			Pic:  "https://example.test/poster/1.jpg?x=1&y=2",
		},
	})

	// Raw markup in title / vod.name must never survive.
	if strings.Contains(got, "<script>alert") {
		t.Errorf("raw markup in title/vod.name was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;") {
		t.Errorf("escaped vod name missing from the output:\n%s", got)
	}
	// Attribute-context escaping of the double quote.
	if !strings.Contains(got, "&#34;x&#34;") {
		t.Errorf("escaped double quote in attribute value missing:\n%s", got)
	}
	// Description markup is escaped.
	if strings.Contains(got, `<meta name="x"`) {
		t.Errorf("description markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;meta name=&#34;x&#34;") {
		t.Errorf("escaped description missing:\n%s", got)
	}
	// Keywords markup is escaped.
	if strings.Contains(got, "<危险>") {
		t.Errorf("keywords markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "A&amp;B") {
		t.Errorf("ampersand in keywords not escaped:\n%s", got)
	}
	// Ampersand in canonical href is escaped.
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/down/1/1/1?a=1&amp;b=2">`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	// Ampersand in the poster image URL is escaped.
	if !strings.Contains(got, `content="https://example.test/poster/1.jpg?x=1&amp;y=2"`) {
		t.Errorf("ampersand in og:image not escaped:\n%s", got)
	}
}

// TestRenderUnsafeURLNeutralized asserts html/template neutralizes unsafe URL
// schemes in URL-valued attributes (the canonical link href) instead of
// emitting them.
func TestRenderUnsafeURLNeutralized(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		Canonical: "javascript:alert(1)",
		Vod: Vod{
			ID:   1,
			Name: "第一集",
		},
	})

	if strings.Contains(got, `<link rel="canonical" href="javascript:`) {
		t.Errorf("unsafe canonical URL emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="#ZgotmplZ">`) {
		t.Errorf("unsafe canonical URL not neutralized:\n%s", got)
	}
}

// TestRenderErrorState asserts the whole-page error state renders an escaped,
// role=alert notice and suppresses the normal detail shell.
func TestRenderErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "视频详情",
		Error:     "下载数据加载失败 <重试>",
	})

	if !strings.Contains(got, `role="alert"`) {
		t.Errorf("error state must be announced with role=alert:\n%s", got)
	}
	if !strings.Contains(got, "下载数据加载失败 &lt;重试&gt;") {
		t.Errorf("escaped error message missing:\n%s", got)
	}
	if strings.Contains(got, "<重试>") {
		t.Errorf("raw markup in the error message was not escaped:\n%s", got)
	}
	// The normal empty-state shell is suppressed.
	if strings.Contains(got, "k-detail__cover") {
		t.Errorf("error state must suppress the normal detail shell:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("error first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestDocumentTitle locks the <title> composition rule and the defaulting
// helpers (v11 detail.twig title block: "{page_title} - {_doc_site}").
func TestDocumentTitle(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"explicit-title", Page{Title: "自定义标题", PageTitle: "视频详情", SiteName: "噜噜视频"}, "自定义标题"},
		{"composed", Page{PageTitle: "视频详情", SiteName: "噜噜视频"}, "视频详情 - 噜噜视频"},
		{"default-page-title", Page{SiteName: "噜噜视频"}, "视频详情 - 噜噜视频"},
		{"no-site-name", Page{PageTitle: "视频详情"}, "视频详情"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocumentTitle(); got != c.want {
				t.Errorf("DocumentTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestDefaults locks the LangOr / PageTitleOr / HasError helpers.
func TestDefaults(t *testing.T) {
	if got := (Page{}).LangOr(); got != defaultLang {
		t.Errorf("empty LangOr must default to %s, got %q", defaultLang, got)
	}
	if got := (Page{Lang: "zh-Hant"}).LangOr(); got != "zh-Hant" {
		t.Errorf("explicit Lang must win, got %q", got)
	}
	if got := (Page{}).PageTitleOr(); got != defaultPageTitle {
		t.Errorf("empty PageTitleOr must default to %s, got %q", defaultPageTitle, got)
	}
	if got := (Page{PageTitle: "自定义"}).PageTitleOr(); got != "自定义" {
		t.Errorf("explicit PageTitle must win, got %q", got)
	}
	if (Page{}).HasError() {
		t.Errorf("empty page must not report an error")
	}
	if !(Page{Error: "x"}).HasError() {
		t.Errorf("page with an error must report it")
	}
}

// TestVodPosterFallback locks the og:image source precedence.
func TestVodPosterFallback(t *testing.T) {
	if got := (Vod{Pic: "a.jpg", PicThumb: "a_t.jpg"}).Poster(); got != "a.jpg" {
		t.Errorf("Pic must win, got %q", got)
	}
	if got := (Vod{PicThumb: "a_t.jpg"}).Poster(); got != "a_t.jpg" {
		t.Errorf("PicThumb must apply when Pic is empty, got %q", got)
	}
	if got := (Vod{}).Poster(); got != "" {
		t.Errorf("empty poster must be empty, got %q", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu vod down page: field names, and that it round-trips losslessly.
func TestPageJSONContract(t *testing.T) {
	p := fullPage()

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"title":"视频详情 - 噜噜视频"`,
		`"description":"合成描述"`,
		`"keywords":"电影,下载"`,
		`"canonical":"https://example.test/down/1/1/1"`,
		`"robots":"index,follow"`,
		`"lang":"zh-Hans"`,
		`"alternates":[{"lang":"zh-Hans","href":"/down/1/1/1"},{"lang":"zh-Hant","href":"/zh-Hant/down/1/1/1"}]`,
		`"page_title":"视频详情"`,
		`"vod":{"id":1,"name":"第一集","pic":"https://example.test/poster/1.jpg","pic_thumb":"https://example.test/poster/1_t.jpg"}`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n got: %s", want, b)
		}
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestPageJSONOmittedWhenEmpty asserts omitempty on every optional field while
// the vod row always serializes (it is the page's identity anchor).
func TestPageJSONOmittedWhenEmpty(t *testing.T) {
	p := Page{Vod: Vod{ID: 1}}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got := string(b)
	for _, key := range []string{`"site_name"`, `"title"`, `"description"`, `"keywords"`, `"canonical"`, `"robots"`, `"lang"`, `"alternates"`, `"page_title"`, `"error"`} {
		if strings.Contains(got, key) {
			t.Errorf("unset field %s must be omitted, got: %s", key, got)
		}
	}
	if !strings.Contains(got, `"vod":{"id":1}`) {
		t.Errorf("vod must always serialize, got: %s", got)
	}
}

// TestTemplateName locks the lookup name: ParseFS names the template by its
// base name ("down.html"), the exact value the internal page API must return
// once the render embed glob includes templates/lulu/html-vod-down-twig/*.
func TestTemplateName(t *testing.T) {
	if downTmpl.Name() != "down.html" {
		t.Errorf("template base name = %q, want %q", downTmpl.Name(), "down.html")
	}
	if downTmpl.Lookup("down.html") == nil {
		t.Errorf("Lookup(%q) is nil", "down.html")
	}
}
