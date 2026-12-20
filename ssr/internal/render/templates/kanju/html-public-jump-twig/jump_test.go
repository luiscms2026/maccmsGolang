package publicjump

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p JumpPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderNoJSFirstScreen asserts the kanju notice/jump page is a standalone
// HTML document whose back bar, h1 and empty state are served server-side and
// escaped, with no <script> dependency. It also locks the plain `k-page` shell:
// the generic list is invoked WITHOUT page_mod/card_module/module, so it must
// NOT be the book shell (k-page--book) and must NOT render chips, a card grid
// or the detail shell.
func TestRenderNoJSFirstScreen(t *testing.T) {
	const title = `合成 <提示> "标题" & 详情`
	got := render(t, JumpPage{
		SiteName:  "看剧站",
		Title:     title,
		Canonical: "https://example.test/",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;提示&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+" - 看剧站</title>") {
		t.Errorf("escaped title with site suffix missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-page__title\">"+escaped+"</h1>") {
		t.Errorf("escaped title missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, "<span class=\"k-page__bar-title\">"+escaped+"</span>") {
		t.Errorf("escaped title missing from header bar:\n%s", got)
	}
	if strings.Contains(got, "<提示>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}

	// The generic list runs with _mod == "" (no page_mod/card_module set by
	// jump.twig), so the shell is the plain k-page, not the book shell.
	if !strings.Contains(got, `<div class="k-page">`) {
		t.Errorf("plain k-page shell missing:\n%s", got)
	}
	if strings.Contains(got, "k-page--book") || strings.Contains(got, "k-page--art") || strings.Contains(got, "k-page--manga") {
		t.Errorf("jump page must not use the book shell:\n%s", got)
	}
	// No chips nav, no grid, no cards, no detail body.
	if strings.Contains(got, "data-k-filter") {
		t.Errorf("jump page must not render the category chips nav:\n%s", got)
	}
	if strings.Contains(got, "k-grid") || strings.Contains(got, "k-lcard") {
		t.Errorf("jump page must not render a card grid:\n%s", got)
	}
	if strings.Contains(got, "k-detail") {
		t.Errorf("jump page must not render the detail shell:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-page__back" href="/"`) {
		t.Errorf("back link to / missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
}

// TestRenderBackIcon locks the v11 back icon markup: the chevronL icon renders
// with the icon.twig svg attributes (xmlns, stroke-width 1.8, stroke-linecap/
// linejoin round) at size 18, inside the back link with aria-label "返回".
func TestRenderBackIcon(t *testing.T) {
	got := render(t, JumpPage{SiteName: "看剧站"})

	if !strings.Contains(got, `<a class="k-page__back" href="/" aria-label="返回">`) {
		t.Errorf("back link with aria-label missing:\n%s", got)
	}
	if !strings.Contains(got, `xmlns="http://www.w3.org/2000/svg"`) {
		t.Errorf("back icon svg xmlns missing:\n%s", got)
	}
	if !strings.Contains(got, `stroke-width="1.8"`) {
		t.Errorf("back icon stroke-width must be 1.8 (v11 icon.twig default):\n%s", got)
	}
	if !strings.Contains(got, `<path d="m15 18-6-6 6-6"/>`) {
		t.Errorf("back icon chevronL path missing:\n%s", got)
	}
	if !strings.Contains(got, `width="18" height="18"`) {
		t.Errorf("back icon size must be 18 (v11 list.twig size):\n%s", got)
	}
}

// TestRenderNoNoticeDocument locks the kanju-specific behaviour: unlike the
// default theme (which renders jump-wrap / weui_msg_jump with the redirect link
// and countdown), kanju's public/jump reuses the generic list shell and renders
// none of that notice markup — no id="href", no id="wait", no form and no
// external analytics iframe.
func TestRenderNoNoticeDocument(t *testing.T) {
	got := render(t, JumpPage{SiteName: "看剧站"})

	for _, marker := range []string{"jump-wrap", "weui_msg_jump", "weui_icon", "weui_text", "id=\"href\"", "id=\"wait\"", "<form", "<input", "<iframe"} {
		if strings.Contains(got, marker) {
			t.Errorf("kanju public/jump must not render the default notice document (found %q):\n%s", marker, got)
		}
	}
	if strings.Contains(got, "data-2919") || strings.Contains(got, "cdn.") {
		t.Errorf("kanju jump page must not emit an external analytics beacon:\n%s", got)
	}
}

// TestRenderTitleFallback locks the <title> fallback chain: an explicit Title
// is used with the site name always appended (v11 `{{ _title }} - {{ site.name
// }}`); an empty title falls back to "提示" (v11 pt_notice); a missing site
// name yields the bare title.
func TestRenderTitleFallback(t *testing.T) {
	t.Run("explicit-title-with-site", func(t *testing.T) {
		got := render(t, JumpPage{SiteName: "站", Title: "页面不存在"})
		if !strings.Contains(got, "<title>页面不存在 - 站</title>") {
			t.Errorf("explicit title with site suffix missing:\n%s", got)
		}
	})
	t.Run("empty-title-falls-back-to-notice", func(t *testing.T) {
		got := render(t, JumpPage{SiteName: "站"})
		if !strings.Contains(got, "<title>提示 - 站</title>") {
			t.Errorf("empty title must fall back to 提示 in <title>:\n%s", got)
		}
		if !strings.Contains(got, `<h1 class="k-page__title">提示</h1>`) {
			t.Errorf("empty title must fall back to 提示 in <h1>:\n%s", got)
		}
		if !strings.Contains(got, `<span class="k-page__bar-title">提示</span>`) {
			t.Errorf("empty title must fall back to 提示 in the bar:\n%s", got)
		}
	})
	t.Run("bare-title-without-site-name", func(t *testing.T) {
		got := render(t, JumpPage{Title: "页面不存在"})
		if !strings.Contains(got, "<title>页面不存在</title>") {
			t.Errorf("bare title without site name missing:\n%s", got)
		}
	})
}

// TestRenderEmptyState asserts the page always renders the server-side
// placeholder (the v11 template has no item source), never a grid or cards, and
// that a custom empty_text overrides the default.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, JumpPage{SiteName: "看剧站"})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-grid") || strings.Contains(got, "k-lcard") {
		t.Errorf("empty page must not render a grid or cards:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}

	custom := render(t, JumpPage{SiteName: "看剧站", EmptyText: "页面不存在"})
	if !strings.Contains(custom, `<div class="k-rail-empty">页面不存在</div>`) {
		t.Errorf("custom empty text missing:\n%s", custom)
	}
}

// TestRenderLinkEscaping asserts URLs are context-escaped and unsafe schemes
// are neutralized by html/template (never emitted as executable javascript:).
func TestRenderLinkEscaping(t *testing.T) {
	got := render(t, JumpPage{
		SiteName:  "看剧站",
		Canonical: "https://example.test/?a=1&b=2",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/?a=1&b=2"},
			{Lang: "en", Href: "/en/?a=1&b=2"},
		},
	})

	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/?a=1&amp;b=2">`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/?a=1&amp;b=2">`) {
		t.Errorf("ampersand in alternate href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/?a=1&amp;b=2">`) {
		t.Errorf("ampersand in en alternate href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
}

// TestRenderCanonicalNeutralized asserts an unsafe canonical scheme is
// neutralized by html/template's URL sanitizer.
func TestRenderCanonicalNeutralized(t *testing.T) {
	got := render(t, JumpPage{SiteName: "站", Canonical: "javascript:alert(1)"})

	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe canonical scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe canonical scheme not neutralized:\n%s", got)
	}
}

// TestRenderDefaults asserts the page-level defaults (lang, title) are applied
// when fields are empty.
func TestRenderDefaults(t *testing.T) {
	got := render(t, JumpPage{SiteName: "看剧站"})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>提示 - 看剧站</title>") {
		t.Errorf("default title with site suffix missing:\n%s", got)
	}
}

// TestRenderCustomLang asserts a non-default lang drives the html attribute and
// leaves the zh-Hans title fallback intact (the model does not carry an i18n
// table; the internal page API resolves the localized page_title before
// rendering).
func TestRenderCustomLang(t *testing.T) {
	got := render(t, JumpPage{SiteName: "站", Lang: "en"})

	if !strings.Contains(got, `<html lang="en">`) {
		t.Errorf("custom lang attribute missing:\n%s", got)
	}
}

// TestJumpPageJSONContract locks the wire shape the internal page API must
// produce: site_name, title, lang, canonical, alternates and empty_text; the Go
// field names must not leak, and the shape must round-trip.
func TestJumpPageJSONContract(t *testing.T) {
	p := JumpPage{
		SiteName:  "看剧站",
		Title:     "页面不存在",
		Lang:      "zh-Hans",
		Canonical: "/",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/"},
			{Lang: "en", Href: "/en/"},
		},
		EmptyText: "暂无内容",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"site_name":"看剧站"`,
		`"title":"页面不存在"`,
		`"lang":"zh-Hans"`,
		`"canonical":"/"`,
		`"alternates":[{"lang":"zh-Hans","href":"/"},{"lang":"en","href":"/en/"}]`,
		`"empty_text":"暂无内容"`,
	} {
		if !strings.Contains(string(b), key) {
			t.Errorf("wire key missing %s:\n got: %s", key, b)
		}
	}
	for _, leak := range []string{`"SiteName"`, `"Title"`, `"Lang"`, `"Canonical"`, `"Alternates"`, `"EmptyText"`} {
		if strings.Contains(string(b), leak) {
			t.Errorf("Go field name leaked into JSON: %s\n%s", leak, b)
		}
	}

	var back JumpPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestPageHelpers locks the fallback helpers.
func TestPageHelpers(t *testing.T) {
	if got := (JumpPage{}).TitleOr(); got != DefaultTitle {
		t.Errorf("TitleOr empty = %q, want %q", got, DefaultTitle)
	}
	if got := (JumpPage{Title: "页面不存在"}).TitleOr(); got != "页面不存在" {
		t.Errorf("TitleOr override = %q, want 页面不存在", got)
	}
	if got := (JumpPage{}).LangOr(); got != DefaultLang {
		t.Errorf("LangOr empty = %q, want %q", got, DefaultLang)
	}
	if got := (JumpPage{Lang: "en"}).LangOr(); got != "en" {
		t.Errorf("LangOr override = %q, want en", got)
	}
	if got := (JumpPage{}).EmptyTextOr(); got != DefaultEmptyText {
		t.Errorf("EmptyTextOr empty = %q, want %q", got, DefaultEmptyText)
	}
	if got := (JumpPage{EmptyText: "占位"}).EmptyTextOr(); got != "占位" {
		t.Errorf("EmptyTextOr override = %q, want 占位", got)
	}
	if got := (JumpPage{}).DocumentTitle(); got != DefaultTitle {
		t.Errorf("DocumentTitle empty = %q, want %q", got, DefaultTitle)
	}
	if got := (JumpPage{SiteName: "站"}).DocumentTitle(); got != DefaultTitle+" - 站" {
		t.Errorf("DocumentTitle with site = %q, want %q", got, DefaultTitle+" - 站")
	}
	if got := (JumpPage{Title: "T", SiteName: "S"}).DocumentTitle(); got != "T - S" {
		t.Errorf("DocumentTitle = %q, want T - S", got)
	}
}

// TestRenderTemplateName locks the lookup name: ParseFS names the template by
// its base name ("jump.html"). The shared renderer must dispatch on this name
// once it learns theme dispatch.
func TestRenderTemplateName(t *testing.T) {
	if tmpl.Name() != "jump.html" {
		t.Errorf("template base name = %q, want %q", tmpl.Name(), "jump.html")
	}
	if tmpl.Lookup("jump.html") == nil {
		t.Errorf("Lookup(%q) is nil", "jump.html")
	}
}
