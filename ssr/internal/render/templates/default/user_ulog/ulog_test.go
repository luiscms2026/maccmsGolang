package userulog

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

// assertNoCanonical asserts the member-center page never emits a canonical link.
func assertNoCanonical(t *testing.T, got string) {
	t.Helper()
	if strings.Contains(got, "canonical") {
		t.Errorf("member-center page must not emit page.canonical:\n%s", got)
	}
	if strings.Contains(got, `rel="canonical"`) {
		t.Errorf("member-center page must not emit a canonical link:\n%s", got)
	}
}

// assertNoExecutableScript asserts the only <script> element is the inert
// application/json island (data-records-json): no executable JavaScript is
// present and no javascript: URL is emitted.
func assertNoExecutableScript(t *testing.T, got string) {
	t.Helper()
	if strings.Contains(got, "javascript:") {
		t.Errorf("javascript: URL must never be emitted:\n%s", got)
	}
	// The single script element must be the v11 data-records-json island.
	for _, s := range []string{
		`<script type="application/json" data-records-json>`,
	} {
		if !strings.Contains(got, s) {
			t.Errorf("inert JSON island missing:\n  want: %s\n%s", s, got)
		}
	}
	if c := strings.Count(got, "<script"); c != 1 {
		t.Errorf("expected exactly 1 <script> (the JSON island), got %d:\n%s", c, got)
	}
}

// TestRenderNoJSFirstScreen locks the default theme 我的记录 page shape: a
// standalone HTML document whose title, filter tabs and record list render
// server-side, with no executable JavaScript and no canonical link.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Title:    "我的记录 - 默认站",
		Nav:      []page.Item{{Title: "我的资料", URL: "/user/info"}},
		Items: []UlogItem{
			{ID: 1, Mid: 1, Type: 4, RID: 1001, SID: 1, NID: 2, Position: 120, Duration: 3600, Percent: 3, Finished: false, CreatedAt: "2026-12-18 10:00:00"},
			{ID: 2, Mid: 2, Type: 2, RID: 2001, CreatedAt: "2026-12-17 09:30:00"},
		},
		Total:   2,
		Page:    1,
		PerPage: 20,
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>我的记录 - 默认站</title>`) {
		t.Errorf("resolved title missing:\n%s", got)
	}
	if !strings.Contains(got, `<body class="page-user-ulog">`) {
		t.Errorf("v11 body_attrs class missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 data-lang="ui_5695c0d707" class="mac-plog-page-title">我的记录</h2>`) {
		t.Errorf("content heading missing:\n%s", got)
	}
	if !strings.Contains(got, `data-mac-user-ulog-page data-mid="0" data-type="0"`) {
		t.Errorf("v11 co-right data-mac-user-ulog-page/data-mid/data-type attrs missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mac-ulog-item" data-ulog-id="1"`) {
		t.Errorf("first record item missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="ui_7fcf42edf5">视频</span>`) {
		t.Errorf("row mid name/lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="string_vod_bofang">播放</span>`) {
		t.Errorf("row type name/lang missing:\n%s", got)
	}
	if !strings.Contains(got, "#1001") {
		t.Errorf("row rid missing:\n%s", got)
	}
	if !strings.Contains(got, "2026-12-18 10:00:00") {
		t.Errorf("row created_at missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="string_vod_time">时间：</span>`) {
		t.Errorf("row 时间 label missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/index"`) {
		t.Errorf("mobile back-to-member-center link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/info"`) {
		t.Errorf("left-nav link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/logout"`) {
		t.Errorf("logout link missing:\n%s", got)
	}
	assertNoCanonical(t, got)
	assertNoExecutableScript(t, got)
}

// TestRenderFilterTabs locks the two filter-tab rows: the fixed 全部 tab plus
// the v11-ordered mid/type options, each with its data-lang key, and the
// no-JS query hrefs that preserve the other active filter.
func TestRenderFilterTabs(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})

	// Mid tabs, in v11 order (全部 then 视频/文章/专题/演员).
	for _, want := range []string{
		`<a href="/user/ulog" class="active" data-lang="string_all">全部</a>`,
		`<a href="/user/ulog?mid=1" class="" data-lang="ui_7fcf42edf5">视频</a>`,
		`<a href="/user/ulog?mid=2" class="" data-lang="ui_c75625dccf">文章</a>`,
		`<a href="/user/ulog?mid=3" class="" data-lang="string_topic">专题</a>`,
		`<a href="/user/ulog?mid=8" class="" data-lang="ui_696204cd45">演员</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("mid filter tab missing:\n  want: %s\n%s", want, got)
		}
	}
	// Type tabs, in v11 order (全部 then 浏览/收藏/想看/播放/下载).
	for _, want := range []string{
		`<a href="/user/ulog?type=1" class="" data-lang="string_topic_feed_views">浏览</a>`,
		`<a href="/user/ulog?type=2" class="" data-lang="string_fav">收藏</a>`,
		`<a href="/user/ulog?type=3" class="" data-lang="ui_6b2d91d510">想看</a>`,
		`<a href="/user/ulog?type=4" class="" data-lang="string_vod_bofang">播放</a>`,
		`<a href="/user/ulog?type=5" class="" data-lang="string_play_xz1">下载</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("type filter tab missing:\n  want: %s\n%s", want, got)
		}
	}
}

// TestRenderFilterActiveAndHrefComposition locks the v11 active class and the
// query composition: a mid filter is preserved on the type tabs and vice versa,
// and the active tab is marked.
func TestRenderFilterActiveAndHrefComposition(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Mid: 3, Type: 4})

	// Mid tabs: 专题 active, 全部 link keeps ?type=4, option links keep &type=4.
	for _, want := range []string{
		`<a href="/user/ulog?type=4" class="" data-lang="string_all">全部</a>`,
		`<a href="/user/ulog?mid=3&amp;type=4" class="active" data-lang="string_topic">专题</a>`,
		`<a href="/user/ulog?mid=1&amp;type=4" class="" data-lang="ui_7fcf42edf5">视频</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("mid filter composition missing:\n  want: %s\n%s", want, got)
		}
	}
	// Type tabs: 播放 active, 全部 link keeps ?mid=3, option links keep mid=3&.
	for _, want := range []string{
		`<a href="/user/ulog?mid=3" class="" data-lang="string_all">全部</a>`,
		`<a href="/user/ulog?mid=3&amp;type=4" class="active" data-lang="string_vod_bofang">播放</a>`,
		`<a href="/user/ulog?mid=3&amp;type=2" class="" data-lang="string_fav">收藏</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("type filter composition missing:\n  want: %s\n%s", want, got)
		}
	}
	if !strings.Contains(got, `data-mac-user-ulog-page data-mid="3" data-type="4"`) {
		t.Errorf("data-mid/data-type must carry the active filters:\n%s", got)
	}
}

// TestRenderEscapesContent locks the escaping contract: created_at, title and
// nav labels are escaped once by html/template (no raw markup), and unsafe URL
// schemes in the nav are neutralized.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Title:    `合成 <记录> "标题" & 详情`,
		Nav: []page.Item{
			{Title: "我的 <b>资料</b>", URL: "/user/info?x=1&y=2"},
			{Title: "危险协议", URL: "javascript:alert(1)"},
		},
		Items: []UlogItem{
			{ID: 1, Mid: 1, Type: 4, RID: 1001, CreatedAt: `2026-12-18 <b>10:00</b>`},
		},
	})

	const escaped = "合成 &lt;记录&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if strings.Contains(got, "<b>10:00</b>") {
		t.Errorf("created_at markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "2026-12-18 &lt;b&gt;10:00&lt;/b&gt;") {
		t.Errorf("escaped created_at missing:\n%s", got)
	}
	if strings.Contains(got, "<b>资料</b>") {
		t.Errorf("embedded nav markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "我的 &lt;b&gt;资料&lt;/b&gt;") {
		t.Errorf("escaped nav label missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/info?x=1&amp;y=2"`) {
		t.Errorf("ampersand in nav href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderEmptyState locks the server-side 暂无内容~~ placeholder for a member
// with no records: no rows, no pager, still script-free and without a canonical.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})

	if !strings.Contains(got, "暂无内容~~") {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mac-plog-no-data-li no-data-wrap"`) {
		t.Errorf("empty-state item class missing:\n%s", got)
	}
	if strings.Contains(got, "mac-ulog-item") {
		t.Errorf("empty page must not render record rows:\n%s", got)
	}
	if strings.Contains(got, "上一页") || strings.Contains(got, "下一页") {
		t.Errorf("empty page must not render the member pager:\n%s", got)
	}
	assertNoCanonical(t, got)
	assertNoExecutableScript(t, got)
}

// TestRenderPager locks the v11 ulog prev/next pager: only 上一页/下一页 (no
// page numbers, no 首页/尾页), each preserving the mid/type query prefix, and
// each omitted at its edge.
func TestRenderPager(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Mid:      3,
		Type:     4,
		Page:     2,
		Total:    60,
		PerPage:  20, // TotalPages = 3
	})

	if !strings.Contains(got, `<a href="/user/ulog?mid=3&amp;type=4&amp;page=1" data-lang="string_syy">上一页</a>`) {
		t.Errorf("prev link missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/user/ulog?mid=3&amp;type=4&amp;page=3" data-lang="string_xyy">下一页</a>`) {
		t.Errorf("next link missing or wrong:\n%s", got)
	}
	// The v11 ulog pager never renders page numbers / 首页 / 尾页.
	for _, s := range []string{"首页", "尾页", "num btns-disad"} {
		if strings.Contains(got, s) {
			t.Errorf("ulog pager must not render %q:\n%s", s, got)
		}
	}

	// Page 1 of a multi-page list: no prev, but a next link.
	first := render(t, Page{SiteName: "默认站", Page: 1, Total: 60, PerPage: 20})
	if strings.Contains(first, "上一页") {
		t.Errorf("first page must not render 上一页:\n%s", first)
	}
	if !strings.Contains(first, `<a href="/user/ulog?page=2" data-lang="string_xyy">下一页</a>`) {
		t.Errorf("first-page next link missing:\n%s", first)
	}

	// Last page: no next, but a prev link.
	last := render(t, Page{SiteName: "默认站", Page: 3, Total: 60, PerPage: 20})
	if strings.Contains(last, "下一页") {
		t.Errorf("last page must not render 下一页:\n%s", last)
	}
	if !strings.Contains(last, `<a href="/user/ulog?page=2" data-lang="string_syy">上一页</a>`) {
		t.Errorf("last-page prev link missing:\n%s", last)
	}
}

// TestRecordsJSON locks the v11 data-records-json island: it serializes the
// full records envelope (items/total/page/per_page) and cannot be broken out of
// by a created_at containing "</script>".
func TestRecordsJSON(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Items: []UlogItem{
			{ID: 1, Mid: 1, Type: 4, RID: 1001, SID: 1, NID: 2, Position: 120, Duration: 3600, Percent: 3, Finished: false, CreatedAt: "2026-12-18 10:00:00"},
		},
		Total:   1,
		Page:    1,
		PerPage: 20,
	})

	open := `<script type="application/json" data-records-json>`
	openIdx := strings.Index(got, open)
	if openIdx < 0 {
		t.Fatalf("data-records-json island missing:\n%s", got)
	}
	closeIdx := strings.Index(got[openIdx+len(open):], "</script>")
	if closeIdx < 0 {
		t.Fatalf("data-records-json island unclosed:\n%s", got)
	}
	payload := got[openIdx+len(open) : openIdx+len(open)+closeIdx]

	var env struct {
		Items   []UlogItem `json:"items"`
		Total   int        `json:"total"`
		Page    int        `json:"page"`
		PerPage int        `json:"per_page"`
	}
	if err := json.Unmarshal([]byte(payload), &env); err != nil {
		t.Fatalf("data-records-json payload is not valid JSON: %v\n%s", err, payload)
	}
	if len(env.Items) != 1 || env.Items[0].RID != 1001 || env.Total != 1 || env.Page != 1 || env.PerPage != 20 {
		t.Errorf("records envelope mismatch: %+v\npayload: %s", env, payload)
	}

	// A created_at that would terminate a script island must be neutralized.
	evil := render(t, Page{
		Items: []UlogItem{{ID: 9, Mid: 1, Type: 4, RID: 9, CreatedAt: `</script><script>alert(1)</script>`}},
	})
	if strings.Contains(evil, `</script><script>alert`) {
		t.Errorf("created_at broke out of the JSON island:\n%s", evil)
	}
	if !strings.Contains(evil, `\u003c/script\u003e`) {
		t.Errorf("created_at markup not JSON-escaped in the island:\n%s", evil)
	}
}

// TestEmptyRecordsJSONLocksEmptyArray locks the v11 `records|default({items: []})`
// empty-array shape: a nil Items slice serializes as "items":[] (not null).
func TestEmptyRecordsJSONLocksEmptyArray(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})
	if !strings.Contains(got, `"items":[]`) {
		t.Errorf("empty records must serialize items as []:\n%s", got)
	}
}

// TestUlogItemMirrorsReadModel locks the UlogItem field set to the v11
// UserRecordService::format() output (id/mid/type/rid/sid/nid/position/
// duration/percent/finished/created_at) so the integrator maps the record rows
// 1:1.
func TestUlogItemMirrorsReadModel(t *testing.T) {
	it := UlogItem{ID: 7, Mid: 1, Type: 4, RID: 1001, SID: 1, NID: 2, Position: 120, Duration: 3600, Percent: 3, Finished: false, CreatedAt: "2026-12-18 10:00:00"}
	b, err := json.Marshal(it)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"id":7,"mid":1,"type":4,"rid":1001,"sid":1,"nid":2,"position":120,"duration":3600,"percent":3,"finished":false,"created_at":"2026-12-18 10:00:00"}`
	if string(b) != want {
		t.Errorf("UlogItem marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}
}

// TestItemNameLangHelpers locks the mid/type name/lang whitelist lookups,
// including the empty result for an unknown mid/type (v11 default("") / is
// defined guards).
func TestItemNameLangHelpers(t *testing.T) {
	cases := []struct {
		item    UlogItem
		name    string
		lang    string
		hasLang bool
	}{
		{UlogItem{Mid: 1}, "视频", "ui_7fcf42edf5", true},
		{UlogItem{Mid: 2}, "文章", "ui_c75625dccf", true},
		{UlogItem{Mid: 3}, "专题", "string_topic", true},
		{UlogItem{Mid: 8}, "演员", "ui_696204cd45", true},
		{UlogItem{Mid: 0}, "", "", false},
		{UlogItem{Mid: 99}, "", "", false},
	}
	for _, c := range cases {
		if got := c.item.MidName(); got != c.name {
			t.Errorf("MidName(%d) = %q, want %q", c.item.Mid, got, c.name)
		}
		if got := c.item.MidLang(); got != c.lang {
			t.Errorf("MidLang(%d) = %q, want %q", c.item.Mid, got, c.lang)
		}
		if got := c.item.MidLang() != ""; got != c.hasLang {
			t.Errorf("MidLang(%d) non-empty = %v, want %v", c.item.Mid, got, c.hasLang)
		}
	}

	types := []struct {
		item UlogItem
		name string
		lang string
	}{
		{UlogItem{Type: 1}, "浏览", "string_topic_feed_views"},
		{UlogItem{Type: 2}, "收藏", "string_fav"},
		{UlogItem{Type: 3}, "想看", "ui_6b2d91d510"},
		{UlogItem{Type: 4}, "播放", "string_vod_bofang"},
		{UlogItem{Type: 5}, "下载", "string_play_xz1"},
		{UlogItem{Type: 0}, "", ""},
	}
	for _, c := range types {
		if got := c.item.TypeName(); got != c.name {
			t.Errorf("TypeName(%d) = %q, want %q", c.item.Type, got, c.name)
		}
		if got := c.item.TypeLang(); got != c.lang {
			t.Errorf("TypeLang(%d) = %q, want %q", c.item.Type, got, c.lang)
		}
	}
}

// TestRenderUnknownMidType locks the v11 out-of-whitelist negative case: a row
// whose mid/type are not in the fixed name/lang maps renders empty names with
// no data-lang attribute (v11 `_mid_names[row.mid]|default("")` / `is defined`
// guards), so no i18n key can leak from record data.
func TestRenderUnknownMidType(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Items:    []UlogItem{{ID: 7, Mid: 99, Type: 99, RID: 4242, CreatedAt: "2026-12-18 10:00:00"}},
	})

	// The item still renders, but its mid/type spans are empty with no data-lang.
	if !strings.Contains(got, `class="mac-ulog-item" data-ulog-id="7"`) {
		t.Errorf("out-of-whitelist row must still render:\n%s", got)
	}
	if !strings.Contains(got, `<span></span> <span></span> #4242`) {
		t.Errorf("out-of-whitelist mid/type must render empty names with no data-lang:\n%s", got)
	}
}

// TestTotalPages locks the v11 `_pages` ceil(Total/PerPage) arithmetic and the
// 0 for missing pagination data.
func TestTotalPages(t *testing.T) {
	if got := (Page{Total: 60, PerPage: 20}).TotalPages(); got != 3 {
		t.Errorf("TotalPages = %d, want 3", got)
	}
	if got := (Page{Total: 61, PerPage: 20}).TotalPages(); got != 4 {
		t.Errorf("TotalPages(61/20) = %d, want 4", got)
	}
	if got := (Page{Total: 0, PerPage: 20}).TotalPages(); got != 0 {
		t.Errorf("TotalPages(0) = %d, want 0", got)
	}
	if got := (Page{Total: 60, PerPage: 0}).TotalPages(); got != 0 {
		t.Errorf("TotalPages(per_page=0) = %d, want 0", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for GET /user/ulog, and proves the model has no canonical field.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName: "默认站",
		Title:    "我的记录 - 默认站",
		Lang:     "zh-Hans",
		Nav:      []page.Item{{Title: "我的资料", URL: "/user/info"}},
		Mid:      1,
		Type:     4,
		Items:    []UlogItem{{ID: 1, Mid: 1, Type: 4, RID: 1001, CreatedAt: "2026-12-18 10:00:00"}},
		Total:    1,
		Page:     1,
		PerPage:  20,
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
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestTemplateNames locks the lookup name the render entrypoint uses.
func TestTemplateNames(t *testing.T) {
	if ulogTmpl.Lookup("ulog.html") == nil {
		t.Errorf("Lookup(%q) is nil", "ulog.html")
	}
}
