package role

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

// TestRenderRoleIndexNoJSFirstScreen locks the default theme role index first
// screen: a standalone document whose title, keywords, description, canonical
// and robots are server-rendered and escaped, with no <script>, a 角色 <h1>
// and the two v11 filter/sort testids.
func TestRenderRoleIndexNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "默认站",
		Title:       `合成 <角色> "标题" & 详情`,
		Keywords:    "电影角色,电视剧角色,词&语",
		Description: "角色人物介绍 <meta>",
		Canonical:   "https://example.test/role",
		Robots:      "index,follow",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escapedTitle = "合成 &lt;角色&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escapedTitle+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `content="电影角色,电视剧角色,词&amp;语"`) {
		t.Errorf("escaped keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `content="角色人物介绍 &lt;meta&gt;"`) {
		t.Errorf("escaped description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/role"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `content="index,follow"`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="title">`) || !strings.Contains(got, "角色") {
		t.Errorf("角色 heading missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `data-testid="role-letter-filter"`) {
		t.Errorf("role letter filter testid missing:\n%s", got)
	}
	if !strings.Contains(got, `data-testid="role-sort-switch"`) {
		t.Errorf("role sort switch testid missing:\n%s", got)
	}
	if !strings.Contains(got, "默认站") {
		t.Errorf("site name missing from brand link:\n%s", got)
	}
	if strings.Contains(got, "<角色>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
}

// TestDocumentTitleFallback locks the v11 title rule (issue #595):
// `seo.role.name [- 第N页] - site.name`, with seo.role.name defaulting to
// "角色首页".
func TestDocumentTitleFallback(t *testing.T) {
	if got := (Page{Title: "角色 - 默认站", SiteName: "默认站"}).DocumentTitle(); got != "角色 - 默认站" {
		t.Errorf("explicit title not preserved: %q", got)
	}
	if got := (Page{SiteName: "默认站"}).DocumentTitle(); got != "角色首页 - 默认站" {
		t.Errorf("fallback title = %q, want %q", got, "角色首页 - 默认站")
	}
	if got := (Page{}).DocumentTitle(); got != "角色首页" {
		t.Errorf("bare fallback title = %q, want %q", got, "角色首页")
	}
	if got := (Page{SiteName: "默认站", Pager: Pager{Page: 2}}).DocumentTitle(); got != "角色首页 - 第2页 - 默认站" {
		t.Errorf("page-2 title = %q, want %q", got, "角色首页 - 第2页 - 默认站")
	}
}

// TestLettersLockV11Values locks the 27 v11 letter filter buckets (A–Z + 0-9).
func TestLettersLockV11Values(t *testing.T) {
	ls := (Page{}).Letters()
	if len(ls) != 27 {
		t.Fatalf("letter count = %d, want 27", len(ls))
	}
	if ls[0] != "A" || ls[25] != "Z" || ls[26] != "0-9" {
		t.Errorf("letter buckets not verbatim: first=%q last=%q tail=%q", ls[0], ls[25], ls[26])
	}
}

// TestRenderRoleIndexLetterFilter locks the server-rendered letter filter:
// the 全部 reset link drops only letter while preserving other selections; a
// selected letter is highlighted and other selections are preserved with
// escaped query strings.
func TestRenderRoleIndexLetterFilter(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Base:     "/role",
		Query:    map[string]string{"letter": "A", "by": "hits"},
	})

	if !strings.Contains(got, `<span class="text_muted">字母</span>`) {
		t.Errorf("letter filter label missing:\n%s", got)
	}
	// letter=A is the current selection: highlighted with escaped URL.
	if !strings.Contains(got, `<li class="hl"><a href="/role?by=hits&amp;letter=A">A</a></li>`) {
		t.Errorf("selected letter not highlighted with escaped URL:\n%s", got)
	}
	// The 全部 link drops letter but keeps by=hits.
	if !strings.Contains(got, `<a href="/role?by=hits">全部</a>`) {
		t.Errorf("letter 全部 reset link must preserve by=hits:\n%s", got)
	}
	// A non-selected letter value drops letter and re-adds letter=B, keeping
	// by=hits.
	if !strings.Contains(got, `href="/role?by=hits&amp;letter=B"`) {
		t.Errorf("letter value link must add letter=B while preserving by=hits:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderRoleIndexSortSwitch locks the v11 更新时间/人气热度 sort switch:
// `_q.by` defaults to time, the active option is highlighted, and the links
// preserve the letter selection while overriding by.
func TestRenderRoleIndexSortSwitch(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Base:     "/role",
		Query:    map[string]string{"letter": "0-9", "by": "hits"},
	})

	if !strings.Contains(got, "更新时间") || !strings.Contains(got, "人气热度") {
		t.Errorf("sort switch labels missing:\n%s", got)
	}
	if !strings.Contains(got, `<li class="hl_fl"><a href="/role?by=hits&amp;letter=0-9">人气热度</a></li>`) {
		t.Errorf("active hits sort not highlighted with preserved letter:\n%s", got)
	}
	if !strings.Contains(got, `href="/role?by=time&amp;letter=0-9"`) {
		t.Errorf("time sort link must preserve letter=0-9:\n%s", got)
	}

	// Default: no by → time is active and the time link carries only letter.
	def := render(t, Page{SiteName: "默认站", Base: "/role", Query: map[string]string{"letter": "A"}})
	if !strings.Contains(def, `<li class="hl_fl"><a href="/role?by=time&amp;letter=A">更新时间</a></li>`) {
		t.Errorf("default sort (time) not highlighted:\n%s", def)
	}
}

// TestRenderRoleIndexGridEscaped asserts the role card grid renders
// server-side: thumb, remarks badge, name and actor_name sub line, escaped,
// with real url_role links and no JavaScript.
func TestRenderRoleIndexGridEscaped(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Items: []Item{
			{Item: page.Item{Title: "叶文洁 <b>危险</b>", URL: "/role/1.html"}, ID: 1, ActorName: "王子文 & 陈瑾", Remarks: "主角", Thumb: "/pic/1.jpg"},
			{Item: page.Item{Title: "罗辑 & 史强", URL: "/role/2.html"}, ID: 2},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "叶文洁 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped item title missing:\n%s", got)
	}
	if !strings.Contains(got, "罗辑 &amp; 史强") {
		t.Errorf("ampersand in item title not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/role/1.html"`) || !strings.Contains(got, `href="/role/2.html"`) {
		t.Errorf("first-screen role links missing:\n%s", got)
	}
	if !strings.Contains(got, `<img src="/pic/1.jpg" alt="叶文洁 &lt;b&gt;危险&lt;/b&gt;" loading="lazy">`) {
		t.Errorf("server-rendered role thumb missing or not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<span class="pic_text">主角</span>`) {
		t.Errorf("role remarks badge missing:\n%s", got)
	}
	if !strings.Contains(got, "王子文 &amp; 陈瑾") {
		t.Errorf("escaped actor_name sub line missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="vodlist_titbox rolelist_title">`) {
		t.Errorf("role title box class missing:\n%s", got)
	}
	if !strings.Contains(got, `class="vodlist vodlist_wi clearfix"`) {
		t.Errorf("role grid class missing:\n%s", got)
	}
}

// TestRenderRoleIndexCardLinkFallback locks the v11 role/index.twig href
// resolution: the explicit URL wins; otherwise url_role(id) (factory default
// /role/{id}.html); "#" when there is no id at all.
func TestRenderRoleIndexCardLinkFallback(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Items: []Item{
			{Item: page.Item{Title: "有链接", URL: "/role/1.html"}, ID: 1},
			{Item: page.Item{Title: "普通", URL: ""}, ID: 43},
			{Item: page.Item{Title: "无ID", URL: ""}},
		},
	})

	if !strings.Contains(got, `href="/role/1.html"`) {
		t.Errorf("explicit URL must win:\n%s", got)
	}
	if !strings.Contains(got, `href="/role/43.html"`) {
		t.Errorf("id card must fall back to url_role(43):\n%s", got)
	}
	if !strings.Contains(got, `href="#"`) {
		t.Errorf("id-less card must fall back to \"#\":\n%s", got)
	}
}

// TestRenderRoleIndexEmptyState is the missing-data counter-example: an
// itemless page renders the server-side placeholder instead of an empty grid,
// still without JavaScript.
func TestRenderRoleIndexEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Base: "/role"})

	if !strings.Contains(got, `<div class="nodata-img"></div>`) {
		t.Errorf("empty-state nodata-img missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="nodata-txt">暂无数据</p>`) {
		t.Errorf("empty-state text 暂无数据 missing:\n%s", got)
	}
	if strings.Contains(got, "vodlist_item") {
		t.Errorf("no items must render no item rows:\n%s", got)
	}
	if strings.Contains(got, "mac-paging") {
		t.Errorf("pager must be absent when there is no pagination:\n%s", got)
	}
	if strings.Contains(got, `role="alert"`) {
		t.Errorf("empty state must not render the error alert:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}

	custom := render(t, Page{SiteName: "默认站", Base: "/role", EmptyText: "暂无角色，稍后再来看看"})
	if !strings.Contains(custom, `<p class="nodata-txt">暂无角色，稍后再来看看</p>`) {
		t.Errorf("custom empty text missing:\n%s", custom)
	}
}

// TestRenderRoleIndexErrorState asserts the error state takes precedence over
// the grid and the empty state: when Error is set, the page renders a
// controlled error block and never renders cards or a pager, still without
// JavaScript, and the message is escaped.
func TestRenderRoleIndexErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Base:     "/role",
		Error:    `角色列表加载失败 <b>危险</b> & "重试"`,
		Items:    []Item{{Item: page.Item{Title: "叶文洁", URL: "/role/1.html"}, ID: 1}},
		Pager:    Pager{Page: 1, TotalPages: 2},
	})

	if !strings.Contains(got, `<div class="no-data mac-catalog-show__error" role="alert">`) {
		t.Errorf("error-state block missing:\n%s", got)
	}
	if !strings.Contains(got, `角色列表加载失败 &lt;b&gt;危险&lt;/b&gt; &amp; &#34;重试&#34;`) {
		t.Errorf("escaped error message missing:\n%s", got)
	}
	if strings.Contains(got, "vodlist_item") {
		t.Errorf("error page must not render the card grid:\n%s", got)
	}
	if strings.Contains(got, "mac-paging") {
		t.Errorf("error page must not render a pager:\n%s", got)
	}
	if strings.Contains(got, "nodata-img") {
		t.Errorf("error page must not render the empty state:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("error first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="title">`) {
		t.Errorf("error page must keep the heading:\n%s", got)
	}
}

// TestRenderRoleIndexPager locks the v11 pagination.twig pager (empty page
// window): 首页/上一页/下一页/尾页 links and the tips, with the page query
// merged onto the current filter selection and the URL escaped.
func TestRenderRoleIndexPager(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Base:     "/role",
		Query:    map[string]string{"letter": "A", "by": "hits"},
		Pager:    Pager{Page: 3, TotalPages: 10, Total: 100},
		Items:    []Item{{Item: page.Item{Title: "叶文洁", URL: "/role/1.html"}, ID: 1}},
	})

	if !strings.Contains(got, `class="mac-paging"`) {
		t.Errorf("pager missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/role?by=hits&amp;letter=A&amp;page=1">首页</a>`) {
		t.Errorf("first-page link missing or filter not preserved:\n%s", got)
	}
	if !strings.Contains(got, `href="/role?by=hits&amp;letter=A&amp;page=2">上一页</a>`) {
		t.Errorf("prev-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/role?by=hits&amp;letter=A&amp;page=4">下一页</a>`) {
		t.Errorf("next-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/role?by=hits&amp;letter=A&amp;page=10">尾页</a>`) {
		t.Errorf("last-page link missing:\n%s", got)
	}
	if !strings.Contains(got, "第 3 页 / 共 10 页") {
		t.Errorf("page tips missing:\n%s", got)
	}
	// v11 role index passes an empty page-number window: no numbered page links.
	if strings.Contains(got, `<li class="active">`) {
		t.Errorf("role pager must not render a page-number window:\n%s", got)
	}
}

// TestRenderRoleIndexPagerDisabledEdges asserts first/prev are marked disabled
// on page 1 and next/last on the final page, matching v11 btns_disad.
func TestRenderRoleIndexPagerDisabledEdges(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Base:     "/role",
		Query:    map[string]string{"letter": "A"},
		Pager:    Pager{Page: 1, TotalPages: 5, Total: 50},
		Items:    []Item{{Item: page.Item{Title: "叶文洁", URL: "/role/1.html"}, ID: 1}},
	})

	if !strings.Contains(got, `href="/role?letter=A&amp;page=1" class="btns_disad">首页</a>`) {
		t.Errorf("first-page link must be disabled on page 1:\n%s", got)
	}
	if !strings.Contains(got, `href="/role?letter=A&amp;page=1" class="btns_disad">上一页</a>`) {
		t.Errorf("prev link must be disabled on page 1:\n%s", got)
	}
	if strings.Contains(got, `class="btns_disad">下一页`) {
		t.Errorf("next link must not be disabled on page 1:\n%s", got)
	}

	last := render(t, Page{
		SiteName: "默认站",
		Base:     "/role",
		Pager:    Pager{Page: 5, TotalPages: 5, Total: 50},
		Items:    []Item{{Item: page.Item{Title: "叶文洁", URL: "/role/1.html"}, ID: 1}},
	})
	if !strings.Contains(last, `href="/role?page=5" class="btns_disad">下一页</a>`) {
		t.Errorf("next link must be disabled on the last page:\n%s", last)
	}
	if !strings.Contains(last, `href="/role?page=5" class="btns_disad">尾页</a>`) {
		t.Errorf("last-page link must be disabled on the last page:\n%s", last)
	}
}

// TestRenderRoleIndexLinkEscaping asserts URLs are context-escaped and unsafe
// schemes are neutralized by html/template (never emitted as javascript:).
func TestRenderRoleIndexLinkEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "默认站",
		Canonical: "https://example.test/?a=1&b=2",
		Base:      "/role",
		Query:     map[string]string{"letter": "A", "by": "hits"},
		Items: []Item{
			{Item: page.Item{Title: "带参数", URL: "/role/1?x=1&y=2"}, ID: 1},
			{Item: page.Item{Title: "危险协议", URL: "javascript:alert(1)"}, ID: 2},
		},
	})

	if !strings.Contains(got, `href="https://example.test/?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/role/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderRoleIndexTemplateName locks the lookup name: ParseFS names the
// template by its base name ("index.html"), the name the shared renderer must
// dispatch to once the embed glob includes templates/default/role/*.
func TestRenderRoleIndexTemplateName(t *testing.T) {
	if indexTmpl.Name() != "index.html" {
		t.Errorf("template base name = %q, want %q", indexTmpl.Name(), "index.html")
	}
	if indexTmpl.Lookup("index.html") == nil {
		t.Errorf("Lookup(%q) is nil", "index.html")
	}
}

// TestItemReusesPageItem locks the model reuse requirement: the role index
// item embeds the shared page.Item so its Title/URL semantics come from the
// existing shared model rather than a parallel copy.
func TestItemReusesPageItem(t *testing.T) {
	it := Item{Item: page.Item{Title: "叶文洁", URL: "/role/1.html"}, ID: 1, ActorName: "王子文", Thumb: "/pic/1.jpg", Remarks: "主角"}

	if it.Title != "叶文洁" || it.URL != "/role/1.html" {
		t.Errorf("promoted page.Item Title/URL not visible: %+v", it)
	}

	b, err := json.Marshal(it)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"title":"叶文洁","url":"/role/1.html","id":1,"actor_name":"王子文","thumb":"/pic/1.jpg","remarks":"主角"}`
	if string(b) != want {
		t.Errorf("embedded page.Item must flatten to title/url:\n got: %s\nwant: %s", b, want)
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for role pages must populate, and that it round
// trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		SiteName:    "默认站",
		Title:       "角色首页 - 默认站",
		Keywords:    "电影角色,电视剧角色",
		Description: "角色人物介绍",
		Canonical:   "https://example.test/role",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Base:        "/role",
		Query:       map[string]string{"letter": "A", "by": "time"},
		Items: []Item{
			{Item: page.Item{Title: "叶文洁", URL: "/role/1.html"}, ID: 1, ActorName: "王子文", Thumb: "/pic/1.jpg", Remarks: "主角"},
		},
		Pager:     Pager{Page: 1, TotalPages: 3, Total: 25},
		EmptyText: "暂无数据",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestRenderRoleIndexAlternates locks the hreflang alternates (v11
// page.alternates) rendered as escaped <link rel="alternate"> entries, absent
// when the page carries none.
func TestRenderRoleIndexAlternates(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "https://example.test/role?letter=A"},
			{Lang: "en", Href: "https://example.test/en/role"},
		},
	})

	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="https://example.test/role?letter=A">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="https://example.test/en/role">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}

	bare := render(t, Page{SiteName: "默认站"})
	if strings.Contains(bare, `rel="alternate"`) {
		t.Errorf("alternates must be absent when none are supplied:\n%s", bare)
	}
}
