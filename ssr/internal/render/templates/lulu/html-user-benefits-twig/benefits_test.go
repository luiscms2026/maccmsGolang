package userbenefits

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

// TestRenderNoJSFirstScreen asserts the lulu member-benefits first screen is a
// standalone HTML document whose title, bar and empty rail are served
// server-side, without any <script> dependency, and with no canonical link
// (G08: member pages never emit page.canonical).
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "canonical") {
		t.Errorf("member page emitted a canonical reference (G08):\n%s", got)
	}

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>会员权益 - 噜噜视频</title>`) {
		t.Errorf("resolved document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">会员权益</span>`) {
		t.Errorf("bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">这里会显示你的会员权益</div>`) {
		t.Errorf("empty rail missing:\n%s", got)
	}
}

// TestRenderShellShape locks the v11 member.twig fragment shape: a bare
// k-page__bar with the title only — no k-page__back link and no k-page__title
// <h1> (unlike _generic/list.twig used by the sibling gate slices).
func TestRenderShellShape(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `<div class="k-page">`) {
		t.Errorf("k-page shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<header class="k-page__bar">`) {
		t.Errorf("k-page__bar missing:\n%s", got)
	}
	if strings.Contains(got, `k-page__back`) {
		t.Errorf("member shell must not render a back link:\n%s", got)
	}
	if strings.Contains(got, `k-page__title`) {
		t.Errorf("member shell must not render a k-page__title <h1>:\n%s", got)
	}
}

// TestRenderNoMemberData is the v11-fidelity counter-example: the lulu
// benefits.twig ignores the injected `user` summary and renders no member data
// or benefit copy — it falls through to the generic member empty rail (B02 按
// v11 现状复现). The renderer must not emit a VIP hero, quick cards or benefit
// sections (those exist only in the default theme).
func TestRenderNoMemberData(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	for _, absent := range []string{
		"PLUS", "VIP", "专属权益", "有效期", "金币充值", "每日签到", "分享推广",
		"观影特权", "播放体验", "功能权益", "去开通",
	} {
		if strings.Contains(got, absent) {
			t.Errorf("lulu benefits page must not render %q (v11 empty rail):\n%s", absent, got)
		}
	}
}

// TestRenderExplicitTitle asserts an explicit Title wins over the composed
// fallback.
func TestRenderExplicitTitle(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Title: "自定义SEO标题"})
	if !strings.Contains(got, "<title>自定义SEO标题</title>") {
		t.Errorf("explicit title must win over the fallback:\n%s", got)
	}
}

// TestRenderDescriptionOmittedWhenEmpty asserts the description meta is absent
// when the field is empty, matching the v11 member-page SEO shape.
func TestRenderDescriptionOmittedWhenEmpty(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})
	if strings.Contains(got, `name="description"`) {
		t.Errorf("description meta must be absent when empty:\n%s", got)
	}
}

// TestRenderDescriptionPresent asserts the optional SEO description renders.
func TestRenderDescriptionPresent(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Description: "会员权益说明"})
	if !strings.Contains(got, `<meta name="description" content="会员权益说明">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
}

// TestRenderEmptyTextOverride locks the custom empty text winning over the
// default.
func TestRenderEmptyTextOverride(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", EmptyText: "暂无权益内容"})

	if !strings.Contains(got, "暂无权益内容") {
		t.Errorf("custom empty text missing:\n%s", got)
	}
	if strings.Contains(got, "这里会显示你的会员权益") {
		t.Errorf("default empty text must not leak when overridden:\n%s", got)
	}
}

// TestRenderLangFallback locks the <html lang> default: an empty Lang renders
// "zh-Hans"; an explicit lang wins.
func TestRenderLangFallback(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}

	en := render(t, Page{SiteName: "Lulu", Lang: "en", PageTitle: "Member benefits"})
	if !strings.Contains(en, `<html lang="en">`) {
		t.Errorf("explicit lang missing:\n%s", en)
	}
	if !strings.Contains(en, `<span class="k-page__bar-title">Member benefits</span>`) {
		t.Errorf("explicit page title missing:\n%s", en)
	}
}

// TestRenderEscapesContent asserts the site name, page title and empty text are
// escaped contextually (XSS) — a title/site-name carrying angle brackets,
// quotes or ampersands must never emit raw markup or an inline script.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜<script>alert(1)</script>视频",
		PageTitle: `<img src=x onerror=alert(1)>`,
		EmptyText: `权益 <b>说明</b> & "详情"`,
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("site name with <script> must be escaped, not emitted:\n%s", got)
	}
	if strings.Contains(got, "<img") {
		t.Errorf("page title with <img> must be escaped, not emitted:\n%s", got)
	}
	if strings.Contains(got, "<b>说明</b>") {
		t.Errorf("empty text markup was not escaped:\n%s", got)
	}

	if !strings.Contains(got, "噜噜&lt;script&gt;alert(1)&lt;/script&gt;视频") {
		t.Errorf("escaped site name missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `&lt;img src=x onerror=alert(1)&gt;`) {
		t.Errorf("escaped page title missing from the bar title:\n%s", got)
	}
	if !strings.Contains(got, "权益 &lt;b&gt;说明&lt;/b&gt; &amp; &#34;详情&#34;") {
		t.Errorf("escaped empty text missing:\n%s", got)
	}
}

// TestDocumentTitle locks the <title> composition rule (v11 member.twig title
// block: "{_title} - {_doc_site}").
func TestDocumentTitle(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"explicit-title", Page{Title: "自定义标题", PageTitle: "会员权益", SiteName: "噜噜视频"}, "自定义标题"},
		{"composed", Page{PageTitle: "会员权益", SiteName: "噜噜视频"}, "会员权益 - 噜噜视频"},
		{"default-page-title", Page{SiteName: "噜噜视频"}, "会员权益 - 噜噜视频"},
		{"no-site-name", Page{PageTitle: "会员权益"}, "会员权益"},
		{"empty", Page{}, "会员权益"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocumentTitle(); got != c.want {
				t.Errorf("DocumentTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestEmptyTextOr locks the empty-rail default (v11 "这里会显示你的" ~ _title).
func TestEmptyTextOr(t *testing.T) {
	if got, want := (Page{PageTitle: "会员权益"}).EmptyTextOr(), "这里会显示你的会员权益"; got != want {
		t.Errorf("EmptyTextOr() = %q, want %q", got, want)
	}
	if got, want := (Page{EmptyText: "暂无"}).EmptyTextOr(), "暂无"; got != want {
		t.Errorf("EmptyTextOr() override = %q, want %q", got, want)
	}
	if got, want := (Page{}).EmptyTextOr(), "这里会显示你的会员权益"; got != want {
		t.Errorf("EmptyTextOr() empty = %q, want %q", got, want)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu member-benefits page: exact field names, and that it round-trips
// losslessly. A minimal model must marshal to {} (all fields omitempty).
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:    "噜噜视频",
		Title:       "会员权益 - 噜噜视频",
		Description: "示例描述",
		Lang:        "zh-Hans",
		PageTitle:   "会员权益",
		EmptyText:   "这里会显示你的会员权益",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"噜噜视频","title":"会员权益 - 噜噜视频","description":"示例描述","lang":"zh-Hans","page_title":"会员权益","empty_text":"这里会显示你的会员权益"}`
	if string(b) != want {
		t.Errorf("Page marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}

	min, err := json.Marshal(Page{})
	if err != nil {
		t.Fatalf("marshal minimal: %v", err)
	}
	if string(min) != `{}` {
		t.Errorf("minimal Page = %s, want {}", min)
	}
}

// TestTemplateName locks the lookup name: ParseFS names the template by its
// base name, the name the shared renderer must dispatch to once the embed glob
// includes templates/lulu/html-user-benefits-twig/*.
func TestTemplateName(t *testing.T) {
	if benefitsTmpl.Lookup("benefits.html") == nil {
		t.Errorf("Lookup(benefits.html) is nil")
	}
}
