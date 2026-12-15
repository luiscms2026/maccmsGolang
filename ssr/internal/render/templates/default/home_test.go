// Package defaulttheme holds the default theme homepage template and its
// contract tests. The default theme is the factory default
// (template.active = "default"); its homepage renders the first screen
// server-side: the site name in <title>/<h1>, an SEO description, one
// first-screen "最新影片" feed rail and the pager, all without any <script>
// so the first screen is readable without JavaScript.
//
// The directory is named "default" (mirroring the theme id), but "default" is
// a Go reserved keyword, so the package is named defaulttheme instead of
// default (kanju/lulu sibling themes use package kanju/lulu).
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. render.Render 的 embed 通配（internal/render/render.go 中
//     `//go:embed templates/*.html`）目前不递归 `templates/default/*.html`，
//     因此本模板尚未进入受信模板集，`render.Render` 以 `home.html` 查不到它。
//  2. 前台内部页面 API 需在 default 主题首页命中 "miss" 时返回
//     `template: "home.html"`（与 render 的 ParseFS 基名一致），而非 `page.html`。
//
// 本包测试用与 render 相同的 ParseFS 基名语义加载模板，锁定输出契约；
// 接线完成后即可由 `render.Render` 直接覆盖到（无需改动本包）。
package defaulttheme

import (
	"embed"
	"html/template"
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed home.html
var templatesFS embed.FS

// home mirrors render.Render: ParseFS names the template by the file's base
// name, so Lookup("home.html") is the name the page API must put in
// page.Model.Template once the render embed glob includes templates/default/*.
var home = template.Must(template.ParseFS(templatesFS, "home.html"))

// render executes the default homepage template for m and returns the HTML.
func render(t *testing.T, m page.Model) string {
	t.Helper()
	var sb strings.Builder
	if err := home.Lookup("home.html").Execute(&sb, m); err != nil {
		t.Fatalf("execute home.html: %v", err)
	}
	return sb.String()
}

// TestDefaultHomeDocumentShell locks the default theme document shell: a
// standalone HTML document with the default theme language and the mobile
// viewport meta, both inherited from the v11 default base layout.
func TestDefaultHomeDocumentShell(t *testing.T) {
	got := render(t, page.Model{Template: "home.html", Title: "默认站"})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default theme document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="viewport" content="width=device-width, initial-scale=1.0">`) {
		t.Errorf("default theme viewport meta missing:\n%s", got)
	}
	if !strings.Contains(got, `class="home-index-body"`) {
		t.Errorf("default theme home body class missing:\n%s", got)
	}
}

// TestDefaultHomeNoJSFirstScreen asserts the homepage is a standalone document
// whose site name is server-rendered into <title> and <h1>, escaped, and whose
// first screen has no <script> dependency at all.
func TestDefaultHomeNoJSFirstScreen(t *testing.T) {
	const title = `合成 <影片> "标题" & 详情`
	got := render(t, page.Model{Template: "home.html", Title: title})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;影片&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"site-name\">"+escaped+"</h1>") {
		t.Errorf("escaped title missing from site-name <h1>:\n%s", got)
	}
	if strings.Contains(got, "<影片>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
}

// TestDefaultHomeRendersFeedEscaped asserts the first-screen feed rail lists
// each item server-side, escaped, with no JavaScript.
func TestDefaultHomeRendersFeedEscaped(t *testing.T) {
	got := render(t, page.Model{
		Template: "home.html",
		Title:    "默认站",
		Data: page.Data{
			Items: []page.Item{
				{Title: "第一集 <b>危险</b>", URL: "/play/1-1.html"},
				{Title: "第二集 & 续集", URL: "/play/2-1.html"},
			},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一集 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped item title missing:\n%s", got)
	}
	if !strings.Contains(got, "第二集 &amp; 续集") {
		t.Errorf("ampersand in item title not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/1-1.html"`) {
		t.Errorf("first-screen item link missing:\n%s", got)
	}
	if !strings.Contains(got, `class="home-unified-vlist"`) {
		t.Errorf("default theme vertical list class missing:\n%s", got)
	}
}

// TestDefaultHomeEmptyState asserts the server-rendered empty placeholder
// appears when the first screen has no items, still without JavaScript.
func TestDefaultHomeEmptyState(t *testing.T) {
	got := render(t, page.Model{Template: "home.html", Title: "默认站"})

	if !strings.Contains(got, "暂无内容") {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestDefaultHomePager asserts prev/next render server-side with rel hints and
// ampersand escaping, and that the pager is empty when neither is present.
func TestDefaultHomePager(t *testing.T) {
	got := render(t, page.Model{
		Template: "home.html",
		Title:    "默认站",
		Data: page.Data{
			Prev: "/?page=1&sort=desc",
			Next: "/?page=3&sort=desc",
		},
	})

	if !strings.Contains(got, `rel="prev" href="/?page=1&amp;sort=desc"`) {
		t.Errorf("prev link missing or ampersand unescaped:\n%s", got)
	}
	if !strings.Contains(got, `rel="next" href="/?page=3&amp;sort=desc"`) {
		t.Errorf("next link missing or ampersand unescaped:\n%s", got)
	}

	empty := render(t, page.Model{Template: "home.html", Title: "默认站"})
	if strings.Contains(empty, "home-pager__prev") || strings.Contains(empty, "home-pager__next") {
		t.Errorf("pager should be empty without prev/next:\n%s", empty)
	}
}

// TestDefaultHomeLinkEscaping asserts URLs are context-escaped and unsafe
// schemes are neutralized by html/template (never emitted as executable
// javascript:).
func TestDefaultHomeLinkEscaping(t *testing.T) {
	got := render(t, page.Model{
		Template:  "home.html",
		Title:     "默认站",
		Canonical: "https://example.test/?a=1&b=2",
		Data: page.Data{
			Items: []page.Item{
				{Title: "带参数", URL: "/p/1?x=1&y=2"},
				{Title: "危险协议", URL: "javascript:alert(1)"},
			},
		},
	})

	if !strings.Contains(got, `href="https://example.test/?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/p/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestDefaultHomeTemplateName locks the lookup name: ParseFS names the template
// by its base name ("home.html"), which is the exact value the internal page
// API must return in page.Model.Template once the render embed glob includes
// templates/default/*.html. A rename here breaks the render.Render lookup.
func TestDefaultHomeTemplateName(t *testing.T) {
	if home.Name() != "home.html" {
		t.Errorf("template base name = %q, want %q", home.Name(), "home.html")
	}
	if home.Lookup("home.html") == nil {
		t.Errorf("Lookup(%q) is nil", "home.html")
	}
}
