package popedom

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

// TestRenderPopedomNoJSFirstScreen asserts the lulu member-center permission
// page first screen is a standalone HTML document whose title, bar title and
// empty state are served server-side, without any <script> dependency.
func TestRenderPopedomNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Title:       `合成 <权限> "标题" & 详情`,
		Description: "合成描述",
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
	const escaped = "合成 &lt;权限&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">权限</span>`) {
		t.Errorf("bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">这里会显示你的权限</div>`) {
		t.Errorf("empty state missing:\n%s", got)
	}
	if strings.Contains(got, "合成 <权限>") {
		t.Errorf("raw markup was not escaped:\n%s", got)
	}
}

// TestRenderPopedomMemberShellShape locks the v11 lulu member shell shape
// (theme/lulu/html/_generic/member.twig): unlike the list shell, it renders NO
// k-page__back link and NO k-page__title <h1> — only the bar title and the
// empty state.
func TestRenderPopedomMemberShellShape(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if strings.Contains(got, "k-page__back") {
		t.Errorf("member shell must not render a back bar link:\n%s", got)
	}
	if strings.Contains(got, "k-page__title") {
		t.Errorf("member shell must not render an <h1> page title:\n%s", got)
	}
	if !strings.Contains(got, `<header class="k-page__bar">`) {
		t.Errorf("member shell k-page bar missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">权限</span>`) {
		t.Errorf("bar title missing:\n%s", got)
	}
}

// TestRenderPopedomNoPermissionTree is the v11-fidelity counter-example: the
// lulu permission page must NOT render the default theme's permission tree —
// no m-nav tab strip, no 有/无访问权限 legend, no type names, no
// list/detail/play/down/trysee action labels and no 有/无 marker — because
// theme/lulu/html/user/popedom.twig ignores the `types` context and falls
// through to the generic empty member shell (B02 按 v11 现状复现).
func TestRenderPopedomNoPermissionTree(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	for _, absent := range []string{
		"m-nav",
		"user-info",
		"listCon",
		"有访问权限",
		"无访问权限",
		"试看",
		"下载页",
		"播放页",
		"列表页",
		"内容页",
		"class=\"you\"",
		"class=\"wu\"",
	} {
		if strings.Contains(got, absent) {
			t.Errorf("lulu popedom must not render the default-theme permission tree (%q):\n%s", absent, got)
		}
	}
}

// TestRenderPopedomEscapesContent asserts the site name and page title are
// escaped contextually (XSS) — a title/site-name carrying angle brackets or
// ampersands must never emit raw markup or an inline script.
func TestRenderPopedomEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜<script>alert(1)</script>视频",
		PageTitle: `<img src=x onerror=alert(1)>`,
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("site name with <script> must be escaped, not emitted:\n%s", got)
	}
	if strings.Contains(got, "<img") {
		t.Errorf("page title with <img> must be escaped, not emitted:\n%s", got)
	}
	if !strings.Contains(got, "噜噜&lt;script&gt;alert(1)&lt;/script&gt;视频") {
		t.Errorf("escaped site name missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `&lt;img src=x onerror=alert(1)&gt;`) {
		t.Errorf("escaped page title missing from the bar title:\n%s", got)
	}
}

// TestRenderPopedomEmptyState locks the server-rendered empty state: a member
// shell with no items renders the bar title plus the v11 literal empty text
// ("这里会显示你的" + title), with no JavaScript.
func TestRenderPopedomEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `<span class="k-page__bar-title">权限</span>`) {
		t.Errorf("bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">这里会显示你的权限</div>`) {
		t.Errorf("default empty state missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty state must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderPopedomEmptyTextOverride locks the custom empty text winning over
// the default, and that the default does not leak when overridden.
func TestRenderPopedomEmptyTextOverride(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", EmptyText: "暂无权限数据"})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无权限数据</div>`) {
		t.Errorf("custom empty text missing:\n%s", got)
	}
	if strings.Contains(got, "这里会显示你的权限") {
		t.Errorf("default empty text must not leak when overridden:\n%s", got)
	}
}

// TestRenderPopedomLangFallback locks the <html lang> default and an explicit
// language, including a localized page title.
func TestRenderPopedomLangFallback(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}

	en := render(t, Page{SiteName: "Lulu", Lang: "en", PageTitle: "Permissions"})
	if !strings.Contains(en, `<html lang="en">`) {
		t.Errorf("explicit lang missing:\n%s", en)
	}
	if !strings.Contains(en, `<span class="k-page__bar-title">Permissions</span>`) {
		t.Errorf("explicit page title missing:\n%s", en)
	}
	if !strings.Contains(en, `<div class="k-rail-empty">这里会显示你的Permissions</div>`) {
		t.Errorf("empty text prefix + localized title missing:\n%s", en)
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
		{"explicit-title", Page{Title: "自定义标题", PageTitle: "权限", SiteName: "噜噜视频"}, "自定义标题"},
		{"composed", Page{PageTitle: "权限", SiteName: "噜噜视频"}, "权限 - 噜噜视频"},
		{"default-page-title", Page{SiteName: "噜噜视频"}, "权限 - 噜噜视频"},
		{"no-site-name", Page{PageTitle: "权限"}, "权限"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocumentTitle(); got != c.want {
				t.Errorf("DocumentTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestEmptyTextOr locks the empty-text default rule: v11 member.twig
// empty_text default is "这里会显示你的" + title.
func TestEmptyTextOr(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"default", Page{}, "这里会显示你的权限"},
		{"custom-title", Page{PageTitle: "会员中心"}, "这里会显示你的会员中心"},
		{"explicit", Page{EmptyText: "暂无内容"}, "暂无内容"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.EmptyTextOr(); got != c.want {
				t.Errorf("EmptyTextOr() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestRenderPopedomMetadataOmitted locks the v11 lulu member-page metadata
// shape: with no description the corresponding tag is absent, and member pages
// structurally never emit canonical/robots/alternates/keywords (08-member.md E
// + G08 — the model has no such fields).
func TestRenderPopedomMetadataOmitted(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	for _, absent := range []string{
		`name="description"`,
		`name="keywords"`,
		`rel="canonical"`,
		`name="robots"`,
		`rel="alternate"`,
	} {
		if strings.Contains(got, absent) {
			t.Errorf("%s must be absent for a member page:\n%s", absent, got)
		}
	}
	if !strings.Contains(got, "<title>权限 - 噜噜视频</title>") {
		t.Errorf("composed title missing:\n%s", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu permission page: field names, and that it round-trips losslessly
// without any canonical/robots/alternates field.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:    "噜噜视频",
		Title:       "权限 - 噜噜视频",
		Description: "示例描述",
		Lang:        "zh-Hans",
		PageTitle:   "权限",
		EmptyText:   "这里会显示你的权限",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"title":"权限 - 噜噜视频"`,
		`"description":"示例描述"`,
		`"lang":"zh-Hans"`,
		`"page_title":"权限"`,
		`"empty_text":"这里会显示你的权限"`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n%s", want, b)
		}
	}
	for _, absent := range []string{`"canonical"`, `"robots"`, `"alternates"`} {
		if strings.Contains(string(b), absent) {
			t.Errorf("member page must not marshal %s:\n%s", absent, b)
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
// includes templates/lulu/html-user-popedom-twig/*.
func TestTemplateName(t *testing.T) {
	if popedomTmpl.Lookup("popedom.html") == nil {
		t.Errorf("Lookup(popedom.html) is nil")
	}
}
