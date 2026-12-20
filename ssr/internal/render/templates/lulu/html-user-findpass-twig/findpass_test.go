package findpass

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

// TestRenderNoJSFirstScreen asserts the lulu find-password page is a standalone
// HTML document whose title, SEO metadata, auth-gate panel and form are served
// server-side, without any <script> dependency.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Description: "合成描述",
		Keywords:    "会员,找回密码",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>找回密码 - 噜噜视频</title>") {
		t.Errorf("resolved document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="会员,找回密码">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	// The close link and panel heading render server-side.
	if !strings.Contains(got, `<h1 class="k-auth-panel__title" id="k-findpass-t">找回密码</h1>`) {
		t.Errorf("panel heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-auth-panel__x" href="/" aria-label="关闭">`) {
		t.Errorf("close link missing:\n%s", got)
	}
}

// TestRenderNoCanonical locks G08: the find-password member page must never
// emit a canonical link (member pages are outside url_rule).
func TestRenderNoCanonical(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})
	if strings.Contains(got, "canonical") {
		t.Errorf("member page emitted a canonical reference:\n%s", got)
	}
}

// TestRenderFormShape locks the v11 form shape: action="/user/findpass" (the
// legacy POST fallback, excluded as 旧入口 in the Go SSR), method="post", the
// data-k-findpass-form progressive-enhancement hook, and the five v11 field
// names — user_name/user_question/user_answer/user_pwd/user_pwd2 — with their
// required/minlength/autocomplete attributes.
func TestRenderFormShape(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	for _, want := range []string{
		`<form class="k-login" method="post" action="/user/findpass" data-k-findpass-form>`,
		`<input class="k-login__input" type="text" name="user_name" autocomplete="username" placeholder="登录账号" aria-label="登录账号" required>`,
		`<input class="k-login__input" type="text" name="user_question" placeholder="密保问题" aria-label="密保问题">`,
		`<input class="k-login__input" type="text" name="user_answer" placeholder="密保答案" aria-label="密保答案">`,
		`<input class="k-login__input" type="password" name="user_pwd" minlength="8" autocomplete="new-password" placeholder="新密码，至少 8 位" aria-label="新密码，至少 8 位" required>`,
		`<input class="k-login__input" type="password" name="user_pwd2" minlength="8" autocomplete="new-password" placeholder="确认新密码" aria-label="确认新密码" required>`,
		`<p class="k-login__err" data-k-findpass-err hidden></p>`,
		`<button type="submit" class="k-btn k-btn--primary k-login__submit">立即找回</button>`,
		`<button type="button" class="k-btn k-btn--ghost k-auth-panel__alt" data-k-login>返回登录</button>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("form shape %q missing:\n%s", want, got)
		}
	}
}

// TestRenderAuthGateAttrs locks the v11 auth-gate markers: both the <body>
// (body_attrs block) and the k-auth-gate panel carry data-k-auth-gate="findpass",
// and the panel has role="dialog" aria-labelledby="k-findpass-t".
func TestRenderAuthGateAttrs(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `<body data-boost data-k-auth-gate="findpass">`) {
		t.Errorf("body auth-gate attrs missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-auth-gate k-auth-gate--panel" data-k-auth-gate="findpass">`) {
		t.Errorf("panel auth-gate attrs missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-auth-panel" role="dialog" aria-labelledby="k-findpass-t">`) {
		t.Errorf("panel role/labelledby missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-auth-panel__desc">填写账号与密保信息以重置密码。</p>`) {
		t.Errorf("panel description missing:\n%s", got)
	}
}

// TestRenderCloseIcon locks the v11 close icon (widget/icon.twig with
// {name: 'close', size: 18}): an 18px inline SVG with the two close paths.
func TestRenderCloseIcon(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `<svg xmlns="http://www.w3.org/2000/svg" width="18" height="18"`) {
		t.Errorf("close icon (18px) missing:\n%s", got)
	}
	if !strings.Contains(got, `<path d="M18 6 6 18"/>`) {
		t.Errorf("close icon first path missing:\n%s", got)
	}
	if !strings.Contains(got, `<path d="m6 6 12 12"/>`) {
		t.Errorf("close icon second path missing:\n%s", got)
	}
}

// TestRenderNoCaptchaField is the v11-fidelity counter-example: the lulu
// findpass.twig renders no graphic-captcha row (the captcha is injected by the
// data-k-findpass-form JS, and the JSON endpoint requires captcha_id/
// captcha_code). The first screen must therefore contain no captcha input and
// no hidden captcha_id/captcha_code field.
func TestRenderNoCaptchaField(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	for _, absent := range []string{
		"captcha",
		"captcha_id",
		"captcha_code",
		`type="hidden"`,
	} {
		if strings.Contains(got, absent) {
			t.Errorf("lulu findpass first screen must not render %q:\n%s", absent, got)
		}
	}
}

// TestRenderEscapesContent asserts the site name, explicit title, description
// and keywords are escaped contextually (XSS) — a value carrying angle brackets
// or ampersands must never emit raw markup or an inline script.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName:    `噜噜 <b>视频</b> & "伙伴"`,
		Title:       `合成 <title> "标题" & 详情`,
		Description: `描述 & "值"`,
		Keywords:    `会员, <script>alert(1)</script>`,
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("content injected a script tag:\n%s", got)
	}
	if strings.Contains(got, "<b>视频</b>") {
		t.Errorf("embedded markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "合成 &lt;title&gt; &#34;标题&#34; &amp; 详情") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if !strings.Contains(got, `content="描述 &amp; &#34;值&#34;"`) {
		t.Errorf("escaped description missing:\n%s", got)
	}
	if !strings.Contains(got, `content="会员, &lt;script&gt;alert(1)&lt;/script&gt;"`) {
		t.Errorf("escaped keywords missing:\n%s", got)
	}
}

// TestRenderMetadataOmitted locks the v11 lulu member-page metadata shape: with
// no description/keywords the corresponding tags are absent, and no robots/
// canonical/alternate tags are ever emitted.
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
			t.Errorf("%s must be absent when empty:\n%s", absent, got)
		}
	}
	if !strings.Contains(got, "<title>找回密码 - 噜噜视频</title>") {
		t.Errorf("composed title missing:\n%s", got)
	}
}

// TestRenderLangFallback locks the <html lang> default: an empty Lang renders
// "zh-Hans"; an explicit Lang wins.
func TestRenderLangFallback(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}

	en := render(t, Page{SiteName: "Lulu", Lang: "en"})
	if !strings.Contains(en, `<html lang="en">`) {
		t.Errorf("explicit lang missing:\n%s", en)
	}
}

// TestDocTitle locks the <title> composition rule (v11 findpass.twig title
// block: "{findpass_title} - {_doc_site}").
func TestDocTitle(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"explicit-title", Page{Title: "自定义标题", SiteName: "噜噜视频"}, "自定义标题"},
		{"composed", Page{SiteName: "噜噜视频"}, "找回密码 - 噜噜视频"},
		{"no-site-name", Page{}, "找回密码"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocTitle(); got != c.want {
				t.Errorf("DocTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu find-password page: field names, and that it round-trips
// losslessly. A minimal model must marshal to {} (all fields omitempty).
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:    "噜噜视频",
		Title:       "找回密码 - 噜噜视频",
		Description: "示例描述",
		Keywords:    "会员,找回密码",
		Lang:        "zh-Hans",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"title":"找回密码 - 噜噜视频"`,
		`"description":"示例描述"`,
		`"keywords":"会员,找回密码"`,
		`"lang":"zh-Hans"`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n%s", want, b)
		}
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
// includes templates/lulu/html-user-findpass-twig/*.
func TestTemplateName(t *testing.T) {
	if findpassTmpl.Lookup("findpass.html") == nil {
		t.Errorf("Lookup(findpass.html) is nil")
	}
}
