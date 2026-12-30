package vodshow

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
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
	got := render(t, ShowPage{Title: "影片 - 默认站", TypeName: "影片"})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default theme document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="viewport" content="width=device-width, initial-scale=1.0">`) {
		t.Errorf("default theme viewport meta missing:\n%s", got)
	}
	if !strings.Contains(got, `class="vod-show-body"`) {
		t.Errorf("default theme vod/show body class missing:\n%s", got)
	}
}

// TestShowNoJSFirstScreen asserts the page is a standalone document whose
// title, SEO metadata and movie grid are server-rendered and escaped, with no
// <script> dependency at all.
func TestShowNoJSFirstScreen(t *testing.T) {
	got := render(t, ShowPage{
		Title:       `合成 <影片> "标题" & 详情`,
		Description: "合成描述",
		Keywords:    "电影,动作",
		Canonical:   "https://example.test/vod/show",
		Robots:      "index,follow",
		TypeName:    "影片",
		Total:       12,
		Data: page.Data{
			Items: []page.Item{{Title: "第一集", URL: "/vod/1.html"}},
		},
	})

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
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="电影,动作">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/vod/show"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="mac-catalog-show__title">影片</h1>`) {
		t.Errorf("movie channel heading missing:\n%s", got)
	}
	if !strings.Contains(got, "共有 12 个影片") {
		t.Errorf("total count missing:\n%s", got)
	}
}

// TestShowRendersGridEscaped asserts each movie item is listed server-side,
// escaped, with its detail link, and no JavaScript.
func TestShowRendersGridEscaped(t *testing.T) {
	got := render(t, ShowPage{
		Title:    "影片 - 默认站",
		TypeName: "影片",
		Data: page.Data{
			Items: []page.Item{
				{Title: "第一集 <b>危险</b>", URL: "/vod/1.html"},
				{Title: "第二集 & 续集", URL: "/vod/2.html"},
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
	if !strings.Contains(got, `href="/vod/1.html"`) {
		t.Errorf("first-screen item link missing:\n%s", got)
	}
	if !strings.Contains(got, `class="vodlist mac-catalog-show__grid vod-show-grid"`) {
		t.Errorf("default theme grid list class missing:\n%s", got)
	}
	if !strings.Contains(got, `class="vodlist_item vod-show-item"`) {
		t.Errorf("default theme item class missing:\n%s", got)
	}
}

// TestShowEmptyState asserts the server-rendered empty placeholder appears when
// the grid has no items, still without JavaScript.
func TestShowEmptyState(t *testing.T) {
	got := render(t, ShowPage{Title: "影片 - 默认站", TypeName: "影片"})

	if !strings.Contains(got, "暂无内容~~") {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "vodlist_item") {
		t.Errorf("empty grid must not render any item:\n%s", got)
	}
}

// TestShowErrorState asserts the server-rendered load-failure message appears
// when the page model carries an error, still without JavaScript and without
// any item row.
func TestShowErrorState(t *testing.T) {
	got := render(t, ShowPage{
		Title:    "影片 - 默认站",
		TypeName: "影片",
		Error:    "加载失败，请稍后重试",
		Data: page.Data{
			Items: []page.Item{{Title: "第一集", URL: "/vod/1.html"}},
		},
	})

	if !strings.Contains(got, "加载失败，请稍后重试") {
		t.Errorf("error message missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mac-catalog-show__error"`) {
		t.Errorf("error state wrapper missing:\n%s", got)
	}
	if !strings.Contains(got, `role="alert"`) {
		t.Errorf("error state role=alert missing:\n%s", got)
	}
	// Error state must suppress both the item grid and the empty placeholder.
	if strings.Contains(got, "vodlist_item") {
		t.Errorf("error state must not render item rows:\n%s", got)
	}
	if strings.Contains(got, "暂无内容~~") {
		t.Errorf("error state must not render the empty placeholder:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("error first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestShowErrorStateEscaped asserts the load-failure message is escaped, so an
// error string that carries markup cannot inject HTML (XSS counter-example).
func TestShowErrorStateEscaped(t *testing.T) {
	got := render(t, ShowPage{
		Title:    "影片 - 默认站",
		TypeName: "影片",
		Error:    `加载失败 <b>请重试</b> & "刷新"`,
	})

	if strings.Contains(got, "<b>请重试</b>") {
		t.Errorf("error message markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "加载失败 &lt;b&gt;请重试&lt;/b&gt; &amp; &#34;刷新&#34;") {
		t.Errorf("escaped error message missing:\n%s", got)
	}
}

// TestShowPager asserts prev/next render server-side with rel hints and
// ampersand escaping, plus the page tips, and that the pager is empty when
// neither prev/next nor multiple pages are present.
func TestShowPager(t *testing.T) {
	got := render(t, ShowPage{
		Title:      "影片 - 默认站",
		TypeName:   "影片",
		Page:       2,
		TotalPages: 3,
		Data: page.Data{
			Prev: "/vod/show?page=1&order=time",
			Next: "/vod/show?page=3&order=time",
		},
	})

	if !strings.Contains(got, `rel="prev" href="/vod/show?page=1&amp;order=time"`) {
		t.Errorf("prev link missing or ampersand unescaped:\n%s", got)
	}
	if !strings.Contains(got, `rel="next" href="/vod/show?page=3&amp;order=time"`) {
		t.Errorf("next link missing or ampersand unescaped:\n%s", got)
	}
	if !strings.Contains(got, "当前 第 2 页 / 共有 3 页") {
		t.Errorf("page tips missing:\n%s", got)
	}

	empty := render(t, ShowPage{Title: "影片 - 默认站", TypeName: "影片"})
	if strings.Contains(empty, "mac-paging__prev") || strings.Contains(empty, "mac-paging__next") {
		t.Errorf("pager should be empty without prev/next:\n%s", empty)
	}
	if strings.Contains(empty, "page_tips") {
		t.Errorf("page tips should be empty with a single page:\n%s", empty)
	}
}

// TestShowPageDefaultsToPageOne asserts a zero Page resolves to page 1 in the
// rendered tips, matching v11's `pagination.page ?? 1`.
func TestShowPageDefaultsToPageOne(t *testing.T) {
	got := render(t, ShowPage{Title: "影片 - 默认站", TypeName: "影片", TotalPages: 5})
	if !strings.Contains(got, "当前 第 1 页 / 共有 5 页") {
		t.Errorf("zero Page must resolve to page 1:\n%s", got)
	}
}

// TestShowLinkEscaping asserts URLs are context-escaped and unsafe schemes are
// neutralized by html/template (never emitted as executable javascript:).
func TestShowLinkEscaping(t *testing.T) {
	got := render(t, ShowPage{
		Title:     "影片 - 默认站",
		TypeName:  "影片",
		Canonical: "https://example.test/vod/show?a=1&b=2",
		Data: page.Data{
			Items: []page.Item{
				{Title: "带参数", URL: "/vod/1?x=1&y=2"},
				{Title: "危险协议", URL: "javascript:alert(1)"},
			},
		},
	})

	if !strings.Contains(got, `href="https://example.test/vod/show?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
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
// vod_show/*. A rename here breaks the lookup.
func TestShowTemplateName(t *testing.T) {
	if showTmpl.Name() != "show.html" {
		t.Errorf("template base name = %q, want %q", showTmpl.Name(), "show.html")
	}
	if showTmpl.Lookup("show.html") == nil {
		t.Errorf("Lookup(%q) is nil", "show.html")
	}
}

// TestShowPageJSONContract locks the wire shape the internal page API must
// produce for the default theme /vod/show page: exact field names, declaration
// order and the reused page.Data list/pager shape.
func TestShowPageJSONContract(t *testing.T) {
	p := ShowPage{
		Title:       "影片 - 默认站",
		Description: "示例描述",
		Keywords:    "电影,动作",
		Canonical:   "https://example.test/vod/show",
		Robots:      "index,follow",
		TypeName:    "影片",
		Total:       12,
		Page:        2,
		TotalPages:  3,
		Data: page.Data{
			Items: []page.Item{{Title: "第一集", URL: "/vod/1.html"}},
			Prev:  "/vod/show?page=1",
			Next:  "/vod/show?page=3",
		},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"title":"影片 - 默认站","description":"示例描述","keywords":"电影,动作","canonical":"https://example.test/vod/show","robots":"index,follow","type_name":"影片","total":12,"page":2,"total_pages":3,"data":{"items":[{"title":"第一集","url":"/vod/1.html"}],"prev":"/vod/show?page=1","next":"/vod/show?page=3"}}`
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

// TestShowPageJSONContractWithError locks the wire shape of the error state:
// the error message is a top-level "error" field, omitted when empty, and it
// round-trips losslessly.
func TestShowPageJSONContractWithError(t *testing.T) {
	p := ShowPage{
		Title:    "影片 - 默认站",
		TypeName: "影片",
		Error:    "加载失败，请稍后重试",
		Data:     page.Data{},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"title":"影片 - 默认站","error":"加载失败，请稍后重试","type_name":"影片","data":{}}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back ShowPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if back.Error != "加载失败，请稍后重试" {
		t.Errorf("error field round-trip mismatch: %q", back.Error)
	}
}

// TestRenderShowAlternates locks the hreflang alternates on the show page.
func TestRenderShowAlternates(t *testing.T) {
	got := render(t, ShowPage{
		Title:      "电影",
		Alternates: []Alternate{{Lang: "zh-Hans", Href: "https://example.test/vod/show"}, {Lang: "en", Href: "https://example.test/en/vod/show"}},
	})
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="https://example.test/vod/show">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="https://example.test/en/vod/show">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
}
