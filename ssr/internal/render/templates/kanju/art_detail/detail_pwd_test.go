package art_detail

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func renderPwd(t *testing.T, p DetailPwdPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderDetailPwd(&sb, p); err != nil {
		t.Fatalf("RenderDetailPwd: %v", err)
	}
	return sb.String()
}

// TestRenderDetailPwdShell asserts the faithful kanju password-gate first
// screen: the plain k-page shell (no book/module suffix), the back bar and
// "文章" <h1>, and the empty-list placeholder — with no password form and no
// JavaScript.
func TestRenderDetailPwdShell(t *testing.T) {
	got := renderPwd(t, DetailPwdPage{SiteName: "看剧站", Title: "文章"})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page">`) {
		t.Errorf("plain k-page shell missing:\n%s", got)
	}
	if strings.Contains(got, "k-page--book") || strings.Contains(got, "k-page--art") {
		t.Errorf("password-gate page must not use the book/module shell:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">文章</span>`) {
		t.Errorf("back-bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__title">文章</h1>`) {
		t.Errorf("h1 title missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "form") || strings.Contains(got, "password") || strings.Contains(got, "k-unlock") {
		t.Errorf("kanju detail_pwd must not render a password form/gate:\n%s", got)
	}
	if !strings.Contains(got, `<title>文章 - 看剧站</title>`) {
		t.Errorf("document title missing:\n%s", got)
	}
}

// TestRenderDetailPwdMeta asserts the head metas (referrer/theme-color/
// canonical/alternates) and title fallback, plus escaping.
func TestRenderDetailPwdMeta(t *testing.T) {
	got := renderPwd(t, DetailPwdPage{
		SiteName:  "看剧站",
		Title:     `文章 <危险> & "详情"`,
		Canonical: "https://example.test/art/1.html?a=1&b=2",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/art/1.html"},
			{Lang: "en", Href: "/en/art/1.html"},
		},
	})

	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/art/1.html?a=1&amp;b=2"`) {
		t.Errorf("canonical (amp escaped) missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/art/1.html">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
	// Title is escaped contextually in <title>/<h1>/bar.
	const escaped = "文章 &lt;危险&gt; &amp; &#34;详情&#34;"
	if !strings.Contains(got, "<title>"+escaped+" - 看剧站</title>") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if strings.Contains(got, "<危险>") {
		t.Errorf("raw title markup not escaped:\n%s", got)
	}
}

// TestRenderDetailPwdDefaults asserts the title/lang/empty-text fallbacks and
// the custom empty-text override.
func TestRenderDetailPwdDefaults(t *testing.T) {
	got := renderPwd(t, DetailPwdPage{})
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__title">文章</h1>`) {
		t.Errorf("default title fallback missing:\n%s", got)
	}

	custom := renderPwd(t, DetailPwdPage{EmptyText: "该文章已设置访问密码"})
	if !strings.Contains(custom, `<div class="k-rail-empty">该文章已设置访问密码</div>`) {
		t.Errorf("custom empty text missing:\n%s", custom)
	}
}

// TestDetailPwdPageJSONContract locks the wire shape (site_name/title/lang/
// canonical/alternates/empty_text) and the omitempty round-trip.
func TestDetailPwdPageJSONContract(t *testing.T) {
	p := DetailPwdPage{
		SiteName:  "看剧站",
		Title:     "文章",
		Lang:      "zh-Hans",
		Canonical: "/art/1.html",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/art/1.html"},
			{Lang: "en", Href: "/en/art/1.html"},
		},
		EmptyText: "该文章已设置访问密码",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"site_name"`, `"title"`, `"lang"`, `"canonical"`, `"empty_text"`,
		`"alternates":[{"lang":"zh-Hans","href":"/art/1.html"},{"lang":"en","href":"/en/art/1.html"}]`,
	} {
		if !strings.Contains(string(b), key) {
			t.Errorf("wire key %s missing from JSON:\n%s", key, b)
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

// TestDetailPwdPageTemplateName locks the lookup name ("detail_pwd.html").
func TestDetailPwdPageTemplateName(t *testing.T) {
	if detailPwdTmpl.Name() != "detail_pwd.html" {
		t.Errorf("template base name = %q, want %q", detailPwdTmpl.Name(), "detail_pwd.html")
	}
	if detailPwdTmpl.Lookup("detail_pwd.html") == nil {
		t.Errorf("Lookup(%q) is nil", "detail_pwd.html")
	}
}
