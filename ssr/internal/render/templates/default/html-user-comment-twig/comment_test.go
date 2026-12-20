package usercomment

import (
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// failWriter returns an error on the first write, so Render must surface the
// write error instead of swallowing it (错误态 contract).
type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("write boom") }

func renderPage(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

func assertNoCanonical(t *testing.T, got string) {
	t.Helper()
	if strings.Contains(got, "canonical") {
		t.Errorf("member-center page must not emit page.canonical:\n%s", got)
	}
	if strings.Contains(got, `rel="canonical"`) {
		t.Errorf("member-center page must not emit a canonical link:\n%s", got)
	}
}

// TestCommentTitle locks the v11 html/user/comment.twig title rule:
// 我的评论 - site.name (comment.twig overrides user_title, so the member-center
// default 「{name}中心/会员中心」 is not used).
func TestCommentTitle(t *testing.T) {
	got := CommentTitle("默认站")
	want := "我的评论 - 默认站"
	if got != want {
		t.Errorf("CommentTitle() = %q, want %q", got, want)
	}
}

// TestRenderNoJSFirstScreen asserts the page is a standalone HTML document whose
// title/comment list render server-side, with no <script> dependency and no
// canonical link (member-center pages never emit one).
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := renderPage(t, Page{
		SiteName: "默认站",
		Title:    CommentTitle("默认站"),
		Nav:      []NavItem{{Title: "我的资料", URL: "/user/info"}},
		Comments: []CommentItem{
			{ID: 1, Content: "合成评论一", CreatedAt: "2026-12-18 10:00:00"},
			{ID: 2, Content: "合成评论二", CreatedAt: "2026-12-17 09:30:00"},
		},
		Pager: Pager{Page: 1, Total: 2, PerPage: 20},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	assertNoCanonical(t, got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>我的评论 - 默认站</title>`) {
		t.Errorf("resolved title missing:\n%s", got)
	}
	// v11 data-lang attributes are preserved (对齐属性).
	if !strings.Contains(got, `<span data-lang="ui_919e4e188b" class="mb-title">我的评论</span>`) {
		t.Errorf("mobile nav title (with data-lang) missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 data-lang="ui_919e4e188b">我的评论</h2>`) {
		t.Errorf("content heading (with data-lang) missing:\n%s", got)
	}
	if !strings.Contains(got, `<li class="comment-list__item" data-id="1">`) {
		t.Errorf("first comment item (with data-id) missing:\n%s", got)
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

// TestRenderEscapesContent is the XSS counterexample: comment content, title,
// nav labels and times are escaped once by html/template (no double escaping,
// no raw markup, no [em:NN] expansion), and unsafe URL schemes in the nav are
// neutralized.
func TestRenderEscapesContent(t *testing.T) {
	got := renderPage(t, Page{
		SiteName: "默认站",
		Title:    `合成 <评论> "标题" & 详情`,
		Nav: []NavItem{
			{Title: "我的 <b>资料</b>", URL: "/user/info?x=1&y=2"},
			{Title: "危险协议", URL: "javascript:alert(1)"},
		},
		Comments: []CommentItem{
			{ID: 1, Content: `<script>alert("xss")</script> & [em:1]`, CreatedAt: `2026-12-18 <b>10:00</b>`},
		},
	})

	const escapedTitle = "合成 &lt;评论&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escapedTitle+"</title>") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if strings.Contains(got, "<script>alert") {
		t.Errorf("comment content markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(&#34;xss&#34;)&lt;/script&gt; &amp; [em:1]") {
		t.Errorf("escaped comment content missing (no [em:NN] expansion):\n%s", got)
	}
	if strings.Contains(got, `<img src="/static/images/face/1.gif"`) {
		t.Errorf("[em:1] must not expand to raw HTML (no |raw):\n%s", got)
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
// server-side 暂无评论 placeholder, still without JavaScript, without comment
// rows and without the pager.
func TestRenderEmptyState(t *testing.T) {
	got := renderPage(t, Page{SiteName: "默认站"})

	if !strings.Contains(got, `<li data-lang="ui_f3e5107c2f" class="empty-state">暂无评论</li>`) {
		t.Errorf("empty-list placeholder (with data-lang) missing:\n%s", got)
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
	assertNoCanonical(t, got)
}

// TestRenderPager asserts the member-center pager renders 首页/上一页/页码/
// 下一页/尾页 server-side with no-JS hrefs, marks the current page active, the
// cur/count readout, and the v11 data-member-pager/data-page/data-pagecount
// attributes; it is omitted entirely for a single page.
func TestRenderPager(t *testing.T) {
	got := renderPage(t, Page{
		SiteName: "默认站",
		Pager:    Pager{Page: 3, Total: 100, PerPage: 20}, // TotalPages = 5
	})

	if !strings.Contains(got, `<a href="/user/comment?page=1" data-lang="string_home">首页</a>`) {
		t.Errorf("home link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/user/comment?page=2" data-lang="string_syy" data-pager-prev>上一页</a>`) {
		t.Errorf("prev link missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/user/comment?page=4" data-lang="string_xyy" data-pager-next>下一页</a>`) {
		t.Errorf("next link missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/user/comment?page=5" data-lang="string_last_page">尾页</a>`) {
		t.Errorf("last link missing:\n%s", got)
	}
	if !strings.Contains(got, `<li class="hidden-xs active"><a href="/user/comment?page=3">3</a></li>`) {
		t.Errorf("current page not marked active:\n%s", got)
	}
	if !strings.Contains(got, `<span class="num btns-disad">3/5</span>`) {
		t.Errorf("cur/count readout missing:\n%s", got)
	}
	if !strings.Contains(got, `<ul class="page text-center cleafix" data-member-pager data-page="3" data-pagecount="5">`) {
		t.Errorf("member pager data attributes missing:\n%s", got)
	}

	// A single-page list renders no pager navigation at all.
	single := renderPage(t, Page{SiteName: "默认站", Pager: Pager{Page: 1, Total: 1, PerPage: 20}})
	for _, s := range []string{"首页", "尾页", "上一页", "下一页", "num btns-disad", "data-member-pager"} {
		if strings.Contains(single, s) {
			t.Errorf("single-page pager must not render %q:\n%s", s, single)
		}
	}
}

// TestRenderPagerDisabledEdges asserts first/prev are marked disabled on page 1
// and next/last on the final page, faithful to user/_pager.twig.
func TestRenderPagerDisabledEdges(t *testing.T) {
	first := renderPage(t, Page{SiteName: "默认站", Pager: Pager{Page: 1, Total: 100, PerPage: 20}})
	if !strings.Contains(first, `<a href="/user/comment?page=1" class="btns-disad" data-lang="string_home">首页</a>`) {
		t.Errorf("first-page home link must be disabled:\n%s", first)
	}
	if !strings.Contains(first, `<a href="/user/comment?page=1" class="btns-disad" data-lang="string_syy" data-pager-prev>上一页</a>`) {
		t.Errorf("first-page prev link must be disabled:\n%s", first)
	}

	last := renderPage(t, Page{SiteName: "默认站", Pager: Pager{Page: 5, Total: 100, PerPage: 20}})
	if !strings.Contains(last, `<a href="/user/comment?page=5" class="btns-disad" data-lang="string_xyy" data-pager-next>下一页</a>`) {
		t.Errorf("last-page next link must be disabled:\n%s", last)
	}
	if !strings.Contains(last, `<a href="/user/comment?page=5" class="btns-disad" data-lang="string_last_page">尾页</a>`) {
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
	if got, want := p.Pages(), []int{3, 4, 5, 6, 7}; !reflect.DeepEqual(got, want) {
		t.Errorf("Pages = %v, want %v", got, want)
	}

	// Near the start the window is clamped to the first five pages.
	start := Pager{Page: 2, Total: 200, PerPage: 20}
	if got, want := start.Pages(), []int{1, 2, 3, 4, 5}; !reflect.DeepEqual(got, want) {
		t.Errorf("start-clamped Pages = %v, want %v", got, want)
	}
	// Near the end the window is clamped to the last five pages.
	end := Pager{Page: 9, Total: 200, PerPage: 20}
	if got, want := end.Pages(), []int{6, 7, 8, 9, 10}; !reflect.DeepEqual(got, want) {
		t.Errorf("end-clamped Pages = %v, want %v", got, want)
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
		Nav:      []NavItem{{Title: "我的资料", URL: "/user/info"}},
		Comments: []CommentItem{{ID: 1, Content: "合成评论", CreatedAt: "2026-12-18 10:00:00"}},
		Pager:    Pager{Page: 1, Total: 1, PerPage: 20},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "canonical") {
		t.Errorf("Page must not expose a canonical field: %s", b)
	}
	want := `{"site_name":"默认站","title":"我的评论 - 默认站","lang":"zh-Hans","nav":[{"title":"我的资料","url":"/user/info"}],"comments":[{"id":1,"content":"合成评论","created_at":"2026-12-18 10:00:00"}],"pager":{"page":1,"total":1,"per_page":20}}`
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

// TestCommentItemMirrorsTemplateFields locks the CommentItem field set to the
// exact fields the v11 html/user/comment.twig template renders (id/content/
// created_at), so the integrator maps the listMine rows into these three.
func TestCommentItemMirrorsTemplateFields(t *testing.T) {
	it := CommentItem{ID: 7, Content: "hi", CreatedAt: "2026-12-18 10:00:00"}

	b, err := json.Marshal(it)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"id":7,"content":"hi","created_at":"2026-12-18 10:00:00"}`
	if string(b) != want {
		t.Errorf("CommentItem marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}
}

// TestRenderErrorPropagation asserts Render surfaces template write errors
// (错误态: the SSR handler maps a non-nil error to the controlled error page;
// this slice must not swallow it).
func TestRenderErrorPropagation(t *testing.T) {
	err := Render(failWriter{}, Page{SiteName: "默认站", Comments: []CommentItem{{ID: 1, Content: "x"}}})
	if err == nil {
		t.Fatal("Render must propagate the writer error, got nil")
	}
	if !strings.Contains(err.Error(), "write boom") {
		t.Errorf("unexpected render error: %v", err)
	}
}

// TestTemplateNames locks the lookup name the render entrypoint uses.
func TestTemplateNames(t *testing.T) {
	if commentTmpl.Lookup("comment.html") == nil {
		t.Errorf("Lookup(%q) is nil", "comment.html")
	}
}

// TestPagerURLComposition locks the no-JS member pager URL: every link is
// "/user/comment?page=N", mirroring v11 pg_url = '/user/comment?'.
func TestPagerURLComposition(t *testing.T) {
	got := renderPage(t, Page{SiteName: "默认站", Pager: Pager{Page: 2, Total: 100, PerPage: 20}})
	for _, n := range []int{1, 2, 3, 5} {
		if !strings.Contains(got, `href="/user/comment?page=`+strconv.Itoa(n)+`"`) {
			t.Errorf("page %d link missing:\n%s", n, got)
		}
	}
}
