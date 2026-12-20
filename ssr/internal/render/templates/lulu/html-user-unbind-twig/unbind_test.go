package userunbind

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

// fullPage returns a populated unbind page for positive-path assertions.
func fullPage() Page {
	return Page{
		SiteName:    "噜噜视频",
		PageTitle:   "解除绑定",
		Description: "合成站点描述",
		Keywords:    "视频,电影",
		Lang:        "zh-Hans",
	}
}

// TestRenderNoJSFirstScreen asserts the unbind page is a standalone, JS-free
// first screen: title bar with no back button and the member.twig empty state.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">解除绑定</span>`) {
		t.Errorf("title-bar text missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">这里会显示你的解除绑定</div>`) {
		t.Errorf("member.twig empty state missing:\n%s", got)
	}
	// member.twig renders no back button (unlike _generic/detail.twig / list.twig).
	if strings.Contains(got, "k-page__back") {
		t.Errorf("member.twig title bar must not render a back button:\n%s", got)
	}
}

// TestRenderMetadata asserts the document title and the site-level SEO meta
// (v11 seo_meta.twig fallback to site_config for a member page).
func TestRenderMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "<title>解除绑定 - 噜噜视频</title>") {
		t.Errorf("document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="视频,电影">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成站点描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang missing:\n%s", got)
	}
}

// TestRenderNoCanonicalRobotsAlternates asserts the structural member-page
// guarantees (08-member.md E + G08): no canonical, robots, hreflang or social
// meta is ever emitted.
func TestRenderNoCanonicalRobotsAlternates(t *testing.T) {
	got := render(t, fullPage())

	for _, banned := range []string{
		"canonical", "robots", "alternate", "og:", "twitter:",
	} {
		if strings.Contains(got, banned) {
			t.Errorf("member page must not emit %q:\n%s", banned, got)
		}
	}
}

// TestRenderOmitEmptySiteMeta asserts empty Description/Keywords omit the tags.
func TestRenderOmitEmptySiteMeta(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if strings.Contains(got, "description") || strings.Contains(got, "keywords") {
		t.Errorf("empty site-level SEO must not emit meta description/keywords:\n%s", got)
	}
}

// TestRenderEmptyState asserts the fully-empty model still renders a standalone
// title, bar title and the default empty-state text.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, "<title>解除绑定</title>") {
		t.Errorf("empty title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">解除绑定</span>`) {
		t.Errorf("empty bar-title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">这里会显示你的解除绑定</div>`) {
		t.Errorf("empty state missing for empty model:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("empty lang must default to zh-Hans:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderEscapesText asserts every text field is contextually escaped by
// html/template (v11 auto-escape; there is no |raw surface on this page).
func TestRenderEscapesText(t *testing.T) {
	const evil = `合成 <站点> "名" & 视频`
	got := render(t, Page{
		SiteName:    evil,
		PageTitle:   `解除 <绑定> "账号"`,
		Description: `描 <b>述</b> & "引号"`,
		Keywords:    `关,<键>,A&B`,
	})

	if strings.Contains(got, "<站点>") {
		t.Errorf("site name markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, `<span class="k-page__bar-title">解除 <绑定>`) {
		t.Errorf("page title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "解除 &lt;绑定&gt; &#34;账号&#34;") {
		t.Errorf("escaped page title missing:\n%s", got)
	}
	if strings.Contains(got, "<b>述</b>") {
		t.Errorf("description markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "描 &lt;b&gt;述&lt;/b&gt; &amp; &#34;引号&#34;") {
		t.Errorf("escaped description missing:\n%s", got)
	}
	if strings.Contains(got, "<键>") {
		t.Errorf("keywords markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "A&amp;B") {
		t.Errorf("ampersand in keywords not escaped:\n%s", got)
	}
	// The empty-state text is derived from the (escaped) bar title.
	if strings.Contains(got, "这里会显示你的解除 <绑定>") {
		t.Errorf("empty-state text must not contain raw markup:\n%s", got)
	}
}

// TestRenderLangAttrDefaults asserts Lang falls back to zh-Hans and is emitted
// as an attribute value.
func TestRenderLangAttrDefaults(t *testing.T) {
	if got := (Page{}).LangAttr(); got != "zh-Hans" {
		t.Errorf("LangAttr() = %q, want zh-Hans", got)
	}
	if got := (Page{Lang: "zh-Hant"}).LangAttr(); got != "zh-Hant" {
		t.Errorf("LangAttr() = %q, want zh-Hant", got)
	}
	got := render(t, Page{Lang: "zh-Hant"})
	if !strings.Contains(got, `<html lang="zh-Hant">`) {
		t.Errorf("explicit lang not rendered:\n%s", got)
	}
}

func TestBarTitleDocTitleEmptyText(t *testing.T) {
	if got := (Page{}).BarTitle(); got != "解除绑定" {
		t.Errorf("BarTitle() = %q, want 解除绑定", got)
	}
	if got := (Page{PageTitle: "自定义"}).BarTitle(); got != "自定义" {
		t.Errorf("BarTitle() explicit = %q, want 自定义", got)
	}

	if got := (Page{SiteName: "噜噜视频"}).DocTitle(); got != "解除绑定 - 噜噜视频" {
		t.Errorf("DocTitle() = %q, want 解除绑定 - 噜噜视频", got)
	}
	if got := (Page{}).DocTitle(); got != "解除绑定" {
		t.Errorf("DocTitle() no-site = %q, want 解除绑定", got)
	}
	if got := (Page{PageTitle: "自定义", SiteName: "噜噜视频"}).DocTitle(); got != "自定义 - 噜噜视频" {
		t.Errorf("DocTitle() explicit = %q, want 自定义 - 噜噜视频", got)
	}

	if got := (Page{}).EmptyText(); got != "这里会显示你的解除绑定" {
		t.Errorf("EmptyText() = %q, want 这里会显示你的解除绑定", got)
	}
	if got := (Page{PageTitle: "自定义"}).EmptyText(); got != "这里会显示你的自定义" {
		t.Errorf("EmptyText() explicit = %q, want 这里会显示你的自定义", got)
	}
}

func TestPageJSONContract(t *testing.T) {
	p := fullPage()

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"page_title":"解除绑定"`,
		`"description":"合成站点描述"`,
		`"keywords":"视频,电影"`,
		`"lang":"zh-Hans"`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n got: %s", want, b)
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

func TestPageJSONOmittedWhenEmpty(t *testing.T) {
	p := Page{}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got := string(b)
	if got != "{}" {
		t.Errorf("unset fields must all be omitted, got: %s", got)
	}
}
