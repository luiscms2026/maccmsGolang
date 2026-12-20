package ajaxinfo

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

// TestRenderNoJSFirstScreen asserts the lulu ajax_info first screen is a
// standalone HTML document whose title, the k-page header bar and the empty
// state are served server-side, without any <script> dependency, and with no
// canonical link (G08: member pages never carry page.canonical).
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "canonical") {
		t.Errorf("member page emitted a canonical reference:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>会员中心 - 噜噜视频</title>") {
		t.Errorf("resolved document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">会员中心</span>`) {
		t.Errorf("k-page bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">这里会显示你的会员中心</div>`) {
		t.Errorf("empty-state placeholder missing:\n%s", got)
	}
	// The member.twig shell has no back button (unlike list.twig).
	if strings.Contains(got, "k-page__back") {
		t.Errorf("member shell must not render a back button:\n%s", got)
	}
}

// TestRenderEmptyState locks the zero-value empty state: an empty Page still
// renders the default zh-Hans title and the 这里会显示你的会员中心 placeholder
// without panicking.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, `<span class="k-page__bar-title">会员中心</span>`) {
		t.Errorf("default bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">这里会显示你的会员中心</div>`) {
		t.Errorf("default empty placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>会员中心</title>") {
		t.Errorf("no-site document title missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty state must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderEmptyTextOverride locks the custom empty text winning over the
// derived "这里会显示你的{title}" default.
func TestRenderEmptyTextOverride(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", EmptyText: "暂无资料"})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无资料</div>`) {
		t.Errorf("custom empty text missing:\n%s", got)
	}
	if strings.Contains(got, "这里会显示你的") {
		t.Errorf("derived empty text must not leak when overridden:\n%s", got)
	}
}

// TestRenderPageTitleOverride locks a custom page title driving both the bar
// title and the derived empty text (v11 member.twig "这里会显示你的" ~ _title).
func TestRenderPageTitleOverride(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", PageTitle: "我的收藏"})

	if !strings.Contains(got, `<span class="k-page__bar-title">我的收藏</span>`) {
		t.Errorf("custom bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">这里会显示你的我的收藏</div>`) {
		t.Errorf("derived empty text must follow the custom title:\n%s", got)
	}
	if !strings.Contains(got, "<title>我的收藏 - 噜噜视频</title>") {
		t.Errorf("custom document title missing:\n%s", got)
	}
}

// TestRenderEscapesContent asserts member-adjacent strings (site name, page
// title, empty text, description) are escaped contextually — no raw markup, no
// inline script, and unsafe URL schemes are neutralized by html/template.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜<script>alert(1)</script>视频",
		PageTitle:   `<img src=x onerror=alert(1)>`,
		EmptyText:   `<b>暂无</b> & "资料"`,
		Description: `描述 & "值"`,
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("site name with <script> must be escaped, not emitted:\n%s", got)
	}
	if strings.Contains(got, "<img") {
		t.Errorf("page title with <img> must be escaped, not emitted:\n%s", got)
	}
	if strings.Contains(got, "<b>暂无</b>") {
		t.Errorf("empty text markup must be escaped, not emitted:\n%s", got)
	}
	if !strings.Contains(got, "噜噜&lt;script&gt;alert(1)&lt;/script&gt;视频") {
		t.Errorf("escaped site name missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `&lt;img src=x onerror=alert(1)&gt;`) {
		t.Errorf("escaped page title missing from the bar:\n%s", got)
	}
	if !strings.Contains(got, `&lt;b&gt;暂无&lt;/b&gt; &amp; &#34;资料&#34;`) {
		t.Errorf("escaped empty text missing:\n%s", got)
	}
	if !strings.Contains(got, `content="描述 &amp; &#34;值&#34;"`) {
		t.Errorf("escaped description missing:\n%s", got)
	}
}

// TestRenderLangFallback locks the <html lang> default: an empty Lang renders
// "zh-Hans", an explicit Lang is honoured.
func TestRenderLangFallback(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}

	en := render(t, Page{SiteName: "Lulu", Lang: "en", PageTitle: "My account"})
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
		{"explicit-title", Page{Title: "自定义标题", PageTitle: "会员中心", SiteName: "噜噜视频"}, "自定义标题"},
		{"composed", Page{PageTitle: "会员中心", SiteName: "噜噜视频"}, "会员中心 - 噜噜视频"},
		{"default-page-title", Page{SiteName: "噜噜视频"}, "会员中心 - 噜噜视频"},
		{"no-site-name", Page{PageTitle: "会员中心"}, "会员中心"},
		{"empty", Page{}, "会员中心"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocumentTitle(); got != c.want {
				t.Errorf("DocumentTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestRenderMetadataOmitted locks the member-page metadata shape: with no
// description the tag is absent, and a canonical link can never appear (G08).
func TestRenderMetadataOmitted(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if strings.Contains(got, `name="description"`) {
		t.Errorf("description meta must be absent when empty:\n%s", got)
	}
	if strings.Contains(got, `rel="canonical"`) {
		t.Errorf("canonical link must be absent for member pages:\n%s", got)
	}
	if !strings.Contains(got, "<title>会员中心 - 噜噜视频</title>") {
		t.Errorf("composed title missing:\n%s", got)
	}
}

// TestRenderIgnoresProfileData locks the v11 lulu stub faithfulness: the
// profile envelope (id/name/nick_name/qq/email/phone/question + summary +
// loginInfo) and visit_link that UserInfo::ajaxInfo passes into the theme
// context are NOT rendered — the lulu ajax_info.twig falls through to the
// generic member shell empty state. This is a negative test asserting the
// placeholder is what renders, not a profile sheet.
func TestRenderIgnoresProfileData(t *testing.T) {
	// The render model has no user/visit_link fields at all, so any profile
	// data supplied by the caller can only leak through SiteName/Title/
	// Description/PageTitle/EmptyText. Assert the placeholder shell renders and
	// that no profile-shaped copy appears.
	got := render(t, Page{SiteName: "噜噜视频", Description: "合成描述"})

	for _, absent := range []string{"基本资料", "用户名", "QQ号码", "登录IP", "访问链接", "修改资料"} {
		if strings.Contains(got, absent) {
			t.Errorf("profile data leaked into the placeholder shell (%q):\n%s", absent, got)
		}
	}
	if !strings.Contains(got, `<div class="k-rail-empty">这里会显示你的会员中心</div>`) {
		t.Errorf("placeholder empty state missing:\n%s", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu ajax_info fragment: field names and lossless round-trip.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:    "噜噜视频",
		Title:       "会员中心 - 噜噜视频",
		Description: "示例描述",
		Lang:        "zh-Hans",
		PageTitle:   "会员中心",
		EmptyText:   "暂无资料",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"title":"会员中心 - 噜噜视频"`,
		`"description":"示例描述"`,
		`"lang":"zh-Hans"`,
		`"page_title":"会员中心"`,
		`"empty_text":"暂无资料"`,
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
// includes templates/lulu/html-user-ajax_info-twig/*.
func TestTemplateName(t *testing.T) {
	if ajaxInfoTmpl.Lookup("ajax_info.html") == nil {
		t.Errorf("Lookup(ajax_info.html) is nil")
	}
}
