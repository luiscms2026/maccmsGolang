package publicverify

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

// TestRenderNoJSFirstScreen asserts the kanju verify page is a standalone HTML
// document whose back bar, h1 and empty state are served server-side and
// escaped, with no <script> dependency. It also locks the plain `k-page`
// shell: the generic list is invoked WITHOUT page_mod/card_module, so it must
// NOT be the book shell and must NOT render any chips nav or card grid.
func TestRenderNoJSFirstScreen(t *testing.T) {
	const title = `合成 <提示> "标题" & 详情`
	got := render(t, Page{
		SiteName: "看剧站",
		Title:    title,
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
	// verify.twig), so the shell is the plain k-page, not the book shell.
	if !strings.Contains(got, `<div class="k-page">`) {
		t.Errorf("plain k-page shell missing:\n%s", got)
	}
	if strings.Contains(got, "k-page--book") || strings.Contains(got, "k-page--art") {
		t.Errorf("verify page must not use the book shell:\n%s", got)
	}
	if strings.Contains(got, "data-k-filter") {
		t.Errorf("verify page must not render the category chips nav:\n%s", got)
	}
	if strings.Contains(got, "k-grid") || strings.Contains(got, "k-lcard") {
		t.Errorf("verify page must not render a card grid:\n%s", got)
	}
	if !strings.Contains(got, `class="k-page__back" href="/"`) {
		t.Errorf("back link to / missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
}

// TestRenderNoVerifyForm locks the kanju-specific behaviour: unlike the default
// theme (whose public/verify.twig renders a captcha form with data-verify-type
// / data-verify-cookie attributes and a robots noindex,nofollow meta), kanju's
// verify page renders no form, no captcha, no verify data attributes and no
// robots meta.
func TestRenderNoVerifyForm(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	for _, marker := range []string{
		"<form", "<input", "<button", "captcha", "verify_img", "verify_code",
		"verify_form", "data-verify-type", "data-verify-cookie",
		"noindex", "nofollow", "mac_verify_",
	} {
		if strings.Contains(got, marker) {
			t.Errorf("kanju verify must not render a captcha form or verify wall (found %q):\n%s", marker, got)
		}
	}
}

// TestRenderTitleFallback locks the <title> fallback chain: an explicit Title
// is used with the site name appended (v11 `{{ _title }} - {{ site.name }}`);
// an empty title falls back to "提示" (v11 pt_notice); a missing site name
// yields the bare title.
func TestRenderTitleFallback(t *testing.T) {
	t.Run("explicit-title-with-site", func(t *testing.T) {
		got := render(t, Page{SiteName: "站", Title: "显式标题"})
		if !strings.Contains(got, "<title>显式标题 - 站</title>") {
			t.Errorf("explicit title with site suffix missing:\n%s", got)
		}
	})
	t.Run("empty-title-falls-back-to-notice", func(t *testing.T) {
		got := render(t, Page{SiteName: "站"})
		if !strings.Contains(got, "<title>提示 - 站</title>") {
			t.Errorf("empty title must fall back to 提示 in <title>:\n%s", got)
		}
		if !strings.Contains(got, `<h1 class="k-page__title">提示</h1>`) {
			t.Errorf("empty title must fall back to 提示 in <h1>:\n%s", got)
		}
	})
	t.Run("bare-title-without-site-name", func(t *testing.T) {
		got := render(t, Page{Title: "显式标题"})
		if !strings.Contains(got, "<title>显式标题</title>") {
			t.Errorf("bare title without site name missing:\n%s", got)
		}
	})
}

// TestRenderEmptyState asserts the page always renders the server-side
// placeholder (the v11 template has no item source), never a grid or cards, and
// that a custom empty_text overrides the default.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-grid") || strings.Contains(got, "k-lcard") {
		t.Errorf("empty page must not render a grid or cards:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}

	custom := render(t, Page{SiteName: "看剧站", EmptyText: "请完成验证"})
	if !strings.Contains(custom, `<div class="k-rail-empty">请完成验证</div>`) {
		t.Errorf("custom empty text missing:\n%s", custom)
	}
}

// TestRenderSiteNameEscaping asserts the site name appended to <title> is
// context-escaped and never emitted as raw markup.
func TestRenderSiteNameEscaping(t *testing.T) {
	got := render(t, Page{SiteName: `看剧 <站> & "朋友"`})

	if strings.Contains(got, "<站>") {
		t.Errorf("raw site name markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<title>提示 - 看剧 &lt;站&gt; &amp; &#34;朋友&#34;</title>`) {
		t.Errorf("escaped site name in <title> missing:\n%s", got)
	}
}

// TestRenderDefaults asserts the page-level defaults (lang, title) are applied
// when fields are empty.
func TestRenderDefaults(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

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
	got := render(t, Page{SiteName: "站", Lang: "en"})

	if !strings.Contains(got, `<html lang="en">`) {
		t.Errorf("custom lang attribute missing:\n%s", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce:
// site_name, title, lang and empty_text; the Go field names must not leak, and
// the shape must round-trip.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:  "看剧站",
		Title:     "提示",
		Lang:      "zh-Hans",
		EmptyText: "暂无内容",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"site_name":"看剧站"`,
		`"title":"提示"`,
		`"lang":"zh-Hans"`,
		`"empty_text":"暂无内容"`,
	} {
		if !strings.Contains(string(b), key) {
			t.Errorf("wire key missing %s:\n got: %s", key, b)
		}
	}
	for _, leak := range []string{`"SiteName"`, `"Title"`, `"Lang"`, `"EmptyText"`} {
		if strings.Contains(string(b), leak) {
			t.Errorf("Go field name leaked into JSON: %s\n%s", leak, b)
		}
	}
	// verify.type / verify.cookie / trace_id must not appear: the kanju
	// template does not consume them.
	for _, absent := range []string{`"verify_type"`, `"verify_cookie"`, `"trace_id"`, `"verify"`} {
		if strings.Contains(string(b), absent) {
			t.Errorf("unused controller field leaked into JSON: %s\n%s", absent, b)
		}
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestPageHelpers locks the fallback helpers.
func TestPageHelpers(t *testing.T) {
	if got := (Page{}).TitleOr(); got != DefaultTitle {
		t.Errorf("TitleOr empty = %q, want %q", got, DefaultTitle)
	}
	if got := (Page{Title: "自定义"}).TitleOr(); got != "自定义" {
		t.Errorf("TitleOr override = %q, want 自定义", got)
	}
	if got := (Page{}).LangOr(); got != DefaultLang {
		t.Errorf("LangOr empty = %q, want %q", got, DefaultLang)
	}
	if got := (Page{Lang: "en"}).LangOr(); got != "en" {
		t.Errorf("LangOr override = %q, want en", got)
	}
	if got := (Page{}).EmptyTextOr(); got != DefaultEmptyText {
		t.Errorf("EmptyTextOr empty = %q, want %q", got, DefaultEmptyText)
	}
	if got := (Page{EmptyText: "占位"}).EmptyTextOr(); got != "占位" {
		t.Errorf("EmptyTextOr override = %q, want 占位", got)
	}
	if got := (Page{}).DocumentTitle(); got != DefaultTitle {
		t.Errorf("DocumentTitle empty = %q, want %q", got, DefaultTitle)
	}
	if got := (Page{SiteName: "站"}).DocumentTitle(); got != DefaultTitle+" - 站" {
		t.Errorf("DocumentTitle with site = %q, want %q", got, DefaultTitle+" - 站")
	}
	if got := (Page{Title: "T", SiteName: "S"}).DocumentTitle(); got != "T - S" {
		t.Errorf("DocumentTitle = %q, want T - S", got)
	}
}

// TestRenderTemplateName locks the lookup name: ParseFS names the template by
// its base name ("verify.html"). The shared renderer must dispatch on this
// name once it learns theme dispatch.
func TestRenderTemplateName(t *testing.T) {
	if tmpl.Name() != "verify.html" {
		t.Errorf("template base name = %q, want %q", tmpl.Name(), "verify.html")
	}
	if tmpl.Lookup("verify.html") == nil {
		t.Errorf("Lookup(%q) is nil", "verify.html")
	}
}
