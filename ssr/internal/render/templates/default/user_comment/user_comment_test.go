package usercomment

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

// TestRenderNoJSFirstScreen asserts the default theme 我的评论 page is a
// standalone HTML document whose title/comment list render server-side, with
// no <script> dependency and no canonical link.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Title:    "我的评论 - 默认站",
		Nav:      []page.Item{{Title: "我的资料", URL: "/user/info"}},
		Comments: []CommentItem{
			{ID: 1, Mid: 1, Rid: 1001, Content: "合成评论一", Status: 1, Up: 2, CreatedAt: "2026-12-18 10:00:00"},
			{ID: 2, Mid: 2, Rid: 2001, PID: 1, Content: "合成评论二", Status: 0, Down: 1, CreatedAt: "2026-12-17 09:30:00"},
		},
		Pager: Pager{Page: 1, Total: 2, PerPage: 20},
	})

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
	if !strings.Contains(got, `<title>我的评论 - 默认站</title>`) {
		t.Errorf("resolved title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2>我的评论</h2>`) {
		t.Errorf("content heading missing:\n%s", got)
	}
	if !strings.Contains(got, `class="comment-list__item" data-id="1"`) {
		t.Errorf("first comment item missing:\n%s", got)
	}
	if !strings.Contains(got, "合成评论一") || !strings.Contains(got, "合成评论二") {
		t.Errorf("comment content missing:\n%s", got)
	}
	if !strings.Contains(got, "2026-12-18 10:00:00") {
		t.Errorf("comment time missing:\n%s", got)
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
}

// TestRenderEscapesContent asserts comment content, title, nav labels and times
// are escaped once by html/template (no double escaping, no raw markup), and
// unsafe URL schemes in the nav are neutralized.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Title:    `合成 <评论> "标题" & 详情`,
		Nav: []page.Item{
			{Title: "我的 <b>资料</b>", URL: "/user/info?x=1&y=2"},
			{Title: "危险协议", URL: "javascript:alert(1)"},
		},
		Comments: []CommentItem{
			{ID: 1, Mid: 1, Rid: 1, Content: `<script>alert("xss")</script> & [em:1]`, Status: 1, CreatedAt: `2026-12-18 <b>10:00</b>`},
		},
	})

	const escaped = "合成 &lt;评论&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if strings.Contains(got, "<script>alert") {
		t.Errorf("comment content markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(&#34;xss&#34;)&lt;/script&gt; &amp; [em:1]") {
		t.Errorf("escaped comment content missing:\n%s", got)
	}
	if strings.Contains(got, `<b>10:00</b>`) {
		t.Errorf("comment time markup was not escaped:\n%s", got)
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

// TestRenderEmptyState asserts a member with no comments renders the
// server-side 暂无评论 placeholder, still without JavaScript and without the
// pager.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})

	if !strings.Contains(got, "暂无评论") {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `class="empty-state"`) {
		t.Errorf("empty-state item class missing:\n%s", got)
	}
	if strings.Contains(got, "comment-list__item") {
		t.Errorf("empty page must not render comment rows:\n%s", got)
	}
	if strings.Contains(got, "首页") || strings.Contains(got, "尾页") {
		t.Errorf("empty page must not render the member pager:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	noCanonical(t, got)
}

// TestRenderPager asserts the member-center pager renders 首页/上一页/页码/
// 下一页/尾页 server-side with no-JS hrefs, marks the current page active and
// the cur/count readout, and is omitted entirely for a single page.
func TestRenderPager(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Pager:    Pager{Page: 3, Total: 100, PerPage: 20}, // TotalPages = 5
	})

	if !strings.Contains(got, `<a href="/user/comment?page=1">首页</a>`) {
		t.Errorf("home link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/user/comment?page=2">上一页</a>`) {
		t.Errorf("prev link missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/user/comment?page=4">下一页</a>`) {
		t.Errorf("next link missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/user/comment?page=5">尾页</a>`) {
		t.Errorf("last link missing:\n%s", got)
	}
	if !strings.Contains(got, `<li class="hidden-xs active"><a href="/user/comment?page=3">3</a></li>`) {
		t.Errorf("current page not marked active:\n%s", got)
	}
	if !strings.Contains(got, `<span class="num btns-disad">3/5</span>`) {
		t.Errorf("cur/count readout missing:\n%s", got)
	}

	// A single-page list renders no pager navigation at all.
	single := render(t, Page{SiteName: "默认站", Pager: Pager{Page: 1, Total: 1, PerPage: 20}})
	for _, s := range []string{"首页", "尾页", "上一页", "下一页", "num btns-disad"} {
		if strings.Contains(single, s) {
			t.Errorf("single-page pager must not render %q:\n%s", s, single)
		}
	}
}

// TestRenderPagerDisabledEdges asserts first/prev are marked disabled on page 1
// and next/last on the final page, faithful to user/_pager.twig.
func TestRenderPagerDisabledEdges(t *testing.T) {
	first := render(t, Page{SiteName: "默认站", Pager: Pager{Page: 1, Total: 100, PerPage: 20}})
	if !strings.Contains(first, `<a href="/user/comment?page=1" class="btns-disad">首页</a>`) {
		t.Errorf("first-page home link must be disabled:\n%s", first)
	}
	if !strings.Contains(first, `<a href="/user/comment?page=1" class="btns-disad">上一页</a>`) {
		t.Errorf("first-page prev link must be disabled:\n%s", first)
	}

	last := render(t, Page{SiteName: "默认站", Pager: Pager{Page: 5, Total: 100, PerPage: 20}})
	if !strings.Contains(last, `<a href="/user/comment?page=5" class="btns-disad">下一页</a>`) {
		t.Errorf("last-page next link must be disabled:\n%s", last)
	}
	if !strings.Contains(last, `<a href="/user/comment?page=5" class="btns-disad">尾页</a>`) {
		t.Errorf("last-page last link must be disabled:\n%s", last)
	}
}

// TestPagerWindow locks the user/_pager.twig window (cur±2, clamped to five
// pages) around a middle page of a long list.
func TestPagerWindow(t *testing.T) {
	p := Pager{Page: 5, Total: 200, PerPage: 20} // TotalPages = 10
	if p.TotalPages() != 10 {
		t.Errorf("TotalPages = %d, want 10", p.TotalPages())
	}
	got := p.Pages()
	want := []int{3, 4, 5, 6, 7}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Pages = %v, want %v", got, want)
	}

	// Near the start the window is clamped to the first five pages.
	start := Pager{Page: 2, Total: 200, PerPage: 20}
	if got := start.Pages(); !reflect.DeepEqual(got, []int{1, 2, 3, 4, 5}) {
		t.Errorf("start-clamped Pages = %v, want [1 2 3 4 5]", got)
	}
	// Near the end the window is clamped to the last five pages.
	end := Pager{Page: 9, Total: 200, PerPage: 20}
	if got := end.Pages(); !reflect.DeepEqual(got, []int{6, 7, 8, 9, 10}) {
		t.Errorf("end-clamped Pages = %v, want [6 7 8 9 10]", got)
	}
}

// TestPagerZeroValue asserts the zero-value Pager reports no pagination and
// clamps the current page to 1, so a page with no pagination data never
// renders a pager.
func TestPagerZeroValue(t *testing.T) {
	var p Pager
	if p.HasPages() {
		t.Errorf("zero-value pager must not report pages")
	}
	if p.TotalPages() != 0 {
		t.Errorf("TotalPages = %d, want 0", p.TotalPages())
	}
	if p.CurrentPage() != 1 {
		t.Errorf("CurrentPage = %d, want 1", p.CurrentPage())
	}
	if p.Pages() != nil {
		t.Errorf("Pages = %v, want nil", p.Pages())
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for GET /user/comment, and proves the model has no canonical field.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName: "默认站",
		Title:    "我的评论 - 默认站",
		Lang:     "zh-Hans",
		Nav:      []page.Item{{Title: "我的资料", URL: "/user/info"}},
		Comments: []CommentItem{{ID: 1, Mid: 1, Rid: 1001, Content: "合成评论", Status: 1, Up: 2, Down: 1, CreatedAt: "2026-12-18 10:00:00"}},
		Pager:    Pager{Page: 1, Total: 1, PerPage: 20},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "canonical") {
		t.Errorf("Page must not expose a canonical field: %s", b)
	}
	want := `{"site_name":"默认站","title":"我的评论 - 默认站","lang":"zh-Hans","nav":[{"title":"我的资料","url":"/user/info"}],"comments":[{"id":1,"mid":1,"rid":1001,"pid":0,"content":"合成评论","status":1,"up":2,"down":1,"created_at":"2026-12-18 10:00:00"}],"pager":{"page":1,"total":1,"per_page":20}}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestCommentItemMirrorsReadModel locks the CommentItem field set to the v11
// CommentService::listMine() DTO (id/mid/rid/pid/content/status/up/down/
// created_at) so the integrator maps the comment read model rows 1:1.
func TestCommentItemMirrorsReadModel(t *testing.T) {
	it := CommentItem{ID: 7, Mid: 1, Rid: 1001, PID: 0, Content: "hi", Status: 1, Up: 2, Down: 1, CreatedAt: "2026-12-18 10:00:00"}

	b, err := json.Marshal(it)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"id":7,"mid":1,"rid":1001,"pid":0,"content":"hi","status":1,"up":2,"down":1,"created_at":"2026-12-18 10:00:00"}`
	if string(b) != want {
		t.Errorf("CommentItem marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}
}

// TestTemplateNames locks the lookup name the render entrypoint uses.
func TestTemplateNames(t *testing.T) {
	if templates.Lookup("user_comment.html") == nil {
		t.Errorf("Lookup(%q) is nil", "user_comment.html")
	}
}

// TestPagerURLComposition locks the no-JS member pager URL: every link is
// "/user/comment?page=N", mirroring v11 pg_url = '/user/comment?'.
func TestPagerURLComposition(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Pager: Pager{Page: 2, Total: 100, PerPage: 20}})
	for _, n := range []int{1, 2, 3, 5} {
		if !strings.Contains(got, `href="/user/comment?page=`+strconv.Itoa(n)+`"`) {
			t.Errorf("page %d link missing:\n%s", n, got)
		}
	}
}
