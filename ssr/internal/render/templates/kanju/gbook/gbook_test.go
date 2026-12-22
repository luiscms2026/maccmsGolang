package gbook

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

// TestRenderNoJSFirstScreen asserts the kanju guestbook first screen is a
// standalone document with the compose form and the server-rendered list, and
// no <script> dependency.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Title:    `合成 <留言> "标题" & 详情`,
		Gbook:    Config{Login: true, Verify: true, ContentMaxLen: 120},
		Rid:      3,
		Items: []Item{
			{ID: 1, UserID: 5, UserName: "会员A", Content: "这是一条 &lt;b&gt;留言&lt;/b&gt;", CreatedAt: "2026-12-22 10:00:00"},
			{ID: 2, UserName: "游客B", Content: "游客留言 &amp; 更多", Reply: "管理员回复 &lt;i&gt;正文&lt;/i&gt;", CreatedAt: "2026-12-22 09:00:00"},
		},
		Total: 2,
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-formcard__title">合成 &lt;留言&gt; &#34;标题&#34; &amp; 详情</h1>`) {
		t.Errorf("escaped title missing from form header:\n%s", got)
	}
	if strings.Contains(got, "<留言>") {
		t.Errorf("raw title markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<textarea class="gbook_content" name="gbook_content" rows="4" maxlength="120" placeholder="写下你的留言…" required>`) {
		t.Errorf("compose textarea with maxlength missing:\n%s", got)
	}
	if !strings.Contains(got, `data-max-len="120"`) {
		t.Errorf("data-max-len hook missing:\n%s", got)
	}
	if !strings.Contains(got, `data-need-login="1"`) {
		t.Errorf("data-need-login hook missing:\n%s", got)
	}
	if !strings.Contains(got, `data-verify="1"`) {
		t.Errorf("data-verify hook missing:\n%s", got)
	}
	if !strings.Contains(got, `data-rid="3"`) {
		t.Errorf("data-rid hook missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-gbook__captcha">`) {
		t.Errorf("captcha block missing when verify=true:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" class="k-btn k-btn--primary gbook_submit" data-k-gbook-submit>提交留言</button>`) {
		t.Errorf("submit button missing:\n%s", got)
	}
	// Content/reply are already entity-escaped and emitted raw (v11 |raw).
	if !strings.Contains(got, `<p class="k-gbook__item-body">这是一条 &lt;b&gt;留言&lt;/b&gt;</p>`) {
		t.Errorf("escaped content body missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong>管理员回复</strong>`) {
		t.Errorf("admin reply heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<p>管理员回复 &lt;i&gt;正文&lt;/i&gt;</p>`) {
		t.Errorf("escaped admin reply missing:\n%s", got)
	}
	if !strings.Contains(got, `共 2`) {
		t.Errorf("total count missing:\n%s", got)
	}
}

// TestRenderNoCaptchaWhenVerifyOff asserts the captcha block is absent when
// verify=false and content_max_len falls back to 200.
func TestRenderNoCaptchaWhenVerifyOff(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站", Gbook: Config{}})

	if strings.Contains(got, "k-gbook__captcha") {
		t.Errorf("captcha block must be absent when verify=false:\n%s", got)
	}
	if !strings.Contains(got, `maxlength="200"`) {
		t.Errorf("content_max_len must fall back to 200:\n%s", got)
	}
	if !strings.Contains(got, `data-verify="0"`) {
		t.Errorf("data-verify must be 0 when verify=false:\n%s", got)
	}
}

// TestRenderEmptyState asserts an empty list renders the server-side empty
// placeholder, still with the compose form present.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if !strings.Contains(got, `<div class="k-rail-empty">还没有人留言</div>`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-gbook__list") {
		t.Errorf("message list must be absent when empty:\n%s", got)
	}
	if !strings.Contains(got, "gbook_form") {
		t.Errorf("compose form must still render in the empty state:\n%s", got)
	}
}

// TestRenderErrorState asserts the error state suppresses the form/list and
// escapes the message.
func TestRenderErrorState(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站", Error: `留言板已关闭 <b>详情</b>`})

	if !strings.Contains(got, `<div class="k-rail-error" role="alert">`) {
		t.Errorf("error alert missing:\n%s", got)
	}
	if !strings.Contains(got, `留言板已关闭 &lt;b&gt;详情&lt;/b&gt;`) {
		t.Errorf("escaped error message missing:\n%s", got)
	}
	if strings.Contains(got, "gbook_form") || strings.Contains(got, "k-gbook__list") {
		t.Errorf("form/list must be suppressed in error state:\n%s", got)
	}
}

// TestRenderHeadMetas asserts the referrer/theme-color/keywords/description/
// canonical/alternates/robots head metas.
func TestRenderHeadMetas(t *testing.T) {
	got := render(t, Page{
		SiteName:    "看剧站",
		Keywords:    "留言,反馈",
		Description: "看剧站留言本",
		Canonical:   "https://example.test/gbook?rid=1",
		Robots:      "index,follow",
		Alternates:  []Alternate{{Lang: "en", Href: "/en/gbook"}},
	})

	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="留言,反馈">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="看剧站留言本">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/gbook?rid=1">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/gbook">`) {
		t.Errorf("alternate link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
}

// TestPageJSONContract locks the wire shape and round-trip.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName: "看剧站",
		Title:    "留言本",
		Gbook:    Config{Login: true, Verify: true, ContentMaxLen: 120},
		Rid:      2,
		Items: []Item{
			{ID: 1, UserID: 5, UserName: "会员A", Content: "内容", Reply: "回复", CreatedAt: "2026-12-22"},
		},
		Total: 1,
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"site_name"`, `"title"`, `"gbook"`, `"login"`, `"verify"`,
		`"content_max_len"`, `"rid"`, `"id"`, `"user_id"`, `"user_name"`,
		`"content"`, `"reply"`, `"created_at"`, `"total"`,
	} {
		if !strings.Contains(string(b), key) {
			t.Errorf("wire key %s missing from JSON:\n%s", key, b)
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

// TestConfigMaxLenFallback locks the content_max_len default (200).
func TestConfigMaxLenFallback(t *testing.T) {
	if got := (Config{}).MaxLen(); got != 200 {
		t.Errorf("MaxLen() = %d, want 200", got)
	}
	if got := (Config{ContentMaxLen: 80}).MaxLen(); got != 80 {
		t.Errorf("MaxLen() = %d, want 80", got)
	}
}
