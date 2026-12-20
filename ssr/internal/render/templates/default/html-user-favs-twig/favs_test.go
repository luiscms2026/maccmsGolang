package userfavs

import (
	"encoding/json"
	"reflect"
	"strconv"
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

// sampleRecord returns a representative v11 type=2 favorite record.
func sampleRecord() Record {
	return Record{
		ID: 7, Mid: 1, Type: 2, Rid: 1001, Sid: 0, Nid: 0,
		Position: 0, Duration: 0, Percent: 0, Finished: false,
		CreatedAt: "2026-12-18 10:00:00",
	}
}

// TestRenderNoJSFirstScreen locks the default theme 我的收藏 document shell: a
// standalone HTML document with the resolved title, the member-center shell,
// the mid filter tabs, the data-mac-user-ulog mount, the records island, the
// bulk action bar and no canonical link.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Title:    "我的收藏 - 默认站",
		Nav:      []page.Item{{Title: "我的资料", URL: "/user/info"}},
		Records:  Records{Items: []Record{sampleRecord()}, Total: 1, Page: 1, PerPage: 20},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	noCanonical(t, got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>我的收藏 - 默认站</title>`) {
		t.Errorf("resolved title missing:\n%s", got)
	}
	if !strings.Contains(got, `class="page-user-favs"`) {
		t.Errorf("page body class missing:\n%s", got)
	}
	if !strings.Contains(got, `class="member-wrap member-wrap-bg"`) {
		t.Errorf("member-center shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2>我的收藏</h2>`) {
		t.Errorf("content heading missing:\n%s", got)
	}

	// data-mac-user-ulog mount attributes (v11 favs.twig verbatim).
	for _, attr := range []string{
		`data-mac-user-ulog`,
		`data-api-base="/api"`,
		`data-ulog-del-ico="/theme/default/images/plog/plog-del-ico.png"`,
		`data-ulog-type="2"`,
		`data-page="favs"`,
		`data-is-guest="0"`,
		`data-url-login="/user/login"`,
	} {
		if !strings.Contains(got, attr) {
			t.Errorf("ulog mount attribute %q missing:\n%s", attr, got)
		}
	}

	// Filter tabs (data-mid drives the client filter).
	for _, tab := range []struct{ href, mid, label string }{
		{`href="/user/favs" data-mid="0"`, "0", "全部"},
		{`href="/user/favs?mid=1" data-mid="1"`, "1", "视频"},
		{`href="/user/favs?mid=2" data-mid="2"`, "2", "文章"},
		{`href="/user/favs?mid=3" data-mid="3"`, "3", "专题"},
		{`href="/user/favs?mid=12" data-mid="12"`, "12", "漫画"},
	} {
		if !strings.Contains(got, tab.href) {
			t.Errorf("filter tab %q missing:\n%s", tab.href, got)
		}
		if !strings.Contains(got, tab.label) {
			t.Errorf("filter tab label %q missing:\n%s", tab.label, got)
		}
	}

	// Bulk action bar (select/delete/clear, inert without JS).
	for _, id := range []string{`id="btnClear"`, `id="btnDel"`, `id="btnClear2"`, `class="mac-ulog-cb-all"`, `class="mac-ulog-cb-other"`} {
		if !strings.Contains(got, id) {
			t.Errorf("bulk action %q missing:\n%s", id, got)
		}
	}

	if !strings.Contains(got, `<ul class="data__list clearfix"></ul>`) {
		t.Errorf("empty JS-populated list missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mac-ulog-loading muted"`) || !strings.Contains(got, "加载中~") {
		t.Errorf("loading hint missing:\n%s", got)
	}
	if !strings.Contains(got, `<script src="/theme/default/js/user-records-api.js"></script>`) {
		t.Errorf("user-records-api.js script missing:\n%s", got)
	}

	// Navigation links stay server-rendered and navigable without JS.
	if !strings.Contains(got, `href="/user/index"`) {
		t.Errorf("mobile back-to-member-center link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/info"`) {
		t.Errorf("left-nav link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/logout"`) {
		t.Errorf("logout link missing:\n%s", got)
	}
}

// TestRenderRecordsJSON locks the data-records-json island: the records envelope
// is embedded verbatim ({items,total,page,per_page}) and a single page renders
// no pager navigation.
func TestRenderRecordsJSON(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Records:  Records{Items: []Record{sampleRecord()}, Total: 1, Page: 1, PerPage: 20},
	})

	const island = `<script type="application/json" data-records-json>{"items":[{"id":7,"mid":1,"type":2,"rid":1001,"sid":0,"nid":0,"position":0,"duration":0,"percent":0,"finished":false,"created_at":"2026-12-18 10:00:00"}],"total":1,"page":1,"per_page":20}</script>`
	if !strings.Contains(got, island) {
		t.Errorf("records island mismatch:\n%s", got)
	}
	if strings.Contains(got, `class="page text-center cleafix"`) || strings.Contains(got, "首页") {
		t.Errorf("single page must not render pager navigation:\n%s", got)
	}
}

// TestRenderRecordsJSONScriptBreakout locks the island escaping: json.Marshal's
// default HTML escaping turns < into \u003c, so a record string containing
// "</script>" cannot close the island early.
func TestRenderRecordsJSONScriptBreakout(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Records: Records{
			Items: []Record{{
				ID: 1, Mid: 1, Type: 2, Rid: 1,
				CreatedAt: "2026-12-18 </script><script>alert(1)</script>",
			}},
			Total: 1, Page: 1, PerPage: 20,
		},
	})

	// Exactly two </script> markers: the records island and the script src.
	if n := strings.Count(got, "</script>"); n != 2 {
		t.Errorf("script island broken out: got %d </script> markers, want 2:\n%s", n, got)
	}
	if strings.Contains(got, "<script>alert(1)</script>") {
		t.Errorf("injected script emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, `\u003c/script\u003e`) {
		t.Errorf("record < was not HTML-escaped to \\u003c:\n%s", got)
	}
}

// TestRenderEmptyState asserts an empty favorites envelope renders the
// data-records-json island with items:[] (never null) and no pager, still with
// the loading hint.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})

	if !strings.Contains(got, `data-records-json>{"items":[],"total":0,"page":0,"per_page":0}</script>`) {
		t.Errorf("empty records island mismatch:\n%s", got)
	}
	if strings.Contains(got, "首页") || strings.Contains(got, "尾页") {
		t.Errorf("empty page must not render the member pager:\n%s", got)
	}
	if !strings.Contains(got, "加载中~") {
		t.Errorf("loading hint missing:\n%s", got)
	}
	noCanonical(t, got)
}

// TestRenderPager asserts the member-center pager renders 首页/上一页/页码/
// 下一页/尾页 server-side with no-JS hrefs and marks the current page active.
func TestRenderPager(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Records:  Records{Items: []Record{sampleRecord()}, Total: 100, Page: 3, PerPage: 20}, // TotalPages = 5
	})

	if !strings.Contains(got, `<a href="/user/favs?page=1">首页</a>`) {
		t.Errorf("home link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/user/favs?page=2">上一页</a>`) {
		t.Errorf("prev link missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/user/favs?page=4">下一页</a>`) {
		t.Errorf("next link missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/user/favs?page=5">尾页</a>`) {
		t.Errorf("last link missing:\n%s", got)
	}
	if !strings.Contains(got, `<li class="hidden-xs active"><a href="/user/favs?page=3">3</a></li>`) {
		t.Errorf("current page not marked active:\n%s", got)
	}
	if !strings.Contains(got, `<span class="num btns-disad">3/5</span>`) {
		t.Errorf("cur/count readout missing:\n%s", got)
	}
}

// TestRenderPagerMidPreserved asserts the pager URL carries the active mid
// filter (v11 pg_url = '/user/favs?' ~ 'mid=' ~ mid ~ '&').
func TestRenderPagerMidPreserved(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		MID:      12,
		Records:  Records{Items: []Record{sampleRecord()}, Total: 100, Page: 2, PerPage: 20},
	})

	if !strings.Contains(got, `<a href="/user/favs?mid=12&amp;page=1">首页</a>`) {
		t.Errorf("mid-preserved home link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/user/favs?mid=12&amp;page=3">下一页</a>`) {
		t.Errorf("mid-preserved next link missing:\n%s", got)
	}
	if strings.Contains(got, `href="/user/favs?page=`) {
		t.Errorf("mid filter dropped from pager URL:\n%s", got)
	}
}

// TestRenderPagerDisabledEdges asserts first/prev are marked disabled on page 1
// and next/last on the final page, faithful to user/_pager.twig.
func TestRenderPagerDisabledEdges(t *testing.T) {
	first := render(t, Page{SiteName: "默认站", Records: Records{Total: 100, Page: 1, PerPage: 20}})
	if !strings.Contains(first, `<a href="/user/favs?page=1" class="btns-disad">首页</a>`) {
		t.Errorf("first-page home link must be disabled:\n%s", first)
	}
	if !strings.Contains(first, `<a href="/user/favs?page=1" class="btns-disad">上一页</a>`) {
		t.Errorf("first-page prev link must be disabled:\n%s", first)
	}

	last := render(t, Page{SiteName: "默认站", Records: Records{Total: 100, Page: 5, PerPage: 20}})
	if !strings.Contains(last, `<a href="/user/favs?page=5" class="btns-disad">下一页</a>`) {
		t.Errorf("last-page next link must be disabled:\n%s", last)
	}
	if !strings.Contains(last, `<a href="/user/favs?page=5" class="btns-disad">尾页</a>`) {
		t.Errorf("last-page last link must be disabled:\n%s", last)
	}
}

// TestRenderEscapesMetadata asserts title, site name, nav labels and URLs are
// context-escaped and unsafe URL schemes are neutralized.
func TestRenderEscapesMetadata(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Title:    `我的 <收藏> "标题" & 详情`,
		Nav: []page.Item{
			{Title: "我的 <b>资料</b>", URL: "/user/info?x=1&y=2"},
			{Title: "危险协议", URL: "javascript:alert(1)"},
		},
		Records: Records{Items: []Record{{ID: 1, Mid: 1, Type: 2, Rid: 1}}, Total: 1, Page: 1, PerPage: 20},
	})

	const escapedTitle = "我的 &lt;收藏&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escapedTitle+"</title>") {
		t.Errorf("escaped title missing:\n%s", got)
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

// TestRenderTitleFallbackEscapesSiteName locks the title fallback: when Title is
// empty the document title falls back to SiteName, still escaped.
func TestRenderTitleFallbackEscapesSiteName(t *testing.T) {
	got := render(t, Page{SiteName: `合成 <站> "名" & 详情`})

	if !strings.Contains(got, "<title>合成 &lt;站&gt; &#34;名&#34; &amp; 详情</title>") {
		t.Errorf("escaped site-name fallback title missing:\n%s", got)
	}
	if strings.Contains(got, "<站>") {
		t.Errorf("raw site-name markup was not escaped:\n%s", got)
	}
}

// TestRecordsPagerMethods locks the pagination arithmetic mirroring v11
// _pager.twig (pg_count = ceil(total/per_page)).
func TestRecordsPagerMethods(t *testing.T) {
	cases := []struct {
		name     string
		r        Records
		total    int
		hasPages bool
		cur      int
		prev     int
		next     int
	}{
		{"zero total", Records{Page: 1, PerPage: 20, Total: 0}, 0, false, 1, 1, 0},
		{"single page", Records{Page: 1, PerPage: 20, Total: 5}, 1, false, 1, 1, 1},
		{"default per page", Records{Page: 1, PerPage: 0, Total: 41}, 0, false, 1, 1, 0},
		{"last page", Records{Page: 3, PerPage: 20, Total: 41}, 3, true, 3, 2, 3},
		{"middle page", Records{Page: 2, PerPage: 20, Total: 41}, 3, true, 2, 1, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.r.TotalPages(); got != tc.total {
				t.Errorf("TotalPages() = %d, want %d", got, tc.total)
			}
			if got := tc.r.HasPages(); got != tc.hasPages {
				t.Errorf("HasPages() = %v, want %v", got, tc.hasPages)
			}
			if got := tc.r.CurrentPage(); got != tc.cur {
				t.Errorf("CurrentPage() = %d, want %d", got, tc.cur)
			}
			if got := tc.r.PrevPage(); got != tc.prev {
				t.Errorf("PrevPage() = %d, want %d", got, tc.prev)
			}
			if got := tc.r.NextPage(); got != tc.next {
				t.Errorf("NextPage() = %d, want %d", got, tc.next)
			}
		})
	}
}

// TestPagerWindow locks the user/_pager.twig window (cur±2, clamped to five
// pages) around a middle page of a long list.
func TestPagerWindow(t *testing.T) {
	p := Records{Page: 5, Total: 200, PerPage: 20} // TotalPages = 10
	if p.TotalPages() != 10 {
		t.Errorf("TotalPages = %d, want 10", p.TotalPages())
	}
	if got := p.Pages(); !reflect.DeepEqual(got, []int{3, 4, 5, 6, 7}) {
		t.Errorf("Pages = %v, want [3 4 5 6 7]", got)
	}

	start := Records{Page: 2, Total: 200, PerPage: 20}
	if got := start.Pages(); !reflect.DeepEqual(got, []int{1, 2, 3, 4, 5}) {
		t.Errorf("start-clamped Pages = %v, want [1 2 3 4 5]", got)
	}
	end := Records{Page: 9, Total: 200, PerPage: 20}
	if got := end.Pages(); !reflect.DeepEqual(got, []int{6, 7, 8, 9, 10}) {
		t.Errorf("end-clamped Pages = %v, want [6 7 8 9 10]", got)
	}
}

// TestPagerZeroValue asserts the zero-value Records reports no pagination and
// clamps the current page to 1.
func TestPagerZeroValue(t *testing.T) {
	var r Records
	if r.HasPages() {
		t.Errorf("zero-value records must not report pages")
	}
	if r.TotalPages() != 0 {
		t.Errorf("TotalPages = %d, want 0", r.TotalPages())
	}
	if r.CurrentPage() != 1 {
		t.Errorf("CurrentPage = %d, want 1", r.CurrentPage())
	}
	if r.Pages() != nil {
		t.Errorf("Pages = %v, want nil", r.Pages())
	}
}

// TestPagerBase locks the v11 pg_url composition: mid=0 yields '/user/favs?'
// and mid>0 yields '/user/favs?mid=N&'.
func TestPagerBase(t *testing.T) {
	if got := (Page{}).PagerBase(); got != "/user/favs?" {
		t.Errorf("PagerBase(mid=0) = %q, want %q", got, "/user/favs?")
	}
	if got := (Page{MID: 12}).PagerBase(); got != "/user/favs?mid=12&" {
		t.Errorf("PagerBase(mid=12) = %q, want %q", got, "/user/favs?mid=12&")
	}
	if got := (Page{MID: 1}).PagerBase(); got != "/user/favs?mid=1&" {
		t.Errorf("PagerBase(mid=1) = %q, want %q", got, "/user/favs?mid=1&")
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for GET /user/favs, and proves the model has no canonical field.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName: "默认站",
		Title:    "我的收藏 - 默认站",
		Lang:     "zh-Hans",
		Nav:      []page.Item{{Title: "我的资料", URL: "/user/info"}},
		Records:  Records{Items: []Record{sampleRecord()}, Total: 1, Page: 1, PerPage: 20},
		MID:      0,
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

// TestRecordJSONShape locks the record item field names/order mirroring v11
// UserRecordService::format() ({id,mid,type,rid,sid,nid,position,duration,
// percent,finished,created_at}).
func TestRecordJSONShape(t *testing.T) {
	it := sampleRecord()
	b, err := json.Marshal(it)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"id":7,"mid":1,"type":2,"rid":1001,"sid":0,"nid":0,"position":0,"duration":0,"percent":0,"finished":false,"created_at":"2026-12-18 10:00:00"}`
	if string(b) != want {
		t.Errorf("record JSON contract mismatch:\n got: %s\nwant: %s", b, want)
	}
}

// TestTemplateName locks the lookup name the render entrypoint uses.
func TestTemplateName(t *testing.T) {
	if templates.Lookup("favs.html") == nil {
		t.Errorf("Lookup(%q) is nil", "favs.html")
	}
}

// TestPagerURLComposition locks the no-JS member pager URL: every link is
// "/user/favs?page=N" when no mid filter is active.
func TestPagerURLComposition(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Records: Records{Page: 2, Total: 100, PerPage: 20}})
	for _, n := range []int{1, 2, 3, 5} {
		if !strings.Contains(got, `href="/user/favs?page=`+strconv.Itoa(n)+`"`) {
			t.Errorf("page %d link missing:\n%s", n, got)
		}
	}
}
