package vodrole

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p ShowPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestShowDocumentShell locks the default theme document shell: a standalone
// HTML document with the default theme language and the mobile viewport meta,
// inherited from the v11 default base layout.
func TestShowDocumentShell(t *testing.T) {
	got := render(t, ShowPage{
		Title: "某剧 角色 - 默认站",
		Vod:   Vod{ID: 1, Name: "某剧"},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default theme document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="viewport" content="width=device-width, initial-scale=1.0">`) {
		t.Errorf("default theme viewport meta missing:\n%s", got)
	}
	if !strings.Contains(got, `class="vod-role-body"`) {
		t.Errorf("default theme vod/role body class missing:\n%s", got)
	}
}

// TestShowNoJSFirstScreen asserts the page is a standalone document whose
// title, SEO metadata and role list are server-rendered and escaped, with no
// <script> dependency at all.
func TestShowNoJSFirstScreen(t *testing.T) {
	got := render(t, ShowPage{
		Title:       "某剧 角色 - 默认站",
		Description: "合成描述",
		Canonical:   "https://example.test/vod/role/1",
		Robots:      "index,follow",
		Vod:         Vod{ID: 1, Name: "某剧", URL: "/vod/1.html"},
		Total:       3,
		Roles: []Role{
			{ID: 10, Name: "张三", Pic: "/pic/10.jpg"},
			{ID: 11, Name: "李四", ActorName: "王五"},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	if !strings.Contains(got, "<title>某剧 角色 - 默认站</title>") {
		t.Errorf("document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/vod/role/1">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}

	// Heading: <a>{vod.name}</a> <span>角色（</span>{total}）
	if !strings.Contains(got, `<a href="/vod/1.html" title="某剧">某剧</a> <span>角色（</span>3）`) {
		t.Errorf("panel heading missing or malformed:\n%s", got)
	}
}

// TestShowRendersRolesEscaped asserts each role is listed server-side with its
// poster, detail link and optional actor caption, escaped and without JS.
func TestShowRendersRolesEscaped(t *testing.T) {
	got := render(t, ShowPage{
		Title: "某剧 角色 - 默认站",
		Vod:   Vod{ID: 1, Name: "某剧"},
		Total: 2,
		Roles: []Role{
			{ID: 10, Name: "张三", Pic: "/pic/10.jpg"},
			{ID: 11, Name: "李四", ActorName: "王五"},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `href="/role/10"`) {
		t.Errorf("role detail link missing:\n%s", got)
	}
	if !strings.Contains(got, `<img src="/pic/10.jpg" alt="张三" loading="lazy">`) {
		t.Errorf("role poster img missing:\n%s", got)
	}
	if !strings.Contains(got, `>张三</a>`) {
		t.Errorf("role name missing:\n%s", got)
	}
	// actor caption: <span> <span>饰</span> 王五</span>
	if !strings.Contains(got, `<span>饰</span> 王五`) {
		t.Errorf("actor caption missing:\n%s", got)
	}
	if !strings.Contains(got, `class="vodlist mac-poster--v"`) {
		t.Errorf("default theme role list class missing:\n%s", got)
	}
	if !strings.Contains(got, `class="vodlist_item"`) {
		t.Errorf("default theme item class missing:\n%s", got)
	}
}

// TestShowXSSEscaping is the negative example: a role name and actor name
// carrying markup are escaped in every context (title attribute, body text),
// never emitted as live HTML.
func TestShowXSSEscaping(t *testing.T) {
	got := render(t, ShowPage{
		Title: "某剧 角色 - 默认站",
		Vod:   Vod{ID: 1, Name: `剧 <b>危险</b> & 续`},
		Roles: []Role{
			{ID: 10, Name: `<script>alert(1)</script>`, ActorName: `<img src=x onerror=alert(2)>`},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script>alert") {
		t.Errorf("role name markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "<img src=x") {
		t.Errorf("actor name markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `title="&lt;script&gt;alert(1)&lt;/script&gt;"`) {
		t.Errorf("escaped role name missing from title attribute:\n%s", got)
	}
	if !strings.Contains(got, `&lt;script&gt;alert(1)&lt;/script&gt;`) {
		t.Errorf("escaped role name missing from body text:\n%s", got)
	}
	if !strings.Contains(got, "&lt;img src=x onerror=alert(2)&gt;") {
		t.Errorf("escaped actor name missing:\n%s", got)
	}
	if !strings.Contains(got, "剧 &lt;b&gt;危险&lt;/b&gt; &amp; 续") {
		t.Errorf("escaped vod name missing from heading:\n%s", got)
	}
}

// TestShowEmptyState asserts the server-rendered empty placeholder appears when
// the role list has no items, still without JavaScript and without any item.
func TestShowEmptyState(t *testing.T) {
	got := render(t, ShowPage{Title: "某剧 角色 - 默认站", Vod: Vod{ID: 1, Name: "某剧"}})

	if !strings.Contains(got, "暂无角色~~") {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "vodlist_item") {
		t.Errorf("empty list must not render any item:\n%s", got)
	}
}

// TestShowMissingDataEmptyState is the negative example for missing data: a
// model with no roles and an empty vod name still renders a valid, escaped
// document (the degenerate model must not panic or emit broken HTML).
func TestShowMissingDataEmptyState(t *testing.T) {
	got := render(t, ShowPage{})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, "暂无角色~~") {
		t.Errorf("empty-list placeholder missing on degenerate model:\n%s", got)
	}
	if !strings.Contains(got, "<title>角色</title>") {
		t.Errorf("fallback title missing on degenerate model:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("degenerate first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestShowTitleFallback asserts the v11 title block `{vod.name} 角色 - {site.name}`
// is reconstructed when Title is empty, and degrades to "角色" when both the
// vod name and site name are missing.
func TestShowTitleFallback(t *testing.T) {
	withVod := render(t, ShowPage{SiteName: "默认站", Vod: Vod{ID: 1, Name: "某剧"}})
	if !strings.Contains(withVod, "<title>某剧 角色 - 默认站</title>") {
		t.Errorf("title block fallback missing:\n%s", withVod)
	}

	bare := render(t, ShowPage{})
	if !strings.Contains(bare, "<title>角色</title>") {
		t.Errorf("bare title fallback missing:\n%s", bare)
	}
}

// TestShowLinkEscaping asserts URLs are context-escaped and unsafe schemes are
// neutralized by html/template (never emitted as executable javascript:).
func TestShowLinkEscaping(t *testing.T) {
	got := render(t, ShowPage{
		Title:     "某剧 角色 - 默认站",
		Canonical: "https://example.test/vod/role/1?a=1&b=2",
		Vod:       Vod{ID: 1, Name: "某剧", URL: "/vod/1?x=1&y=2"},
		Roles: []Role{
			{ID: 10, Name: "安全", Pic: "javascript:alert(1)"},
		},
	})

	if !strings.Contains(got, `href="https://example.test/vod/role/1?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in vod href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestShowTemplateName locks the lookup name: ParseFS names the template by its
// base name ("show.html"), which is the exact value the page API must put in
// the template name once the render embed glob includes templates/default/
// vod_role/*. A rename here breaks the lookup.
func TestShowTemplateName(t *testing.T) {
	if showTmpl.Name() != "show.html" {
		t.Errorf("template base name = %q, want %q", showTmpl.Name(), "show.html")
	}
	if showTmpl.Lookup("show.html") == nil {
		t.Errorf("Lookup(%q) is nil", "show.html")
	}
}

// TestShowPageJSONContract locks the wire shape the internal page API must
// produce for the default theme /vod/role page: exact field names, declaration
// order and the reused shell fields.
func TestShowPageJSONContract(t *testing.T) {
	p := ShowPage{
		SiteName:    "默认站",
		Title:       "某剧 角色 - 默认站",
		Description: "示例描述",
		Canonical:   "https://example.test/vod/role/1",
		Robots:      "index,follow",
		Vod:         Vod{ID: 1, Name: "某剧", URL: "/vod/1.html"},
		Total:       2,
		Roles: []Role{
			{ID: 10, Name: "张三", Pic: "/pic/10.jpg", ActorName: "李四"},
		},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"默认站","title":"某剧 角色 - 默认站","description":"示例描述","canonical":"https://example.test/vod/role/1","robots":"index,follow","vod":{"id":1,"name":"某剧","url":"/vod/1.html"},"total":2,"roles":[{"id":10,"name":"张三","pic":"/pic/10.jpg","actor_name":"李四"}]}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back ShowPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestRenderRoleAlternates locks the hreflang alternates on the role page.
func TestRenderRoleAlternates(t *testing.T) {
	got := render(t, ShowPage{
		SiteName:   "默认站",
		Vod:        Vod{ID: 1, Name: "影片"},
		Alternates: []Alternate{{Lang: "zh-Hans", Href: "https://example.test/vod/role/1.html"}, {Lang: "en", Href: "https://example.test/en/vod/role/1.html"}},
	})
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="https://example.test/vod/role/1.html">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="https://example.test/en/vod/role/1.html">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
}
