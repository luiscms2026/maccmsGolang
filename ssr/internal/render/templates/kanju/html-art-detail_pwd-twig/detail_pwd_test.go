package art_detail_pwd

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p DetailPwdPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderNoJSFirstScreen asserts the kanju art password-gate page is a
// standalone HTML document whose back bar, h1 and empty state are served
// server-side and escaped, with no <script> dependency. It also locks the
// plain `k-page` shell: the generic list is invoked WITHOUT page_mod/
// card_module, so it must NOT be the book shell (k-page--book k-page--art)
// and must NOT render the detail shell or any card grid.
func TestRenderNoJSFirstScreen(t *testing.T) {
	const title = `合成 <文章> "标题" & 详情`
	got := render(t, DetailPwdPage{
		SiteName:  "看剧站",
		Title:     title,
		Canonical: "https://example.test/art/1",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;文章&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+" - 看剧站</title>") {
		t.Errorf("escaped title with site suffix missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-page__title\">"+escaped+"</h1>") {
		t.Errorf("escaped title missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, "<span class=\"k-page__bar-title\">"+escaped+"</span>") {
		t.Errorf("escaped title missing from header bar:\n%s", got)
	}
	if strings.Contains(got, "<文章>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}

	// The generic list runs with _mod == "" (no page_mod/card_module set by
	// detail_pwd.twig), so the shell is the plain k-page, not the book shell.
	if !strings.Contains(got, `<div class="k-page">`) {
		t.Errorf("plain k-page shell missing:\n%s", got)
	}
	if strings.Contains(got, "k-page--book") || strings.Contains(got, "k-page--art") {
		t.Errorf("password-gate page must not use the book shell (module=art):\n%s", got)
	}
	// No chips nav, no grid, no cards, no detail body.
	if strings.Contains(got, "data-k-filter") {
		t.Errorf("password-gate page must not render the category chips nav:\n%s", got)
	}
	if strings.Contains(got, "k-grid") || strings.Contains(got, "k-lcard") {
		t.Errorf("password-gate page must not render a card grid:\n%s", got)
	}
	if strings.Contains(got, "k-detail") {
		t.Errorf("password-gate page must not render the detail shell:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/art/1">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-page__back" href="/"`) {
		t.Errorf("back link to / missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
}

// TestRenderNoPasswordForm locks the kanju-specific behaviour: unlike the
// default theme (which includes widget/vod_pwd_gate.twig), kanju's art
// password gate renders no unlock form, no password field and no POST action.
func TestRenderNoPasswordForm(t *testing.T) {
	got := render(t, DetailPwdPage{SiteName: "看剧站"})

	for _, marker := range []string{"<form", "<input", "password", "pwd_gate", "unlock"} {
		if strings.Contains(got, marker) {
			t.Errorf("kanju art detail_pwd must not render a password form (found %q):\n%s", marker, got)
		}
	}
}

// TestRenderTitleFallback locks the <title> fallback chain: an explicit Title
// is used with the site name always appended (v11 `{{ _title }} - {{ site.name
// }}`); an empty title falls back to "文章" (v11 pt_art); a missing site name
// yields the bare title.
func TestRenderTitleFallback(t *testing.T) {
	t.Run("explicit-title-with-site", func(t *testing.T) {
		got := render(t, DetailPwdPage{SiteName: "站", Title: "显式标题"})
		if !strings.Contains(got, "<title>显式标题 - 站</title>") {
			t.Errorf("explicit title with site suffix missing:\n%s", got)
		}
	})
	t.Run("empty-title-falls-back-to-articles", func(t *testing.T) {
		got := render(t, DetailPwdPage{SiteName: "站"})
		if !strings.Contains(got, "<title>文章 - 站</title>") {
			t.Errorf("empty title must fall back to 文章 in <title>:\n%s", got)
		}
		if !strings.Contains(got, `<h1 class="k-page__title">文章</h1>`) {
			t.Errorf("empty title must fall back to 文章 in <h1>:\n%s", got)
		}
	})
	t.Run("bare-title-without-site-name", func(t *testing.T) {
		got := render(t, DetailPwdPage{Title: "显式标题"})
		if !strings.Contains(got, "<title>显式标题</title>") {
			t.Errorf("bare title without site name missing:\n%s", got)
		}
	})
}

// TestRenderEmptyState asserts the page always renders the server-side
// placeholder (the v11 template has no item source), never a grid or cards, and
// that a custom empty_text overrides the default.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, DetailPwdPage{SiteName: "看剧站"})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-grid") || strings.Contains(got, "k-lcard") {
		t.Errorf("empty page must not render a grid or cards:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}

	custom := render(t, DetailPwdPage{SiteName: "看剧站", EmptyText: "本文需要密码"})
	if !strings.Contains(custom, `<div class="k-rail-empty">本文需要密码</div>`) {
		t.Errorf("custom empty text missing:\n%s", custom)
	}
}

// TestRenderLinkEscaping asserts URLs are context-escaped and unsafe schemes
// are neutralized by html/template (never emitted as executable javascript:).
func TestRenderLinkEscaping(t *testing.T) {
	got := render(t, DetailPwdPage{
		SiteName:  "看剧站",
		Canonical: "https://example.test/art/1?a=1&b=2",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/art/1?a=1&b=2"},
			{Lang: "en", Href: "/en/art/1?a=1&b=2"},
		},
	})

	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/art/1?a=1&amp;b=2">`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/art/1?a=1&amp;b=2">`) {
		t.Errorf("ampersand in alternate href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/art/1?a=1&amp;b=2">`) {
		t.Errorf("ampersand in en alternate href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
}

// TestRenderCanonicalNeutralized asserts an unsafe canonical scheme is
// neutralized by html/template's URL sanitizer.
func TestRenderCanonicalNeutralized(t *testing.T) {
	got := render(t, DetailPwdPage{SiteName: "站", Canonical: "javascript:alert(1)"})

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
	got := render(t, DetailPwdPage{SiteName: "看剧站"})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>文章 - 看剧站</title>") {
		t.Errorf("default title with site suffix missing:\n%s", got)
	}
}

// TestRenderCustomLang asserts a non-default lang drives the html attribute and
// leaves the zh-Hans title fallback intact (the model does not carry an i18n
// table; the internal page API resolves the localized page_title before
// rendering).
func TestRenderCustomLang(t *testing.T) {
	got := render(t, DetailPwdPage{SiteName: "站", Lang: "en"})

	if !strings.Contains(got, `<html lang="en">`) {
		t.Errorf("custom lang attribute missing:\n%s", got)
	}
}

// TestDetailPwdPageJSONContract locks the wire shape the internal page API must
// produce: site_name, lang, canonical, alternates and empty_text; the Go field
// names must not leak, and the shape must round-trip.
func TestDetailPwdPageJSONContract(t *testing.T) {
	p := DetailPwdPage{
		SiteName:  "看剧站",
		Title:     "文章",
		Lang:      "zh-Hans",
		Canonical: "/art/1",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/art/1"},
			{Lang: "en", Href: "/en/art/1"},
		},
		EmptyText: "暂无内容",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"site_name":"看剧站"`,
		`"title":"文章"`,
		`"lang":"zh-Hans"`,
		`"canonical":"/art/1"`,
		`"alternates":[{"lang":"zh-Hans","href":"/art/1"},{"lang":"en","href":"/en/art/1"}]`,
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

	var back DetailPwdPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestPageHelpers locks the fallback helpers.
func TestPageHelpers(t *testing.T) {
	if got := (DetailPwdPage{}).TitleOr(); got != DefaultTitle {
		t.Errorf("TitleOr empty = %q, want %q", got, DefaultTitle)
	}
	if got := (DetailPwdPage{Title: "自定义"}).TitleOr(); got != "自定义" {
		t.Errorf("TitleOr override = %q, want 自定义", got)
	}
	if got := (DetailPwdPage{}).LangOr(); got != DefaultLang {
		t.Errorf("LangOr empty = %q, want %q", got, DefaultLang)
	}
	if got := (DetailPwdPage{Lang: "en"}).LangOr(); got != "en" {
		t.Errorf("LangOr override = %q, want en", got)
	}
	if got := (DetailPwdPage{}).EmptyTextOr(); got != DefaultEmptyText {
		t.Errorf("EmptyTextOr empty = %q, want %q", got, DefaultEmptyText)
	}
	if got := (DetailPwdPage{EmptyText: "占位"}).EmptyTextOr(); got != "占位" {
		t.Errorf("EmptyTextOr override = %q, want 占位", got)
	}
	if got := (DetailPwdPage{}).DocumentTitle(); got != DefaultTitle {
		t.Errorf("DocumentTitle empty = %q, want %q", got, DefaultTitle)
	}
	if got := (DetailPwdPage{SiteName: "站"}).DocumentTitle(); got != DefaultTitle+" - 站" {
		t.Errorf("DocumentTitle with site = %q, want %q", got, DefaultTitle+" - 站")
	}
	if got := (DetailPwdPage{Title: "T", SiteName: "S"}).DocumentTitle(); got != "T - S" {
		t.Errorf("DocumentTitle = %q, want T - S", got)
	}
}

// TestRenderTemplateName locks the lookup name: ParseFS names the template by
// its base name ("detail_pwd.html"). The shared renderer must dispatch on this
// name once it learns theme dispatch.
func TestRenderTemplateName(t *testing.T) {
	if tmpl.Name() != "detail_pwd.html" {
		t.Errorf("template base name = %q, want %q", tmpl.Name(), "detail_pwd.html")
	}
	if tmpl.Lookup("detail_pwd.html") == nil {
		t.Errorf("Lookup(%q) is nil", "detail_pwd.html")
	}
}
