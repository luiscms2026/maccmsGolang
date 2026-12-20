package label

import (
	"encoding/json"
	"reflect"
	"strconv"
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

// TestRenderRankNoJSFirstScreen asserts the rank first screen is a standalone
// HTML document whose title/SEO metadata, header navigation, card grid, pager
// and footer are served server-side, with only the deferred Alpine script (no
// inline or blocking <script>).
func TestRenderRankNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Title:       `热门 <影片> "标题" & 详情`,
		Description: "合成描述",
		Keywords:    "热门,排行",
		Canonical:   "https://example.test/label/rank",
		Robots:      "index,follow",
		PageTitle:   "热门",
		Channels:    []NavItem{{Name: "电影", Href: "/type/1"}, {Name: "电视剧", Href: "/type/2"}},
		Items: []Card{{
			ID:   1,
			Name: "第一集",
			URL:  "/vod/1.html",
		}},
		Pagination: Pagination{Page: 1, TotalPages: 3},
		TopSlides:  []Slide{{Title: "广告一", Image: "/ad/1.jpg", URL: "https://example.test/ad1"}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}

	// Title is escaped by html/template.
	const escaped = "热门 &lt;影片&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="热门,排行">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/label/rank"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}

	// Header nav: home + active rank + channels.
	if !strings.Contains(got, `<a href="/">首页</a>`) {
		t.Errorf("home nav link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/label/rank" aria-current="page" class="is-active">热门</a>`) {
		t.Errorf("active rank nav link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/type/1">电影</a>`) {
		t.Errorf("channel nav link missing:\n%s", got)
	}

	// Rank card rendered server-side.
	if !strings.Contains(got, `class="lulu-rank-card" href="/vod/1.html"`) {
		t.Errorf("rank card link missing:\n%s", got)
	}

	// Alpine carousel directives present, no inline <script>.
	if !strings.Contains(got, `x-data=`) {
		t.Errorf("Alpine x-data missing:\n%s", got)
	}
	if !strings.Contains(got, `@click.prevent="go(0)"`) {
		t.Errorf("Alpine indicator click handler missing:\n%s", got)
	}
	if !strings.Contains(got, `<script defer src="/theme/lulu/js/alpine.min.js"></script>`) {
		t.Errorf("deferred Alpine script missing:\n%s", got)
	}
	if strings.Contains(got, "<script") && !strings.Contains(got, "<script defer") {
		t.Errorf("must not emit a blocking inline <script>:\n%s", got)
	}
}

// TestRenderEscapesContent asserts card names, tags, channel names and error
// text are escaped, and unsafe URL schemes are neutralized by html/template's
// contextual URL filtering. The type label is never rendered verbatim — it is
// only consumed by the category computation — so a malicious type label cannot
// leak into the output.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜 <视频> & \"站\"",
		PageTitle: `热门 & "排行"`,
		Channels:  []NavItem{{Name: `电影 <b>坏</b>`, Href: "/type/1"}},
		Items: []Card{
			{
				ID:        1,
				Name:      `第一集 <script>alert(1)</script>`,
				TypeLabel: `<电影> & "剧"`,
				Class:     `危险,<b>恶意`,
				URL:       "/vod/1.html",
			},
			{
				ID:        2,
				Name:      "第二集 & 续集",
				TypeLabel: "欧美",
				URL:       "/vod/2?x=1&y=2",
			},
			{
				ID:   3,
				Name: "危险协议",
				URL:  "javascript:alert(1)",
			},
		},
		Pagination: Pagination{Page: 1, TotalPages: 1},
	})

	if strings.Contains(got, "<script>alert(1)</script>") {
		t.Errorf("embedded script payload was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一集 &lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("escaped card name missing:\n%s", got)
	}
	if !strings.Contains(got, "第二集 &amp; 续集") {
		t.Errorf("ampersand in card name not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/2?x=1&amp;y=2"`) {
		t.Errorf("ampersand in card href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme was emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	// A malicious type label is not rendered verbatim (category only).
	if strings.Contains(got, `<电影> & "剧"`) {
		t.Errorf("type label must not render verbatim:\n%s", got)
	}
	// Tag text (from class) must be escaped (v11 splits on "/" too, so a
	// closing tag would fragment; the raw marker must never appear verbatim).
	if strings.Contains(got, `<b>恶意`) {
		t.Errorf("tag payload was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `&lt;b&gt;恶意`) {
		t.Errorf("escaped tag text missing:\n%s", got)
	}
	// Channel nav name must be escaped.
	if strings.Contains(got, `电影 <b>坏</b>`) {
		t.Errorf("channel name was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `电影 &lt;b&gt;坏&lt;/b&gt;`) {
		t.Errorf("escaped channel name missing:\n%s", got)
	}
}

// TestRenderEmptyState asserts an itemless rank page renders the server-side
// empty state (title + hint) and neither the grid nor the pager.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		PageTitle:  "热门",
		Pagination: Pagination{Page: 1, TotalPages: 1},
	})

	if !strings.Contains(got, `<p class="lulu-browse__empty-title">暂无匹配内容</p>`) {
		t.Errorf("empty title missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="lulu-browse__empty-desc">可以切换分类或稍后重试</p>`) {
		t.Errorf("empty hint missing:\n%s", got)
	}
	if strings.Contains(got, "lulu-browse__grid") {
		t.Errorf("empty rank must not render the grid:\n%s", got)
	}
	if strings.Contains(got, "lulu-browse__pager") {
		t.Errorf("empty rank must not render a pager:\n%s", got)
	}
}

// TestRenderEmptyTextOverride asserts a custom empty text/hint is used.
func TestRenderEmptyTextOverride(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		EmptyText: "暂无排行数据",
		EmptyHint: "稍后再来看看",
	})
	if !strings.Contains(got, `>暂无排行数据<`) {
		t.Errorf("custom empty title missing:\n%s", got)
	}
	if !strings.Contains(got, `>稍后再来看看<`) {
		t.Errorf("custom empty hint missing:\n%s", got)
	}
}

// TestRenderErrorState asserts the error state suppresses all normal content,
// carries role=alert and escapes the error message.
func TestRenderErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "热门",
		Error:     `上游 <服务> "不可用"`,
		Items:     []Card{{ID: 1, Name: "x", URL: "/vod/1.html"}},
	})

	if !strings.Contains(got, `role="alert"`) {
		t.Errorf("error state must carry role=alert:\n%s", got)
	}
	if !strings.Contains(got, "页面加载失败") {
		t.Errorf("error title missing:\n%s", got)
	}
	if !strings.Contains(got, `上游 &lt;服务&gt; &#34;不可用&#34;`) {
		t.Errorf("escaped error message missing:\n%s", got)
	}
	if strings.Contains(got, "lulu-rank-card") {
		t.Errorf("error state must suppress the card grid:\n%s", got)
	}
	if strings.Contains(got, "site-header") {
		t.Errorf("error state must suppress the header:\n%s", got)
	}
}

// TestRenderCardCategoryLogic locks the v11 _cat branch: type id 40 or a type
// label containing 欧美 → 欧美; everything else → 黑料 (default, incl. type id
// 30 / 黑料 / 吃瓜).
func TestRenderCardCategoryLogic(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Card{
			{ID: 1, Name: "a", TypeID: 40, TypeLabel: "电影", URL: "/vod/1.html"},
			{ID: 2, Name: "b", TypeID: 1, TypeLabel: "欧美影院", URL: "/vod/2.html"},
			{ID: 3, Name: "c", TypeID: 30, TypeLabel: "吃瓜", URL: "/vod/3.html"},
			{ID: 4, Name: "d", TypeID: 1, TypeLabel: "电影", URL: "/vod/4.html"},
		},
	})

	const badge = `<span class="lulu-rank-card__category">`
	if n := strings.Count(got, badge+"欧美</span>"); n != 2 {
		t.Errorf("欧美 badge count = %d, want 2:\n%s", n, got)
	}
	if n := strings.Count(got, badge+"黑料</span>"); n != 2 {
		t.Errorf("黑料 badge count = %d, want 2:\n%s", n, got)
	}
}

// TestRenderCardTitleFallback locks the v11 _title fallback: a long-enough
// distinct blurb wins, then a long-enough distinct remarks appended to the
// name, otherwise the name.
func TestRenderCardTitleFallback(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Card{
			{ID: 1, Name: "原名", Blurb: "这是一段足够长的描述文本作为标题", URL: "/vod/1.html"},
			{ID: 2, Name: "剧名", Remarks: "这是一段足够长的备注文案", URL: "/vod/2.html"},
			{ID: 3, Name: "短评", Remarks: "完结", URL: "/vod/3.html"},
			{ID: 4, Name: "无备注", URL: "/vod/4.html"},
		},
	})

	if !strings.Contains(got, `>这是一段足够长的描述文本作为标题<`) {
		t.Errorf("blurb title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `>剧名 这是一段足够长的备注文案<`) {
		t.Errorf("remarks-appended title fallback missing:\n%s", got)
	}
	// "完结" is in the deny list and too short, so the name stays.
	if !strings.Contains(got, `>短评<`) {
		t.Errorf("short/denied remarks must not override the name:\n%s", got)
	}
	if !strings.Contains(got, `>无备注<`) {
		t.Errorf("plain name title missing:\n%s", got)
	}
}

// TestRenderTagPipeline locks the v11 _tags pipeline: class/tag tokens are
// split, deny-filtered, length-limited, deduped and truncated to 3, defaulting
// to 网曝黑料/吃瓜 when empty.
func TestRenderTagPipeline(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Card{
			{ID: 1, Name: "a", URL: "/vod/1.html", Class: "动作,美国,动作,犯罪,悬疑,科幻,剧情"},
			{ID: 2, Name: "b", URL: "/vod/2.html", Tag: "完结 / 日本"},
			{ID: 3, Name: "c", URL: "/vod/3.html"},
			{ID: 4, Name: "d", URL: "/vod/4.html", Tags: []string{"独家", "自制"}},
		},
	})

	// Item 1: 动作(kept) 美国(denied) 犯罪 悬疑 科幻 剧情 → deduped + truncated to 3.
	for _, want := range []string{"动作", "犯罪", "悬疑"} {
		if !strings.Contains(got, `<span class="lulu-rank-card__tag">`+want+`</span>`) {
			t.Errorf("tag %s missing:\n%s", want, got)
		}
	}
	if strings.Contains(got, "科幻") || strings.Contains(got, "剧情") {
		t.Errorf("tags beyond the first 3 must not render:\n%s", got)
	}
	// Item 2: 完结/日本 both denied → default 网曝黑料/吃瓜.
	if strings.Contains(got, `>完结<`) || strings.Contains(got, `>日本<`) {
		t.Errorf("denied tags must not render:\n%s", got)
	}
	if !strings.Contains(got, `>网曝黑料<`) || !strings.Contains(got, `>吃瓜<`) {
		t.Errorf("default tags missing when all tags denied:\n%s", got)
	}
	// Item 4: pre-resolved Tags used when class/tag empty.
	if !strings.Contains(got, `>独家<`) || !strings.Contains(got, `>自制<`) {
		t.Errorf("pre-resolved tags missing:\n%s", got)
	}
}

// TestRenderCardHrefFallback locks the v11 _href chain: resolved URL wins, then
// /series/{id} for series types, then /play/{id}/1/1.html, then "#".
func TestRenderCardHrefFallback(t *testing.T) {
	got := render(t, Page{
		SiteName:      "噜噜视频",
		SeriesTypeIDs: []int64{7},
		Items: []Card{
			{ID: 9, Name: "有链接", URL: "/vod/9.html"},
			{ID: 42, Name: "普通播放"},
			{ID: 43, Name: "剧集", TypeID: 7},
			{Name: "无ID"},
		},
	})

	if !strings.Contains(got, `class="lulu-rank-card" href="/vod/9.html"`) {
		t.Errorf("resolved URL must win:\n%s", got)
	}
	if !strings.Contains(got, `class="lulu-rank-card" href="/play/42/1/1.html"`) {
		t.Errorf("id-based play link missing:\n%s", got)
	}
	if !strings.Contains(got, `class="lulu-rank-card" href="/series/43"`) {
		t.Errorf("series-type id-based link missing:\n%s", got)
	}
	if !strings.Contains(got, `class="lulu-rank-card" href="#"`) {
		t.Errorf("no-url-no-id card must fall back to #:\n%s", got)
	}
}

// TestRenderAdInsertion locks the v11 grid-ad insertion: an ad renders after
// every 4th card (4/8/12/16), cycling through InsertAds, capped at 4 insertions.
func TestRenderAdInsertion(t *testing.T) {
	items := make([]Card, 20)
	for i := range items {
		items[i] = Card{ID: int64(i + 1), Name: "片", URL: "/vod/" + strconv.Itoa(i+1) + ".html"}
	}
	got := render(t, Page{
		SiteName:  "噜噜视频",
		Items:     items,
		InsertAds: []AdItem{{URL: "https://example.test/ad", Image: "/ad/1.jpg", Text: "广告位"}},
	})

	if n := strings.Count(got, "lulu-browse__item--ad"); n != 4 {
		t.Errorf("inserted ad count = %d, want 4:\n%s", n, got)
	}
	if !strings.Contains(got, `class="lulu-rank-adcard lulu-browse__inserted-ad"`) {
		t.Errorf("inserted ad card missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong class="lulu-rank-adcard__title">广告位</strong>`) {
		t.Errorf("inserted ad title missing:\n%s", got)
	}

	// No ads configured → no insertion.
	noAds := render(t, Page{SiteName: "噜噜视频", Items: items[:10]})
	if strings.Contains(noAds, "lulu-browse__item--ad") {
		t.Errorf("no-ad page must not render inserted ads:\n%s", noAds)
	}
}

// TestRenderNoPosterUsesPlaceholder asserts a card with a no-pic poster renders
// the placeholder image.
func TestRenderNoPosterUsesPlaceholder(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Card{
			{ID: 1, Name: "无图", URL: "/vod/1.html"},
			{ID: 2, Name: "占位图", Pic: "nopic.jpg", URL: "/vod/2.html"},
			{ID: 3, Name: "有图", Pic: "/img/3.jpg", URL: "/vod/3.html"},
		},
	})

	if n := strings.Count(got, PlaceholderPoster); n != 2 {
		t.Errorf("placeholder poster count = %d, want 2:\n%s", n, got)
	}
	if !strings.Contains(got, `src="/img/3.jpg"`) {
		t.Errorf("real poster must render:\n%s", got)
	}
}

// TestRenderPagerWindowAndBoundaries asserts the pager renders prev/next, a
// clamped window of page numbers, and disables prev/next at the boundaries.
func TestRenderPagerWindowAndBoundaries(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		Items:      []Card{{ID: 1, Name: "x", URL: "/vod/1.html"}},
		Pagination: Pagination{Page: 5, TotalPages: 10},
	})

	if !strings.Contains(got, `href="?page=4"`) {
		t.Errorf("prev page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="?page=6"`) {
		t.Errorf("next page link missing:\n%s", got)
	}
	for _, n := range []int{3, 4, 6, 7} {
		if !strings.Contains(got, `href="?page=`+strconv.Itoa(n)+`"`) {
			t.Errorf("page number %d link missing:\n%s", n, got)
		}
	}
	if !strings.Contains(got, `<span class="lulu-browse__pager-num is-on" role="listitem" aria-current="page">5</span>`) {
		t.Errorf("current page marker missing:\n%s", got)
	}

	first := render(t, Page{
		SiteName:   "噜噜视频",
		Items:      []Card{{ID: 1, Name: "x", URL: "/vod/1.html"}},
		Pagination: Pagination{Page: 1, TotalPages: 3},
	})
	if !strings.Contains(first, `class="lulu-browse__pager-btn lulu-browse__pager-btn--prev" type="button" disabled`) {
		t.Errorf("first page prev must be disabled:\n%s", first)
	}
	last := render(t, Page{
		SiteName:   "噜噜视频",
		Items:      []Card{{ID: 1, Name: "x", URL: "/vod/1.html"}},
		Pagination: Pagination{Page: 3, TotalPages: 3},
	})
	if !strings.Contains(last, `class="lulu-browse__pager-btn lulu-browse__pager-btn--next" type="button" disabled`) {
		t.Errorf("last page next must be disabled:\n%s", last)
	}
}

// TestRenderDocumentTitleFallback locks the <title> composition: explicit Title
// wins, then PageTitle - SiteName, then PageTitle alone.
func TestRenderDocumentTitleFallback(t *testing.T) {
	explicit := render(t, Page{SiteName: "噜噜视频", PageTitle: "热门", Title: "自定义标题"})
	if !strings.Contains(explicit, "<title>自定义标题</title>") {
		t.Errorf("explicit title missing:\n%s", explicit)
	}
	composed := render(t, Page{SiteName: "噜噜视频", PageTitle: "热门"})
	if !strings.Contains(composed, "<title>热门 - 噜噜视频</title>") {
		t.Errorf("composed title missing:\n%s", composed)
	}
	bare := render(t, Page{})
	if !strings.Contains(bare, "<title>热门</title>") {
		t.Errorf("bare title missing:\n%s", bare)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu rank page: round-trips and carries the id/type_id/class/tag and
// series_type_ids fields used by the fallbacks.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:      "噜噜视频",
		Title:         "热门 - 噜噜视频",
		Description:   "示例描述",
		Keywords:      "热门",
		Canonical:     "https://example.test/label/rank",
		Robots:        "index,follow",
		Lang:          "zh-Hans",
		PageTitle:     "热门",
		Channels:      []NavItem{{Name: "电影", Href: "/type/1"}},
		SeriesTypeIDs: []int64{7},
		Items: []Card{{
			ID:        42,
			TypeID:    7,
			Name:      "第一集",
			Pic:       "/img/1.jpg",
			PicThumb:  "/img/1_t.jpg",
			TypeLabel: "电影",
			Class:     "动作,犯罪",
		}},
		Pagination: Pagination{Page: 1, PerPage: 24, Total: 120, TotalPages: 5},
		TopSlides:  []Slide{{Title: "广告", Image: "/ad/1.jpg", URL: "https://example.test/ad"}},
		InsertAds:  []AdItem{{URL: "https://example.test/ad", Image: "/ad/1.jpg", Text: "广告位"}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"title":"热门 - 噜噜视频"`,
		`"canonical":"https://example.test/label/rank"`,
		`"series_type_ids":[7]`,
		`"id":42`,
		`"type_id":7`,
		`"pic_thumb":"/img/1_t.jpg"`,
		`"class":"动作,犯罪"`,
		`"per_page":24`,
		`"total":120`,
		`"total_pages":5`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n got: %s", want, b)
		}
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestPageLinksWindow locks the rank pager windowing algorithm: up to 5 pages,
// centered on the current page, clamped to [1,total].
func TestPageLinksWindow(t *testing.T) {
	cases := []struct {
		page, total int
		want        []int
	}{
		{1, 1, nil},
		{1, 3, []int{1, 2, 3}},
		{1, 10, []int{1, 2, 3, 4, 5}},
		{5, 10, []int{3, 4, 5, 6, 7}},
		{10, 10, []int{6, 7, 8, 9, 10}},
	}
	for _, c := range cases {
		got := Pagination{Page: c.page, TotalPages: c.total}.PageLinks()
		var nums []int
		for _, l := range got {
			nums = append(nums, l.Num)
			if l.Active != (l.Num == c.page) {
				t.Errorf("PageLinks(%d,%d): link %d active=%v", c.page, c.total, l.Num, l.Active)
			}
		}
		if !reflect.DeepEqual(nums, c.want) {
			t.Errorf("PageLinks(%d,%d) = %v, want %v", c.page, c.total, nums, c.want)
		}
	}
}
