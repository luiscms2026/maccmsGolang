package userpopedom

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

func render(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

func noCanonical(t *testing.T, got string) {
	t.Helper()
	if strings.Contains(got, "canonical") {
		t.Errorf("member-center page must not emit page.canonical:\n%s", got)
	}
	if strings.Contains(got, `rel="canonical"`) {
		t.Errorf("member-center page must not emit a canonical link:\n%s", got)
	}
}

func fullPage() Page {
	return Page{
		SiteName: "默认站",
		Nav: []page.Item{
			{Title: "我的资料", URL: "/user/info"},
			{Title: "我的收藏", URL: "/user/favs"},
		},
		Types: []TypeNode{
			{
				ID: 1, MID: 1, Name: "电影",
				Popedom: []PopedomAction{
					{Key: "list", Allowed: true},
					{Key: "detail", Allowed: true},
					{Key: "play", Allowed: true},
					{Key: "down", Allowed: false},
					{Key: "trysee", Allowed: true},
				},
				Children: []TypeNode{
					{
						ID: 11, MID: 1, Name: "动作片",
						Popedom: []PopedomAction{
							{Key: "list", Allowed: true},
							{Key: "detail", Allowed: false},
							{Key: "play", Allowed: false},
						},
					},
				},
			},
			{
				ID: 2, MID: 2, Name: "文章",
				Popedom: []PopedomAction{
					{Key: "list", Allowed: true},
					{Key: "detail", Allowed: true},
					{Key: "play", Allowed: true},
				},
			},
		},
	}
}

// TestRenderPopedomNoJSFirstScreen locks the page shell: a standalone HTML
// document, no <script> dependency, no canonical (acceptance G08), the resolved
// title and the default document lang.
func TestRenderPopedomNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	noCanonical(t, got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>我的权限 - 默认站</title>`) {
		t.Errorf("resolved title missing:\n%s", got)
	}
	if !strings.Contains(got, `class="user-popedom-body"`) {
		t.Errorf("body class missing:\n%s", got)
	}
}

// TestRenderPopedomChrome locks the v11 member-center chrome: the `.m-nav`
// back header, the 基本资料/修改资料/我的权限 tab row, the permission legend
// and the popedom stylesheet.
func TestRenderPopedomChrome(t *testing.T) {
	got := render(t, fullPage())

	for _, want := range []string{
		`<a href="/user/index" class="btn-left"><i class="iconfont ico-right">&#xe625;</i></a>`,
		`<span class="mb-title" data-lang="user_jurisdiction">我的权限</span>`,
		`<li><a href="/user/index" data-lang="user_base_info">基本资料</a></li>`,
		`<li><a href="/user/info" data-lang="user_change_info">修改资料</a></li>`,
		`<li class="cur" data-lang="user_jurisdiction">我的权限</li>`,
		`<i class="iconfont i-you i-sm">&#xe65b;</i>`,
		`<span data-lang="user_yqx">表示用户有访问权限，</span>`,
		`<i class="iconfont i-wu i-sm">&#xe65a;</i>`,
		`<span data-lang="user_mqx">表示无访问权限，若你想要提升访问权限可选择升级会员组</span>`,
		`<link rel="stylesheet" href="/theme/default/asset/css/user-popedom.css">`,
		`<li><a href="/user/favs">我的收藏</a></li>`,
		`<li class="logout-item"><a class="logout-link" href="/user/logout">退出账号</a></li>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("chrome markup missing:\n  want: %s\n%s", want, got)
		}
	}
}

// TestRenderPopedomTypeRows locks the category permission tree markup: each
// top-level type renders a quanxian row then one 有/无 badge per action, and
// each child renders a quanxian row then a qx-list row of badges.
func TestRenderPopedomTypeRows(t *testing.T) {
	got := render(t, fullPage())

	for _, want := range []string{
		`<span class="quanxian">电影</span>`,
		`<span class="qx-ico"></span>`,
		// top-level action badges (v11 you/wu + iconfont i-you/i-wu).
		`<span class="you"><i class="iconfont i-you">&#xe65b;</i>`,
		`<span class="wu"><i class="iconfont i-wu">&#xe65a;</i>`,
		`<span data-lang="page_type">列表页</span></span>`,
		`<span data-lang="page_down">下载页</span></span>`,
		// child type: quanxian row + qx-list row.
		`<span class="quanxian">动作片</span>`,
		`<p class="qx-list">`,
		`<span class="quanxian">文章</span>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("type row markup missing:\n  want: %s\n%s", want, got)
		}
	}

	// The child's denied action renders the wu badge inside the qx-list row.
	if !strings.Contains(got, `data-lang="page_detail">内容页</span></span>`) {
		t.Errorf("child action badge missing:\n%s", got)
	}
}

// TestRenderPopedomActionLabels locks the v11 `_labels`/`_langkeys` mapping:
// every fixed action renders its Chinese label and its data-lang key, in the
// fixed list/detail/play/down/trysee order.
func TestRenderPopedomActionLabels(t *testing.T) {
	got := render(t, fullPage())

	pairs := []struct{ label, langKey string }{
		{"列表页", "page_type"},
		{"内容页", "page_detail"},
		{"播放页", "page_play"},
		{"下载页", "page_down"},
		{"试看", "try_see"},
	}
	last := -1
	for _, p := range pairs {
		want := `<span data-lang="` + p.langKey + `">` + p.label + `</span></span>`
		if !strings.Contains(got, want) {
			t.Errorf("action label/langkey missing:\n  want: %s\n%s", want, got)
		}
		idx := strings.Index(got, p.label)
		if idx < 0 {
			t.Fatalf("action label %q not found:\n%s", p.label, got)
		}
		if idx <= last {
			t.Errorf("action %q out of order (idx=%d, previous=%d):\n%s", p.label, idx, last, got)
		}
		last = idx
	}
}

// TestRenderPopedomEscaping locks the escaping contract: type names and nav
// labels are text-escaped, nav URLs are neutralized, and no raw markup or
// javascript: URL is emitted.
func TestRenderPopedomEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Title:    `合成 <权限> "标题" & 详情`,
		Nav: []page.Item{
			{Title: "危险 <b>协议</b>", URL: "javascript:alert(1)"},
			{Title: "普通资料", URL: "/user/info?x=1&y=2"},
		},
		Types: []TypeNode{{ID: 1, MID: 1, Name: `<script>alert("x")</script>`, Popedom: []PopedomAction{{Key: "list", Allowed: true}}}},
	})

	const escapedTitle = "合成 &lt;权限&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escapedTitle+"</title>") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if strings.Contains(got, `<script>alert`) {
		t.Errorf("raw markup in type name was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `&lt;script&gt;alert(&#34;x&#34;)&lt;/script&gt;`) {
		t.Errorf("escaped type name missing:\n%s", got)
	}
	if strings.Contains(got, "<b>协议</b>") {
		t.Errorf("embedded markup in nav label was not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("javascript: URL must never be emitted:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe nav URL not neutralized:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/info?x=1&amp;y=2"`) {
		t.Errorf("ampersand in nav href not escaped:\n%s", got)
	}
}

// TestRenderPopedomEmptyTypes locks the empty state: with no types and no
// error the page still renders the chrome and legend but no quanxian rows
// (v11 `types|default([])` loop renders nothing).
func TestRenderPopedomEmptyTypes(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Nav: []page.Item{{Title: "我的资料", URL: "/user/info"}}})

	if !strings.Contains(got, `class="hui"`) {
		t.Errorf("legend must still render when types is empty:\n%s", got)
	}
	if strings.Contains(got, "quanxian") {
		t.Errorf("empty types must not render quanxian rows:\n%s", got)
	}
	if strings.Contains(got, "popedom-error") {
		t.Errorf("empty types without Error must not render the error state:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderPopedomErrorState locks the error state: a non-empty Error renders
// a friendly notice instead of the permission tree, with the message escaped.
func TestRenderPopedomErrorState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Error: `<内部错误 "500">`, Types: []TypeNode{{ID: 1, MID: 1, Name: "电影"}}})

	if !strings.Contains(got, `class="popedom-error"`) || !strings.Contains(got, `role="alert"`) {
		t.Errorf("error state missing:\n%s", got)
	}
	if strings.Contains(got, `<内部错误`) {
		t.Errorf("error message was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `&lt;内部错误 &#34;500&#34;&gt;`) {
		t.Errorf("escaped error message missing:\n%s", got)
	}
	if strings.Contains(got, "quanxian") {
		t.Errorf("error state must not render the permission tree:\n%s", got)
	}
}

// TestPopedomActionHelpers locks the Label/LangKey mapping and its fallback
// for unknown action keys (v11 `_labels[action]|default(action)`).
func TestPopedomActionHelpers(t *testing.T) {
	cases := []struct {
		key, label, langKey string
	}{
		{"list", "列表页", "page_type"},
		{"detail", "内容页", "page_detail"},
		{"play", "播放页", "page_play"},
		{"down", "下载页", "page_down"},
		{"trysee", "试看", "try_see"},
		{"unknown", "unknown", "unknown"},
	}
	for _, c := range cases {
		a := PopedomAction{Key: c.key}
		if a.Label() != c.label {
			t.Errorf("Label(%q) = %q, want %q", c.key, a.Label(), c.label)
		}
		if a.LangKey() != c.langKey {
			t.Errorf("LangKey(%q) = %q, want %q", c.key, a.LangKey(), c.langKey)
		}
	}
}

// TestPageHelpers locks the derived page helpers.
func TestPageHelpers(t *testing.T) {
	if got := (Page{SiteName: "S"}).DocumentTitle(); got != "我的权限 - S" {
		t.Errorf("DocumentTitle derived = %q, want %q", got, "我的权限 - S")
	}
	if got := (Page{SiteName: "S", Title: "自定义"}).DocumentTitle(); got != "自定义" {
		t.Errorf("DocumentTitle explicit = %q, want %q", got, "自定义")
	}
	if got := (Page{}).LangOr(); got != "zh-Hans" {
		t.Errorf("LangOr empty = %q, want zh-Hans", got)
	}
	if got := (Page{DefaultLang: "en"}).LangOr(); got != "en" {
		t.Errorf("LangOr default = %q, want en", got)
	}
	if got := (Page{Lang: "ja"}).LangOr(); got != "ja" {
		t.Errorf("LangOr lang = %q, want ja", got)
	}
	if !(Page{Lang: "ja"}).HasLangRouted() {
		t.Errorf("HasLangRouted = false for non-empty lang")
	}
	if (Page{}).HasLangRouted() {
		t.Errorf("HasLangRouted = true for empty lang")
	}
	if !(Page{Error: "x"}).HasError() {
		t.Errorf("HasError = false for non-empty error")
	}
	if (Page{}).HasError() {
		t.Errorf("HasError = true for empty error")
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter must populate, that it round trips losslessly, and
// that it has no canonical field.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		SiteName: "默认站", Lang: "zh-Hans",
		Nav: []page.Item{{Title: "我的资料", URL: "/user/info"}},
		Types: []TypeNode{
			{ID: 1, MID: 1, Name: "电影", Popedom: []PopedomAction{{Key: "list", Allowed: true}}, Children: []TypeNode{{ID: 11, MID: 1, Name: "动作片", Popedom: []PopedomAction{{Key: "list", Allowed: false}}}}},
		},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "canonical") {
		t.Errorf("Page must not expose a canonical field: %s", b)
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestTemplateName locks the lookup name: ParseFS names the template by its
// base name ("popedom.html"), the name the internal page API must dispatch to.
func TestTemplateName(t *testing.T) {
	if templates.Name() != "popedom.html" {
		t.Errorf("template base name = %q, want %q", templates.Name(), "popedom.html")
	}
	if templates.Lookup("popedom.html") == nil {
		t.Errorf("Lookup(%q) is nil", "popedom.html")
	}
}
