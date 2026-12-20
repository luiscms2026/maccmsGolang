package usercash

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

// TestRenderCashNoJSFirstScreen asserts the lulu cash first screen is a
// standalone HTML document whose title, SEO metadata, member title bar and
// empty state are served server-side, without any <script> dependency. It also
// locks the member-page shape: no canonical/alternates (member pages never
// emit them) and no back button / heading (the _generic/member.twig shell has
// neither, unlike _generic/list.twig).
func TestRenderCashNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Title:       `合成 <提现> "标题" & 详情`,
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
	const escaped = "合成 &lt;提现&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="电影,剧集">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">提现</span>`) {
		t.Errorf("member title bar missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">这里会显示你的提现</div>`) {
		t.Errorf("member empty state missing:\n%s", got)
	}
	if strings.Contains(got, "合成 <提现>") {
		t.Errorf("raw markup was not escaped:\n%s", got)
	}
}

// TestRenderCashMemberShellShape locks the _generic/member.twig shell shape:
// unlike _generic/list.twig, the member shell renders no back button and no
// <h1> heading — only the k-page bar title and the empty state.
func TestRenderCashMemberShellShape(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if strings.Contains(got, "k-page__back") {
		t.Errorf("member shell must not render a back button:\n%s", got)
	}
	if strings.Contains(got, "k-page__title") {
		t.Errorf("member shell must not render a <h1> heading:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">提现</span>`) {
		t.Errorf("member title bar missing:\n%s", got)
	}
}

// TestRenderCashEscapesContent asserts the site name, page title and empty
// text are escaped contextually (XSS) — a value carrying angle brackets or
// ampersands must never emit raw markup or an inline script.
func TestRenderCashEscapesContent(t *testing.T) {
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

// TestRenderCashEmptyState locks the server-rendered empty member shell: the
// cash stub renders the title bar plus the "这里会显示你的提现" placeholder,
// with no JavaScript.
func TestRenderCashEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `<span class="k-page__bar-title">提现</span>`) {
		t.Errorf("member title bar missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">这里会显示你的提现</div>`) {
		t.Errorf("empty-state placeholder missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty member shell must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderCashEmptyTextOverride locks the custom empty text winning over the
// default ("这里会显示你的" + title).
func TestRenderCashEmptyTextOverride(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", EmptyText: "暂无可提现的余额"})

	if !strings.Contains(got, "暂无可提现的余额") {
		t.Errorf("custom empty text missing:\n%s", got)
	}
	if strings.Contains(got, "这里会显示你的提现") {
		t.Errorf("default empty text must not leak when overridden:\n%s", got)
	}
}

// TestRenderCashEmptyTextFollowsTitle locks the member.twig dynamic default:
// the empty state is "这里会显示你的" concatenated with the resolved page
// title, so a custom page title changes the default empty text.
func TestRenderCashEmptyTextFollowsTitle(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", PageTitle: "Withdraw"})

	if !strings.Contains(got, `<div class="k-rail-empty">这里会显示你的Withdraw</div>`) {
		t.Errorf("empty text must follow the resolved page title:\n%s", got)
	}
}

// TestRenderCashErrorState locks the error state: a non-empty Error replaces
// the empty placeholder with a single escaped error notice.
func TestRenderCashErrorState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Error: `提现页 <b>加载失败</b> & 请重试`})

	if !strings.Contains(got, `<div class="k-rail-empty" role="alert">提现页 &lt;b&gt;加载失败&lt;/b&gt; &amp; 请重试</div>`) {
		t.Errorf("escaped error notice missing:\n%s", got)
	}
	if strings.Contains(got, "<b>加载失败</b>") {
		t.Errorf("error markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "这里会显示你的提现") {
		t.Errorf("error state must not render the empty placeholder:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">提现</span>`) {
		t.Errorf("error state must still render the member title bar:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("error state must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderCashLangFallback locks the <html lang> default: an empty Lang
// renders "zh-Hans".
func TestRenderCashLangFallback(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}

	en := render(t, Page{SiteName: "Lulu", Lang: "en", PageTitle: "Withdraw"})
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
		{"explicit-title", Page{Title: "自定义标题", PageTitle: "提现", SiteName: "噜噜视频"}, "自定义标题"},
		{"composed", Page{PageTitle: "提现", SiteName: "噜噜视频"}, "提现 - 噜噜视频"},
		{"default-page-title", Page{SiteName: "噜噜视频"}, "提现 - 噜噜视频"},
		{"no-site-name", Page{PageTitle: "提现"}, "提现"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocumentTitle(); got != c.want {
				t.Errorf("DocumentTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestRenderCashMetadataOmitted locks the v11 member-page shape: member pages
// never emit canonical/robots/hreflang alternates (MemberPageController.
// baseEnvelope omits page.canonical/alternates), so even with description and
// keywords set, none of those tags appear.
func TestRenderCashMetadataOmitted(t *testing.T) {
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
	if !strings.Contains(got, `<title>提现 - 噜噜视频</title>`) {
		t.Errorf("composed title missing:\n%s", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu cash page: field names, and that it round-trips losslessly.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:    "噜噜视频",
		Title:       "提现 - 噜噜视频",
		Description: "示例描述",
		Keywords:    "电影,剧集",
		Lang:        "zh-Hans",
		PageTitle:   "提现",
		EmptyText:   "这里会显示你的提现",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"title":"提现 - 噜噜视频"`,
		`"description":"示例描述"`,
		`"keywords":"电影,剧集"`,
		`"lang":"zh-Hans"`,
		`"page_title":"提现"`,
		`"empty_text":"这里会显示你的提现"`,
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
// includes templates/lulu/html-user-cash-twig/*.
func TestTemplateName(t *testing.T) {
	if templates.Lookup("cash.html") == nil {
		t.Errorf("Lookup(cash.html) is nil")
	}
}

// TestRenderCashIgnoresCashData locks the v11 lulu stub faithfulness: the cash
// summary and list the controller passes into the theme context
// (CashService::pageData: ratio/min_money/points/points_money/points_froze/
// froze_money/list/page/pagecount and the tab flag) are NOT rendered — the
// lulu cash.twig ignores them and falls through to the empty generic member
// shell. This is a negative test asserting that a cash page with data still
// renders the placeholder, not the default theme's form or list.
func TestRenderCashIgnoresCashData(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	// The render model has no cash fields at all, so any cash data supplied by
	// the caller can only leak through SiteName/Title/Description/Keywords/
	// PageTitle/EmptyText/Error. Here we assert the placeholder shell is what
	// renders: no form fields, no tab pair, no withdrawal list, no pager.
	for _, absent := range []string{
		"cash_bank_name",
		"cash_bank_no",
		"cash_payee_name",
		"cash_money",
		"data-cash-ratio",
		"data-cash-note",
		"data-mac-cash-list",
		"data-mac-cash-page",
		"/user/cash?tab=list",
		"我要提现",
		"提现记录",
		"提交申请",
	} {
		if strings.Contains(got, absent) {
			t.Errorf("cash data leaked into the placeholder shell (%q):\n%s", absent, got)
		}
	}
	if !strings.Contains(got, `<div class="k-rail-empty">这里会显示你的提现</div>`) {
		t.Errorf("placeholder empty state missing:\n%s", got)
	}
}
