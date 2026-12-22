package vodlast

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p LastPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderNoJSFirstScreen asserts the kanju /vod/last page is a standalone
// HTML document whose header bar, h1 and content are served server-side,
// escaped, with no <script> dependency at all.
func TestRenderNoJSFirstScreen(t *testing.T) {
	const title = `合成 <影片> "标题" & 详情`
	got := render(t, LastPage{
		SiteName:  "看剧站",
		Title:     title,
		Canonical: "https://example.test/vod/last",
		Groups: []Group{
			{Type: TypeLink{ID: 1, Name: "电影", En: "movie"}, Items: []Item{{ID: 1, Name: "第一集", Year: 2026, Area: "大陆"}}},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;影片&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+" - 看剧站</title>") {
		t.Errorf("escaped title with site suffix missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-page__title\">"+escaped+"</h1>") {
		t.Errorf("escaped title missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, "<span class=\"k-page__bar-title\">"+escaped+"</span>") {
		t.Errorf("escaped title missing from header bar:\n%s", got)
	}
	if strings.Contains(got, "<影片>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page k-last" data-k-page="last">`) {
		t.Errorf("kanju last page shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/vod/last">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
}

// TestRenderMetadata asserts title/keywords/description/canonical/robots and
// hreflang alternates render as static server-side markup.
func TestRenderMetadata(t *testing.T) {
	got := render(t, LastPage{
		SiteName:    "看剧站",
		Title:       "视频",
		Keywords:    "最近更新,最新影片",
		Description: "看剧站全站最近更新影片列表",
		Canonical:   "https://example.test/vod/last",
		Robots:      "index,follow",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/vod/last"}, {Lang: "en", Href: "/en/vod/last"}},
	})

	if !strings.Contains(got, `<title>视频 - 看剧站</title>`) {
		t.Errorf("document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="最近更新,最新影片">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="看剧站全站最近更新影片列表">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/vod/last">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/vod/last">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/vod/last">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
}

// TestRenderEscapesContent asserts section/group names and card fields are
// escaped and unsafe URL schemes are neutralized by html/template.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, LastPage{
		Title: "视频",
		Groups: []Group{
			{
				Type: TypeLink{ID: 1, Name: `动作 <b>分类</b> & 冒险`, En: "action"},
				Items: []Item{
					{ID: 1, Name: "第一集 <b>危险</b>", Remarks: "更新中 & 热", Sub: "简介 & 更多", Pic: "https://cdn.test/a.jpg?x=1&y=2"},
					{ID: 2, Name: "第二集", PicThumb: "/thumb/2.jpg", URL: "javascript:alert(1)"},
				},
			},
		},
	})

	if strings.Contains(got, "<b>危险</b>") || strings.Contains(got, "<b>分类</b>") {
		t.Errorf("embedded markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "动作 &lt;b&gt;分类&lt;/b&gt; &amp; 冒险") {
		t.Errorf("escaped group name missing:\n%s", got)
	}
	if !strings.Contains(got, "第一集 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped item name missing:\n%s", got)
	}
	if !strings.Contains(got, "更新中 &amp; 热") {
		t.Errorf("ampersand in remarks not escaped:\n%s", got)
	}
	if !strings.Contains(got, "简介 &amp; 更多") {
		t.Errorf("ampersand in sub meta not escaped:\n%s", got)
	}
	if !strings.Contains(got, `src="https://cdn.test/a.jpg?x=1&amp;y=2"`) {
		t.Errorf("ampersand in poster src not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	// pic_thumb is honored as the poster fallback.
	if !strings.Contains(got, `src="/thumb/2.jpg"`) {
		t.Errorf("pic thumb fallback not rendered:\n%s", got)
	}
}

// TestRenderGroups asserts the grouped sections render with the「最新」heading,
// the "更多" link only for real categories (type.id > 0), and the card grid.
func TestRenderGroups(t *testing.T) {
	got := render(t, LastPage{
		SiteName: "看剧站",
		Title:    "视频",
		Groups: []Group{
			{Type: TypeLink{ID: 1, Name: "电影", En: "movie"}, Items: []Item{{ID: 11, Name: "片一"}}},
			{Type: TypeLink{ID: 0, Name: "全站", En: ""}, Items: []Item{{ID: 22, Name: "片二"}}},
		},
	})

	if !strings.Contains(got, `<h2 class="k-sec__title">最新电影</h2>`) {
		t.Errorf("group section heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-sec__more" href="/type/movie.html" title="电影">更多</a>`) {
		t.Errorf("更多 category link missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="k-sec__title">最新全站</h2>`) {
		t.Errorf("all-site fallback heading missing:\n%s", got)
	}
	if strings.Contains(got, `href="/type/.html"`) {
		t.Errorf("empty-en category must not produce a broken url_type link:\n%s", got)
	}
	// The all-site fallback (type.id == 0) must not render a 更多 link.
	if n := strings.Count(got, "k-sec__more"); n != 1 {
		t.Errorf("expected exactly one 更多 link (type.id>0), got %d:\n%s", n, got)
	}
	if !strings.Contains(got, `href="/play/11/1/1.html"`) {
		t.Errorf("card play link missing:\n%s", got)
	}
}

// TestRenderEmptyState asserts a group-less page renders the server-side
// placeholder and no groups/grid, still without JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, LastPage{SiteName: "看剧站", Title: "视频"})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-last__groups") {
		t.Errorf("empty page must not render group sections:\n%s", got)
	}
	if strings.Contains(got, "k-lcard") {
		t.Errorf("empty page must not render cards:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}

	// Custom empty text is honored.
	got = render(t, LastPage{SiteName: "看剧站", Title: "视频", EmptyText: "暂无影片"})
	if !strings.Contains(got, `>暂无影片<`) {
		t.Errorf("custom empty text not honored:\n%s", got)
	}
}

// TestRenderErrorState asserts a non-empty Error renders the role=alert error
// placeholder and suppresses the groups, empty placeholder and cards entirely.
func TestRenderErrorState(t *testing.T) {
	got := render(t, LastPage{
		SiteName: "看剧站",
		Title:    "视频",
		Error:    "分类列表加载失败",
		Groups: []Group{
			{Type: TypeLink{ID: 1, Name: "电影"}, Items: []Item{{ID: 1, Name: "片一"}}},
		},
	})

	if !strings.Contains(got, `<div class="k-rail-empty k-last__error" role="alert">分类列表加载失败</div>`) {
		t.Errorf("error placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-last__groups") || strings.Contains(got, "k-lcard") {
		t.Errorf("error state must suppress groups and cards:\n%s", got)
	}
	if strings.Contains(got, "暂无内容") {
		t.Errorf("error state must not render the empty placeholder:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("error first screen must not depend on JavaScript:\n%s", got)
	}

	// Default error text when Error is empty but the page is otherwise forced
	// (ErrorOr fallback exercised directly, no rendering of the default path).
	if got := (LastPage{Error: ""}).ErrorOr(); got != DefaultErrorText {
		t.Errorf("ErrorOr() = %q, want %q", got, DefaultErrorText)
	}
}

// TestRenderCardFields asserts the card title/meta/poster/lock badges render
// server-side: pic falls back to pic_thumb then placeholder, name_fallback
// supplies the title, remarks renders the badge, and sub derives year · area.
func TestRenderCardFields(t *testing.T) {
	got := render(t, LastPage{
		SiteName: "看剧站",
		Title:    "视频",
		Groups: []Group{
			{
				Type: TypeLink{ID: 1, Name: "电影"},
				Items: []Item{
					{ID: 1, Name: "普通片", Pic: "/img/1.jpg", Remarks: "更新至 12 集", Sub: "第一季"},
					{ID: 2, NameFallback: "回退标题", Year: 2023, Area: "大陆"},
					{ID: 3, Name: "VIP片", TypeIsVipExclusive: true, VodPointsPlay: 50},
				},
			},
		},
	})

	if !strings.Contains(got, `src="/img/1.jpg"`) {
		t.Errorf("card poster missing:\n%s", got)
	}
	if !strings.Contains(got, `>更新至 12 集<`) {
		t.Errorf("card remarks badge missing:\n%s", got)
	}
	if !strings.Contains(got, `>第一季<`) {
		t.Errorf("card sub meta missing:\n%s", got)
	}
	if !strings.Contains(got, `>回退标题<`) {
		t.Errorf("name_fallback title missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/static/images/placeholder/poster-1.svg"`) {
		t.Errorf("poster placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `2023 · 大陆`) {
		t.Errorf("year · area derivation missing:\n%s", got)
	}
	if !strings.Contains(got, `k-lcard__lock--vip`) {
		t.Errorf("VIP lock badge missing:\n%s", got)
	}
	if !strings.Contains(got, `k-lcard__lock--coins`) {
		t.Errorf("coins lock badge missing:\n%s", got)
	}
	if !strings.Contains(got, `>50<`) {
		t.Errorf("coins price missing:\n%s", got)
	}
}

// TestRenderCoverStyle asserts the poster aspect-ratio style renders only when
// both cover dimensions are positive.
func TestRenderCoverStyle(t *testing.T) {
	got := render(t, LastPage{
		Title:  "视频",
		Groups: []Group{{Type: TypeLink{ID: 1, Name: "电影"}, Items: []Item{{ID: 1, Name: "片", CoverW: 2, CoverH: 3}}}},
	})
	if !strings.Contains(got, `style="aspect-ratio: 2 / 3; --k-cover-ratio: 2 / 3; height: auto;"`) {
		t.Errorf("poster cover-ratio style missing:\n%s", got)
	}

	got = render(t, LastPage{
		Title:  "视频",
		Groups: []Group{{Type: TypeLink{ID: 1, Name: "电影"}, Items: []Item{{ID: 1, Name: "片"}}}},
	})
	if strings.Contains(got, "aspect-ratio:") {
		t.Errorf("poster style must be absent without cover dimensions:\n%s", got)
	}
}

// TestItemHelpers locks the card field resolution helpers.
func TestItemHelpers(t *testing.T) {
	if got := (Item{Name: "正名"}).NameValue(); got != "正名" {
		t.Errorf("NameValue = %q, want 正名", got)
	}
	if got := (Item{NameFallback: "回退"}).NameValue(); got != "回退" {
		t.Errorf("NameValue fallback = %q, want 回退", got)
	}
	if got := (Item{Pic: "/a.jpg", PicThumb: "/t.jpg"}).PicValue(); got != "/a.jpg" {
		t.Errorf("PicValue = %q, want /a.jpg", got)
	}
	if got := (Item{PicThumb: "/t.jpg"}).PicValue(); got != "/t.jpg" {
		t.Errorf("PicValue fallback = %q, want /t.jpg", got)
	}

	if got := (Item{ID: 7}).CardHref(); got != "/play/7/1/1.html" {
		t.Errorf("CardHref default = %q, want /play/7/1/1.html", got)
	}
	if got := (Item{ID: 7, URL: "/custom"}).CardHref(); got != "/custom" {
		t.Errorf("CardHref override = %q, want /custom", got)
	}
	if got := (Item{}).CardHref(); got != "#" {
		t.Errorf("CardHref empty = %q, want #", got)
	}

	cases := []struct {
		it   Item
		want string
	}{
		{Item{Sub: "副题", Year: 2026, Area: "大陆"}, "副题"},
		{Item{Sub: "正名", Name: "正名", Year: 2026, Area: "大陆"}, "2026 · 大陆"}, // sub == name → derive
		{Item{Blurb: "简介", Name: "正名"}, "简介"},
		{Item{Name: "正名", Year: 2026, Area: "大陆"}, "2026 · 大陆"},
		{Item{Name: "正名", Year: 2026}, "2026"},
		{Item{Name: "正名", Area: "大陆"}, "大陆"},
		{Item{Name: "正名"}, ""},
	}
	for i, c := range cases {
		if got := c.it.SubValue(); got != c.want {
			t.Errorf("case %d SubValue = %q, want %q", i, got, c.want)
		}
	}

	if got := (Item{VodPointsPlay: 50, VodPoints: 30}).CoinPrice(); got != 50 {
		t.Errorf("CoinPrice = %d, want 50", got)
	}
	if got := (Item{VodPoints: 30}).CoinPrice(); got != 30 {
		t.Errorf("CoinPrice fallback = %d, want 30", got)
	}
	if !(Item{TypeIsVipExclusive: true}).HasVip() {
		t.Errorf("HasVip should be true")
	}
	if !(Item{TypeIsVipExclusive: true}).Locked() || !(Item{VodPoints: 1}).Locked() {
		t.Errorf("Locked should be true for vip or coins")
	}
	if (Item{}).Locked() {
		t.Errorf("Locked should be false when no lock")
	}
	if !(Item{CoverW: 2, CoverH: 3}).HasCoverStyle() {
		t.Errorf("HasCoverStyle should be true with both dimensions")
	}
	if (Item{CoverW: 2}).HasCoverStyle() || (Item{CoverH: 3}).HasCoverStyle() {
		t.Errorf("HasCoverStyle should be false with a single dimension")
	}
}

// TestGroupTypeHref locks the section "更多" URL resolution and the section
// heading derivation.
func TestGroupTypeHref(t *testing.T) {
	if got := (Group{Type: TypeLink{ID: 1, En: "movie"}}).TypeHref(); got != "/type/movie.html" {
		t.Errorf("TypeHref en = %q, want /type/movie.html", got)
	}
	if got := (Group{Type: TypeLink{ID: 1, En: "movie", Href: "/custom"}}).TypeHref(); got != "/custom" {
		t.Errorf("TypeHref override = %q, want /custom", got)
	}
	if got := (Group{Type: TypeLink{ID: 0}}).TypeHref(); got != "#" {
		t.Errorf("TypeHref no-en = %q, want #", got)
	}
	if got := (Group{Type: TypeLink{ID: 1, Name: "电影"}}).SectionTitle(); got != "最新电影" {
		t.Errorf("SectionTitle = %q, want 最新电影", got)
	}
}

// TestDocumentTitleAndDefaults locks the page-level defaults (title, lang, more
// text) and the document-title suffix.
func TestDocumentTitleAndDefaults(t *testing.T) {
	p := LastPage{}
	if got := p.TitleOr(); got != "视频" {
		t.Errorf("TitleOr = %q, want 视频", got)
	}
	if got := p.LangOr(); got != "zh-Hans" {
		t.Errorf("LangOr = %q, want zh-Hans", got)
	}
	if got := p.MoreText(); got != "更多" {
		t.Errorf("MoreText = %q, want 更多", got)
	}
	if got := p.DocumentTitle(); got != "视频" {
		t.Errorf("DocumentTitle without site = %q, want 视频", got)
	}
	if got := (LastPage{SiteName: "看剧站"}).DocumentTitle(); got != "视频 - 看剧站" {
		t.Errorf("DocumentTitle with site = %q, want 视频 - 看剧站", got)
	}
}

// TestLastPageJSONContract locks the wire shape the internal page API must
// produce: exact field names and a lossless round-trip.
func TestLastPageJSONContract(t *testing.T) {
	const wire = `{
	  "site_name":"看剧站",
	  "title":"视频",
	  "keywords":"最近更新,最新影片",
	  "description":"看剧站全站最近更新影片列表",
	  "canonical":"/vod/last",
	  "robots":"index,follow",
	  "lang":"zh-Hans",
	  "alternates":[{"lang":"zh-Hans","href":"/vod/last"}],
	  "groups":[{"type":{"id":1,"name":"电影","en":"movie"},"items":[{"id":1,"name":"片一","year":2026,"area":"大陆"},{"id":2,"name":"片二","pic_thumb":"/t/2.jpg","type_is_vip_exclusive":true,"vod_points_play":50}]}],
	  "empty_text":"暂无内容"
	}`

	var p LastPage
	if err := json.Unmarshal([]byte(wire), &p); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if p.SiteName != "看剧站" || p.Title != "视频" || p.Lang != "zh-Hans" {
		t.Errorf("top-level fields not decoded: %+v", p)
	}
	if len(p.Groups) != 1 || p.Groups[0].Type.ID != 1 || p.Groups[0].Type.En != "movie" {
		t.Errorf("groups not decoded: %+v", p.Groups)
	}
	if len(p.Groups[0].Items) != 2 || p.Groups[0].Items[0].ID != 1 || p.Groups[0].Items[0].Area != "大陆" {
		t.Errorf("items not decoded: %+v", p.Groups[0].Items)
	}
	if !p.Groups[0].Items[1].TypeIsVipExclusive || p.Groups[0].Items[1].VodPointsPlay != 50 {
		t.Errorf("item enrichments not decoded: %+v", p.Groups[0].Items[1])
	}
	if len(p.Alternates) != 1 || p.Alternates[0].Lang != "zh-Hans" {
		t.Errorf("alternates not decoded: %+v", p.Alternates)
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"site_name"`, `"description"`, `"canonical"`, `"alternates"`,
		`"groups"`, `"type"`, `"items"`, `"pic_thumb"`, `"type_is_vip_exclusive"`,
		`"vod_points_play"`, `"empty_text"`,
	} {
		if !strings.Contains(string(b), key) {
			t.Errorf("wire key %s missing from JSON:\n%s", key, b)
		}
	}
	for _, leak := range []string{`"SiteName"`, `"LastPage"`, `"NameFallback"`, `"TypeIsVipExclusive"`, `"VodPoints"`} {
		if strings.Contains(string(b), leak) {
			t.Errorf("Go field name leaked into JSON: %s\n%s", leak, b)
		}
	}

	var back LastPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal round-trip: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestTemplateName locks the lookup name: ParseFS names the template by its
// base name ("last.html"), which is the exact value the internal page API must
// return in page.Model.Template once the render embed glob includes
// templates/kanju/vod_last/*.html.
func TestTemplateName(t *testing.T) {
	if lastTmpl.Name() != "last.html" {
		t.Errorf("template base name = %q, want %q", lastTmpl.Name(), "last.html")
	}
	if lastTmpl.Lookup("last.html") == nil {
		t.Errorf("Lookup(%q) is nil", "last.html")
	}
	if lastTmpl.Lookup("card") == nil {
		t.Errorf("card sub-template missing")
	}
}
