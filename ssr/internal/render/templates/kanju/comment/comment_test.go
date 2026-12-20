package comment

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

// TestRenderCommentPageNoJSFirstScreen locks the kanju theme standalone comment
// page first screen: a standalone document whose title, description, canonical,
// hreflang alternates, back link and heading are server-rendered and escaped,
// with no <script>.
func TestRenderCommentPageNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "看剧站",
		Title:       `合成 <评论> "标题" & 详情`,
		BackText:    "返回内容页",
		Description: `评论页 <描述> & 更多`,
		Keywords:    "评论,合成",
		Canonical:   "https://example.test/comment?mid=1&rid=100",
		Lang:        "zh-Hans",
		Mid:         1,
		Rid:         100,
		ContentURL:  "/vod/100.html",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/comment?mid=1&rid=100"},
			{Lang: "en", Href: "/en/comment?mid=1&rid=100"},
		},
		Pager: Pager{Page: 1, PerPage: 10, Total: 2, TotalPages: 1, Base: "/comment?mid=1&rid=100"},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escapedTitle = "合成 &lt;评论&gt; &#34;标题&#34; &amp; 详情 - 看剧站"
	if !strings.Contains(got, "<title>"+escapedTitle+"</title>") {
		t.Errorf("escaped document title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="评论页 &lt;描述&gt; &amp; 更多">`) {
		t.Errorf("escaped meta description missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="评论,合成">`) {
		t.Errorf("meta keywords missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/comment?mid=1&amp;rid=100">`) {
		t.Errorf("canonical link missing or not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/comment?mid=1&amp;rid=100">`) {
		t.Errorf("zh-Hans hreflang alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/comment?mid=1&amp;rid=100">`) {
		t.Errorf("en hreflang alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans"`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}

	const escapedHeading = "合成 &lt;评论&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, `<span class="k-page__bar-title">`+escapedHeading+`</span>`) {
		t.Errorf("escaped bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__title">`+escapedHeading+`</h1>`) {
		t.Errorf("escaped page heading missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-comment__back comment_page_back" href="/vod/100.html">返回内容页</a>`) {
		t.Errorf("back link missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page k-comment">`) {
		t.Errorf("kanju comment page shell missing:\n%s", got)
	}
	if !strings.Contains(got, `data-id="100"`) || !strings.Contains(got, `data-mid="1"`) || !strings.Contains(got, `data-comment-ssr="1"`) {
		t.Errorf("comment list identity data attributes missing:\n%s", got)
	}
	if !strings.Contains(got, "看剧站") {
		t.Errorf("site name missing from brand/title suffix:\n%s", got)
	}
}

// TestRenderCommentListEscaped asserts the comment list renders server-side:
// top-level comments with their in-thread replies, escaped display names,
// stable data-comment-id anchors and real content links. This is the XSS
// counter-example: a display name carrying markup must come out entity-escaped.
func TestRenderCommentListEscaped(t *testing.T) {
	got := render(t, Page{
		SiteName:   "看剧站",
		Title:      "评论",
		Mid:        1,
		Rid:        100,
		ContentURL: "/vod/100.html",
		Pager:      Pager{Page: 1, PerPage: 10, Total: 1, TotalPages: 1},
		Items: []CommentItem{
			{
				ID:        7,
				Mid:       1,
				Rid:       100,
				UserName:  `访客 <甲> & 乙`,
				Content:   `第一 &lt;b&gt;条&lt;/b&gt; 评论`,
				CreatedAt: "2026-01-01 10:00:00",
				Replies: []CommentItem{
					{ID: 9, Mid: 1, Rid: 100, PID: 7, UserName: "回复者", Content: "沙发", CreatedAt: "2026-01-01 10:05:00"},
				},
			},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "<甲>") {
		t.Errorf("raw display-name markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "访客 &lt;甲&gt; &amp; 乙") {
		t.Errorf("escaped display name missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong class="k-comment__name">访客 &lt;甲&gt; &amp; 乙</strong>`) {
		t.Errorf("escaped top-level author missing:\n%s", got)
	}
	if !strings.Contains(got, `第一 &lt;b&gt;条&lt;/b&gt; 评论`) {
		t.Errorf("server-rendered content missing:\n%s", got)
	}
	if !strings.Contains(got, `<li class="k-comment__item cmt-thread" data-comment-id="7">`) {
		t.Errorf("top-level thread markup missing:\n%s", got)
	}
	if !strings.Contains(got, `<li class="k-comment__reply cmt-reply-item" data-comment-id="9">`) {
		t.Errorf("in-thread reply markup missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong class="k-comment__name">回复者</strong>`) {
		t.Errorf("reply author missing:\n%s", got)
	}
	if !strings.Contains(got, `<time class="k-comment__time">2026-01-01 10:05:00</time>`) {
		t.Errorf("reply time missing:\n%s", got)
	}
	if !strings.Contains(got, `<ul class="k-comment__items comment_list_ssr">`) {
		t.Errorf("server-rendered comment list container missing:\n%s", got)
	}
}

// TestRenderCommentContentNoDoubleEscape locks the v11 escaping contract: the
// content field arrives already HTML-entity-escaped (GbookText::restore output)
// and must be emitted verbatim — not re-escaped by html/template — so the
// browser shows the author's original text rather than the literal entities.
func TestRenderCommentContentNoDoubleEscape(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Title:    "评论",
		Mid:      1,
		Rid:      100,
		Pager:    Pager{Total: 1},
		Items: []CommentItem{
			{UserName: "作者", Content: `第一 &lt;b&gt;条&lt;/b&gt; 评论 &amp; 更多`, CreatedAt: "2026-01-01 10:00:00"},
		},
	})

	// The already-escaped entities must pass through unchanged.
	if !strings.Contains(got, `第一 &lt;b&gt;条&lt;/b&gt; 评论 &amp; 更多`) {
		t.Errorf("escaped content was not emitted verbatim:\n%s", got)
	}
	// Double-escaping would turn &lt; into &amp;lt; — that must never happen.
	if strings.Contains(got, "&amp;lt;") || strings.Contains(got, "&amp;amp;") {
		t.Errorf("content was double-escaped:\n%s", got)
	}
	// A stored script payload stays inert: the entity form is emitted as text,
	// never as an executable tag.
	if strings.Contains(got, "<b>条</b>") || strings.Contains(got, "<script") {
		t.Errorf("content emitted executable markup:\n%s", got)
	}
}

// TestRenderCommentEmojiExpansion locks the v11 `em_replace` filter: the
// `[em:N]` shorthand becomes a server-rendered <img> (no JavaScript needed),
// with the digit-only src path.
func TestRenderCommentEmojiExpansion(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Title:    "评论",
		Mid:      1,
		Rid:      100,
		Pager:    Pager{Total: 1},
		Items: []CommentItem{
			{UserName: "作者", Content: "你好 [em:12] 世界", CreatedAt: "2026-01-01 10:00:00"},
		},
	})

	if !strings.Contains(got, `<img src="/static/images/face/12.gif" border=0/>`) {
		t.Errorf("emoji shorthand was not expanded server-side:\n%s", got)
	}
	if strings.Contains(got, "[em:12]") {
		t.Errorf("raw emoji shorthand left in output:\n%s", got)
	}
}

// TestRenderCommentEmptyState asserts the server-rendered empty placeholder
// appears when there are no approved comments, with no item rows and no pager.
// This is the missing-data counter-example.
func TestRenderCommentEmptyState(t *testing.T) {
	got := render(t, Page{
		SiteName:   "看剧站",
		Title:      "评论",
		Mid:        1,
		Rid:        100,
		ContentURL: "/vod/100.html",
		Pager:      Pager{Page: 1, PerPage: 10, Total: 0, TotalPages: 0},
	})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无留言</div>`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "comment_list_ssr") && strings.Contains(got, "cmt-thread") {
		t.Errorf("no items must render no comment threads:\n%s", got)
	}
	if strings.Contains(got, "k-pager") {
		t.Errorf("pager must be absent when there is no pagination:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderCommentPager locks the kanju comment page pager: prev/next edges
// plus the "page / total" position, built from base_url + "&page=N" so the
// mid/rid identity survives pagination.
func TestRenderCommentPager(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Title:    "评论",
		Mid:      1,
		Rid:      100,
		Pager:    Pager{Page: 2, PerPage: 10, Total: 50, TotalPages: 5, Base: "/comment?mid=1&rid=100"},
		Items: []CommentItem{
			{ID: 1, UserName: "甲", Content: "c", CreatedAt: "2026-01-01 10:00:00"},
		},
	})

	if !strings.Contains(got, `<nav class="k-pager" aria-label="下一页">`) {
		t.Errorf("pager missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/comment?mid=1&amp;rid=100&amp;page=1" data-k-page="1">上一页</a>`) {
		t.Errorf("prev-page link missing or not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-pager__now">2 / 5</span>`) {
		t.Errorf("pager position missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/comment?mid=1&amp;rid=100&amp;page=3" data-k-page="3">下一页</a>`) {
		t.Errorf("next-page link missing or not escaped:\n%s", got)
	}
}

// TestRenderCommentPagerEdges asserts the prev link is omitted on the first
// page and the next link on the last page, matching the v11 kanju
// _generic/list.twig k-pager (edges render only when they exist, no disabled
// buttons).
func TestRenderCommentPagerEdges(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Title:    "评论",
		Mid:      1,
		Rid:      100,
		Pager:    Pager{Page: 1, PerPage: 10, Total: 50, TotalPages: 5, Base: "/comment?mid=1&rid=100"},
		Items: []CommentItem{
			{ID: 1, UserName: "甲", Content: "c", CreatedAt: "2026-01-01 10:00:00"},
		},
	})

	if strings.Contains(got, ">上一页") {
		t.Errorf("prev link must be omitted on page 1:\n%s", got)
	}
	if !strings.Contains(got, `href="/comment?mid=1&amp;rid=100&amp;page=2" data-k-page="2">下一页</a>`) {
		t.Errorf("next link missing on page 1:\n%s", got)
	}

	last := render(t, Page{
		SiteName: "看剧站",
		Title:    "评论",
		Mid:      1,
		Rid:      100,
		Pager:    Pager{Page: 5, PerPage: 10, Total: 50, TotalPages: 5, Base: "/comment?mid=1&rid=100"},
		Items: []CommentItem{
			{ID: 1, UserName: "甲", Content: "c", CreatedAt: "2026-01-01 10:00:00"},
		},
	})
	if strings.Contains(last, ">下一页") {
		t.Errorf("next link must be omitted on the last page:\n%s", last)
	}
	if !strings.Contains(last, `href="/comment?mid=1&amp;rid=100&amp;page=4" data-k-page="4">上一页</a>`) {
		t.Errorf("prev link missing on the last page:\n%s", last)
	}
}

// TestRenderCommentErrorState locks the controlled error state: a 404 (mid/rid
// unresolvable or content invisible) and a 403 (comment_disabled) both render a
// standalone error block instead of the comment list, with no comment threads.
func TestRenderCommentErrorState(t *testing.T) {
	got404 := render(t, Page{
		SiteName: "看剧站",
		Title:    "评论",
		Mid:      0,
		Rid:      0,
		Err:      &Error{Status: 404},
	})
	if !strings.Contains(got404, `data-comment-error="404"`) {
		t.Errorf("404 error state marker missing:\n%s", got404)
	}
	if !strings.Contains(got404, `<h1 class="k-errbox__title">内容不存在</h1>`) {
		t.Errorf("404 error heading missing:\n%s", got404)
	}
	if !strings.Contains(got404, `<p class="k-errbox__desc">该内容不存在或已下线，无法查看评论。</p>`) {
		t.Errorf("404 error message missing:\n%s", got404)
	}
	if strings.Contains(got404, "cmt-thread") || strings.Contains(got404, "k-rail-empty") {
		t.Errorf("404 error state must not render the comment list or empty placeholder:\n%s", got404)
	}

	got403 := render(t, Page{
		SiteName: "看剧站",
		Title:    "评论",
		Mid:      1,
		Rid:      100,
		Err:      &Error{Status: 403, Title: "评论已关闭", Message: "评论功能已关闭，暂不可评论。"},
	})
	if !strings.Contains(got403, `data-comment-error="403"`) {
		t.Errorf("403 error state marker missing:\n%s", got403)
	}
	if !strings.Contains(got403, `<h1 class="k-errbox__title">评论已关闭</h1>`) {
		t.Errorf("403 error heading missing:\n%s", got403)
	}
	if !strings.Contains(got403, `<p class="k-errbox__desc">评论功能已关闭，暂不可评论。</p>`) {
		t.Errorf("403 error message missing:\n%s", got403)
	}
	if strings.Contains(strings.ToLower(got404), "<script") || strings.Contains(strings.ToLower(got403), "<script") {
		t.Errorf("error first screen must not depend on JavaScript")
	}
}

// TestRenderCommentLinkEscaping asserts URLs are context-escaped and unsafe
// schemes are neutralized by html/template (never emitted as javascript:).
func TestRenderCommentLinkEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:   "看剧站",
		Title:      "评论",
		Mid:        1,
		Rid:        100,
		Canonical:  "https://example.test/comment?mid=1&rid=100&page=2",
		ContentURL: "javascript:alert(1)",
		Pager:      Pager{Page: 2, PerPage: 10, Total: 30, TotalPages: 3, Base: "/comment?mid=1&rid=100"},
		Items: []CommentItem{
			{ID: 1, UserName: "甲", Content: "c", CreatedAt: "2026-01-01 10:00:00"},
		},
	})

	if !strings.Contains(got, `href="https://example.test/comment?mid=1&amp;rid=100&amp;page=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderCommentRobots asserts the robots directive renders only when set
// (the page API sets noindex for the error state).
func TestRenderCommentRobots(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Title:    "评论",
		Mid:      0,
		Rid:      0,
		Robots:   "noindex,nofollow",
		Err:      &Error{Status: 404},
	})
	if !strings.Contains(got, `<meta name="robots" content="noindex,nofollow">`) {
		t.Errorf("robots directive missing:\n%s", got)
	}

	plain := render(t, Page{SiteName: "看剧站", Title: "评论", Mid: 1, Rid: 100})
	if strings.Contains(plain, `name="robots"`) {
		t.Errorf("robots directive must be absent when unset:\n%s", plain)
	}
}

// TestRenderCommentTemplateName locks the lookup name: ParseFS names the
// template by its base name ("index.html"), the name the shared renderer must
// dispatch to once the embed glob includes templates/kanju/comment/*.
func TestRenderCommentTemplateName(t *testing.T) {
	if indexTmpl.Name() != "index.html" {
		t.Errorf("template base name = %q, want %q", indexTmpl.Name(), "index.html")
	}
	if indexTmpl.Lookup("index.html") == nil {
		t.Errorf("Lookup(%q) is nil", "index.html")
	}
}

// TestCommentItemMirrorsReadModel locks the model-reuse requirement: the
// comment item carries the same wire field names as the D11 comment public read
// model (server/service/social/comment.CommentItem and the API itemDTO), so the
// SSR page renders the existing read model rather than a parallel shape.
func TestCommentItemMirrorsReadModel(t *testing.T) {
	it := CommentItem{
		ID:         1,
		Mid:        1,
		Rid:        100,
		PID:        0,
		UserID:     5,
		UserName:   "甲",
		Content:    "c",
		Up:         2,
		Down:       1,
		ReplyCount: 3,
		CreatedAt:  "2026-01-01 10:00:00",
		Replies: []CommentItem{
			{ID: 2, Mid: 1, Rid: 100, PID: 1, UserID: 6, UserName: "乙", Content: "r", CreatedAt: "2026-01-01 10:01:00"},
		},
	}

	b, err := json.Marshal(it)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"id":1,"mid":1,"rid":100,"pid":0,"user_id":5,"user_name":"甲","content":"c","up":2,"down":1,"reply_count":3,"created_at":"2026-01-01 10:00:00","replies":[{"id":2,"mid":1,"rid":100,"pid":1,"user_id":6,"user_name":"乙","content":"r","up":0,"down":0,"reply_count":0,"created_at":"2026-01-01 10:01:00"}]}`
	if string(b) != want {
		t.Errorf("comment item wire shape drifted from the read model:\n got: %s\nwant: %s", b, want)
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for the comment page must populate, and that it
// round trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		SiteName:    "看剧站",
		Title:       "评论",
		BackText:    "返回内容页",
		Description: "评论页",
		Keywords:    "评论",
		Lang:        "zh-Hans",
		DefaultLang: "zh-Hans",
		Canonical:   "/comment?mid=1&rid=100",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/comment?mid=1&rid=100"}},
		Mid:         1,
		Rid:         100,
		ContentURL:  "/vod/100.html",
		Items: []CommentItem{
			{ID: 7, Mid: 1, Rid: 100, UserName: "甲", Content: "c", CreatedAt: "2026-01-01 10:00:00"},
		},
		Pager: Pager{Page: 1, PerPage: 10, Total: 1, TotalPages: 1, Base: "/comment?mid=1&rid=100"},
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

// TestPageErrorJSONRoundTrip locks the error-state wire shape round trip.
func TestPageErrorJSONRoundTrip(t *testing.T) {
	p := Page{
		SiteName: "看剧站",
		Title:    "评论",
		Err:      &Error{Status: 404, Title: "内容不存在", Message: "该内容不存在或已下线，无法查看评论。"},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if back.Err == nil || !reflect.DeepEqual(*back.Err, *p.Err) {
		t.Errorf("error round-trip mismatch:\n got: %+v\nwant: %+v", back.Err, p.Err)
	}
}

// TestPagerHelpers locks the kanju comment pager clamping and URL building.
func TestPagerHelpers(t *testing.T) {
	if !(Pager{Page: 2, TotalPages: 3}).HasPages() {
		t.Errorf("HasPages should be true when total_pages > 1")
	}
	if (Pager{Page: 1, TotalPages: 1}).HasPages() {
		t.Errorf("HasPages should be false when total_pages <= 1")
	}
	if got := (Pager{Page: 2, TotalPages: 5}).CurPage(); got != 2 {
		t.Errorf("CurPage = %d, want 2", got)
	}
	if got := (Pager{Page: 9, TotalPages: 5}).CurPage(); got != 5 {
		t.Errorf("CurPage clamp high = %d, want 5", got)
	}
	if got := (Pager{Page: 0, TotalPages: 5}).CurPage(); got != 1 {
		t.Errorf("CurPage clamp low = %d, want 1", got)
	}
	if got := (Pager{TotalPages: 0}).TotalPage(); got != 1 {
		t.Errorf("TotalPage clamp = %d, want 1", got)
	}
	if got := (Pager{Page: 2, TotalPages: 5}).PrevPage(); got != 1 {
		t.Errorf("PrevPage = %d, want 1", got)
	}
	if got := (Pager{Page: 1, TotalPages: 5}).PrevPage(); got != 1 {
		t.Errorf("PrevPage clamp = %d, want 1", got)
	}
	if got := (Pager{Page: 2, TotalPages: 5}).NextPage(); got != 3 {
		t.Errorf("NextPage = %d, want 3", got)
	}
	if got := (Pager{Page: 5, TotalPages: 5}).NextPage(); got != 5 {
		t.Errorf("NextPage clamp = %d, want 5", got)
	}
	if got := (Pager{Page: 2, TotalPages: 5, Base: "/comment?mid=1&rid=100"}).PageURL(3); got != "/comment?mid=1&rid=100&page=3" {
		t.Errorf("PageURL = %q, want /comment?mid=1&rid=100&page=3", got)
	}
}
