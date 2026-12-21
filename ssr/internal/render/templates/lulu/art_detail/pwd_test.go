package art_detail

import (
	"strings"
	"testing"
)

func renderPwd(t *testing.T, p PwdPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderPwd(&sb, p); err != nil {
		t.Fatalf("RenderPwd: %v", err)
	}
	return sb.String()
}

// TestRenderPwdNoJSFirstScreen locks the lulu art password-gate shell: a
// standalone HTML document whose title/SEO metadata, k-page back bar, heading
// and empty state are served without JavaScript. It reproduces v11's
// detail_pwd.twig stub (generic list shell + "文章" title + "暂无内容"), not a
// password form.
func TestRenderPwdNoJSFirstScreen(t *testing.T) {
	got := renderPwd(t, PwdPage{
		SiteName:    "噜噜视频",
		Description: "合成描述",
		Keywords:    "小说,连载",
		Canonical:   "https://example.test/art/1",
		Alternates: []PwdAlternate{
			{Lang: "zh-Hans", Href: "/art/1"},
			{Lang: "zh-Hant", Href: "/zh-Hant/art/1"},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("gate first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<title>文章 - 噜噜视频</title>`,
		`<meta name="description" content="合成描述">`,
		`<meta name="keywords" content="小说,连载">`,
		`<link rel="canonical" href="https://example.test/art/1">`,
		`<link rel="alternate" hreflang="zh-Hans" href="/art/1">`,
		`<link rel="alternate" hreflang="zh-Hant" href="/zh-Hant/art/1">`,
		`<h1 class="k-page__title">文章</h1>`,
		`<div class="k-rail-empty">暂无内容</div>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in gate HTML:\n%s", want, got)
		}
	}
	// v11 lulu renders a placeholder, not a password form.
	for _, bad := range []string{`type="password"`, `<input`, `<form`} {
		if strings.Contains(got, bad) {
			t.Errorf("lulu art gate must not render a password input (%q):\n%s", bad, got)
		}
	}
}

// TestRenderPwdDefaults locks the zh-Hans defaults applied on render: empty
// PageTitle/EmptyText fall back to "文章"/"暂无内容".
func TestRenderPwdDefaults(t *testing.T) {
	got := renderPwd(t, PwdPage{})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>文章</title>`) {
		t.Errorf("default title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__title">文章</h1>`) {
		t.Errorf("default heading fallback missing:\n%s", got)
	}
}

// TestRenderPwdEscapes asserts gate fields are escaped and the title falls back
// to an explicit Title when provided.
func TestRenderPwdEscapes(t *testing.T) {
	got := renderPwd(t, PwdPage{
		SiteName:  `噜噜 <视频> "站" & 详情`,
		Title:     `合成 <标题> "x" & y`,
		EmptyText: "内容 <b>加粗</b>",
	})

	if !strings.Contains(got, "合成 &lt;标题&gt; &#34;x&#34; &amp; y") {
		t.Errorf("escaped explicit title missing:\n%s", got)
	}
	if !strings.Contains(got, "内容 &lt;b&gt;加粗&lt;/b&gt;") {
		t.Errorf("escaped empty text missing:\n%s", got)
	}
}

// TestRenderPwdErrorState locks the error branch: a non-empty Error replaces
// the heading + empty state with a single role=alert notice.
func TestRenderPwdErrorState(t *testing.T) {
	got := renderPwd(t, PwdPage{Error: "门闸渲染失败，请稍后重试"})

	if !strings.Contains(got, `<div class="k-rail-empty" role="alert">门闸渲染失败，请稍后重试</div>`) {
		t.Errorf("error notice missing:\n%s", got)
	}
	if strings.Contains(got, `<h1 class="k-page__title">`) {
		t.Errorf("error branch must suppress the heading:\n%s", got)
	}
}
