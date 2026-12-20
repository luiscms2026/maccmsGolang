package usercheckin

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

// TestRenderCheckinNoJSFirstScreen asserts the lulu checkin first screen is a
// standalone HTML document whose title, SEO metadata, member title bar and
// empty state are served server-side, without any <script> dependency. It also
// locks the member-page shape: no canonical/alternates (member pages never
// emit them) and no back button / heading (the _generic/member.twig shell has
// neither, unlike _generic/list.twig).
func TestRenderCheckinNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Title:       `合成 <签到> "标题" & 详情`,
		Description: "合成描述",
		Keywords:    "电影,剧集",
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
	const escaped = "合成 &lt;签到&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="电影,剧集">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">签到</span>`) {
		t.Errorf("member title bar missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">这里会显示你的签到</div>`) {
		t.Errorf("member empty state missing:\n%s", got)
	}
	if strings.Contains(got, "合成 <签到>") {
		t.Errorf("raw markup was not escaped:\n%s", got)
	}
}

// TestRenderCheckinMemberShellShape locks the _generic/member.twig shell shape:
// unlike _generic/list.twig, the member shell renders no back button and no
// <h1> heading — only the k-page bar title and the empty state.
func TestRenderCheckinMemberShellShape(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if strings.Contains(got, "k-page__back") {
		t.Errorf("member shell must not render a back button:\n%s", got)
	}
	if strings.Contains(got, "k-page__title") {
		t.Errorf("member shell must not render a <h1> heading:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">签到</span>`) {
		t.Errorf("member title bar missing:\n%s", got)
	}
}

// TestRenderCheckinEscapesContent asserts the site name, page title and empty
// text are escaped contextually (XSS) — a value carrying angle brackets or
// ampersands must never emit raw markup or an inline script.
func TestRenderCheckinEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜<script>alert(1)</script>视频",
		PageTitle: `<img src=x onerror=alert(1)>`,
		EmptyText: `<b>暂无</b> & 内容`,
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("site name with <script> must be escaped, not emitted:\n%s", got)
	}
	if strings.Contains(got, "<img") {
		t.Errorf("page title with <img> must be escaped, not emitted:\n%s", got)
	}
	if strings.Contains(got, "<b>暂无</b>") {
		t.Errorf("empty text with <b> must be escaped, not emitted:\n%s", got)
	}
	if !strings.Contains(got, "噜噜&lt;script&gt;alert(1)&lt;/script&gt;视频") {
		t.Errorf("escaped site name missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">&lt;img src=x onerror=alert(1)&gt;</span>`) {
		t.Errorf("escaped page title missing from the title bar:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">&lt;b&gt;暂无&lt;/b&gt; &amp; 内容</div>`) {
		t.Errorf("escaped empty text missing:\n%s", got)
	}
}

// TestRenderCheckinEmptyState locks the server-rendered empty member shell: the
// checkin stub renders the title bar plus the "这里会显示你的签到" placeholder,
// with no JavaScript.
func TestRenderCheckinEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `<span class="k-page__bar-title">签到</span>`) {
		t.Errorf("member title bar missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">这里会显示你的签到</div>`) {
		t.Errorf("empty-state placeholder missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty member shell must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderCheckinEmptyTextOverride locks the custom empty text winning over
// the default ("这里会显示你的" + title).
func TestRenderCheckinEmptyTextOverride(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", EmptyText: "登录后签到，连续签到可领取阶梯奖励"})

	if !strings.Contains(got, "登录后签到，连续签到可领取阶梯奖励") {
		t.Errorf("custom empty text missing:\n%s", got)
	}
	if strings.Contains(got, "这里会显示你的签到") {
		t.Errorf("default empty text must not leak when overridden:\n%s", got)
	}
}

// TestRenderCheckinEmptyTextFollowsTitle locks the member.twig dynamic default:
// the empty state is "这里会显示你的" concatenated with the resolved page
// title, so a custom page title changes the default empty text.
func TestRenderCheckinEmptyTextFollowsTitle(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", PageTitle: "Check-in"})

	if !strings.Contains(got, `<div class="k-rail-empty">这里会显示你的Check-in</div>`) {
		t.Errorf("empty text must follow the resolved page title:\n%s", got)
	}
}

// TestRenderCheckinErrorState locks the error state: a non-empty Error replaces
// the empty placeholder with a single escaped error notice.
func TestRenderCheckinErrorState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Error: `签到页 <b>加载失败</b> & 请重试`})

	if !strings.Contains(got, `<div class="k-rail-empty" role="alert">签到页 &lt;b&gt;加载失败&lt;/b&gt; &amp; 请重试</div>`) {
		t.Errorf("escaped error notice missing:\n%s", got)
	}
	if strings.Contains(got, "<b>加载失败</b>") {
		t.Errorf("error markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "这里会显示你的签到") {
		t.Errorf("error state must not render the empty placeholder:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">签到</span>`) {
		t.Errorf("error state must still render the member title bar:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("error state must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderCheckinLangFallback locks the <html lang> default: an empty Lang
// renders "zh-Hans".
func TestRenderCheckinLangFallback(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}

	en := render(t, Page{SiteName: "Lulu", Lang: "en", PageTitle: "Check-in"})
	if !strings.Contains(en, `<html lang="en">`) {
		t.Errorf("explicit lang missing:\n%s", en)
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
		{"explicit-title", Page{Title: "自定义标题", PageTitle: "签到", SiteName: "噜噜视频"}, "自定义标题"},
		{"composed", Page{PageTitle: "签到", SiteName: "噜噜视频"}, "签到 - 噜噜视频"},
		{"default-page-title", Page{SiteName: "噜噜视频"}, "签到 - 噜噜视频"},
		{"no-site-name", Page{PageTitle: "签到"}, "签到"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocumentTitle(); got != c.want {
				t.Errorf("DocumentTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestRenderCheckinMetadataOmitted locks the v11 member-page shape: member
// pages never emit canonical/robots/hreflang alternates
// (MemberPageController.baseEnvelope omits page.canonical/alternates), so even
// with description and keywords set, none of those tags appear.
func TestRenderCheckinMetadataOmitted(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Description: "合成描述",
		Keywords:    "电影,剧集",
	})

	for _, absent := range []string{
		`rel="canonical"`,
		`name="robots"`,
		`rel="alternate"`,
		`hreflang=`,
	} {
		if strings.Contains(got, absent) {
			t.Errorf("%s must be absent for a member page:\n%s", absent, got)
		}
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta must still render:\n%s", got)
	}
	if !strings.Contains(got, `<title>签到 - 噜噜视频</title>`) {
		t.Errorf("composed title missing:\n%s", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu checkin page: field names, and that it round-trips losslessly.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:    "噜噜视频",
		Title:       "签到 - 噜噜视频",
		Description: "示例描述",
		Keywords:    "电影,剧集",
		Lang:        "zh-Hans",
		PageTitle:   "签到",
		EmptyText:   "这里会显示你的签到",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"title":"签到 - 噜噜视频"`,
		`"description":"示例描述"`,
		`"keywords":"电影,剧集"`,
		`"lang":"zh-Hans"`,
		`"page_title":"签到"`,
		`"empty_text":"这里会显示你的签到"`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n%s", want, b)
		}
	}
	// Member pages never carry canonical/robots/alternates, so those keys must
	// not exist on the wire.
	for _, absent := range []string{`canonical`, `robots`, `alternate`} {
		if strings.Contains(string(b), absent) {
			t.Errorf("marshal must not contain %q:\n%s", absent, b)
		}
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}

	// A minimal model must marshal to {} (all fields omitempty).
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
// includes templates/lulu/html-user-checkin-twig/*.
func TestTemplateName(t *testing.T) {
	if templates.Lookup("checkin.html") == nil {
		t.Errorf("Lookup(checkin.html) is nil")
	}
}

// TestRenderCheckinIgnoresSignData locks the v11 lulu stub faithfulness: the
// sign payload the controller passes into the theme context
// (SignInService::info: signed_today/serial_days/checkin_points/signed_dates/
// milestones) is NOT rendered — the lulu checkin.twig ignores it and falls
// through to the empty generic member shell. This is a negative test asserting
// that a checkin page with sign data still renders the placeholder, not the
// default theme's sign-in UI.
func TestRenderCheckinIgnoresSignData(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	// The render model has no sign fields at all, so any sign data supplied by
	// the caller can only leak through SiteName/Title/Description/Keywords/
	// PageTitle/EmptyText/Error. Here we assert the placeholder shell is what
	// renders: no streak counter, no milestone grid, no 签到/已签到 CTA, no
	// rules list, no /api/sign/* endpoints, no checkin data attributes.
	for _, absent := range []string{
		"已连续签到",
		"签到规则",
		"登录后查看签到里程碑",
		"今日签到",
		"今日已签到",
		"签到里程碑",
		"累计领取",
		"data-mac-checkin",
		"data-url-get-sign-info",
		"data-url-daily-sign",
		"/api/sign/info",
		"/api/sign/checkin",
		"/api/sign/milestones",
		"uc-streak",
		"uc-milestones",
		"uc-cta",
	} {
		if strings.Contains(got, absent) {
			t.Errorf("sign data leaked into the placeholder shell (%q):\n%s", absent, got)
		}
	}
	if !strings.Contains(got, `<div class="k-rail-empty">这里会显示你的签到</div>`) {
		t.Errorf("placeholder empty state missing:\n%s", got)
	}
}
