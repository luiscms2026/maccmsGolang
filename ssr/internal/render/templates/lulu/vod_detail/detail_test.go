package vod_detail

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func render(t *testing.T, p DetailPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

func countSubstr(s, sub string) int {
	return strings.Count(s, sub)
}

// fullPage returns a populated detail page for positive-path assertions.
func fullPage() DetailPage {
	return DetailPage{
		SiteName:    "噜噜视频",
		Title:       "剧名 - 噜噜视频",
		Description: "合成描述",
		Keywords:    "动作,悬疑",
		Canonical:   "https://example.test/vod/1.html",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		DetailName:  "详情",
		TypeName:    "电影",
		MoreHref:    "/type/1",
		Vod: Vod{
			ID:       1,
			Name:     "第一集",
			Pic:      "https://example.test/poster/1.jpg",
			Content:  "剧情介绍",
			Director: "导演甲",
			Year:     "2025",
			Area:     "美国",
			Remarks:  "更新至10集",
			Tags:     []string{"动作", "悬疑"},
		},
		PlayHref: "/play/1-1-1.html",
		Prev:     &Sibling{ID: 0, Name: "上一集", Href: "/vod/0.html"},
		Next:     &Sibling{ID: 2, Name: "下一集", Href: "/vod/2.html"},
		Related: []RelatedItem{
			{ID: 2, Name: "相关一", Pic: "https://example.test/poster/2.jpg", Href: "/vod/2.html", Category: "电影", Tags: []string{"动作"}},
			{ID: 3, Name: "相关二", Href: "/vod/3.html"},
		},
	}
}

func TestRenderDetailNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, "<h1>第一集</h1>") {
		t.Errorf("vod name missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `<a class="video-detail-page__play" href="/play/1-1-1.html">立即播放</a>`) {
		t.Errorf("play link missing:\n%s", got)
	}
	if !strings.Contains(got, `class="site-header__compact-button is-back is-previous" href="/type/1"`) {
		t.Errorf("back link missing:\n%s", got)
	}
	if !strings.Contains(got, `aria-label="返回上一层"`) {
		t.Errorf("back button aria-label missing:\n%s", got)
	}
}

func TestRenderDetailMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "<title>剧名 - 噜噜视频</title>") {
		t.Errorf("title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="动作,悬疑">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/vod/1.html"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang missing:\n%s", got)
	}

	// Open Graph / Twitter cards (v11 seo_meta.twig → SocialMeta).
	for _, want := range []string{
		`<meta property="og:type" content="video.other">`,
		`<meta property="og:title" content="第一集">`,
		`<meta property="og:description" content="合成描述">`,
		`<meta property="og:url" content="https://example.test/vod/1.html">`,
		`<meta property="og:image" content="https://example.test/poster/1.jpg">`,
		`<meta name="twitter:card" content="summary_large_image">`,
		`<meta name="twitter:title" content="第一集">`,
		`<meta name="twitter:description" content="合成描述">`,
		`<meta name="twitter:image" content="https://example.test/poster/1.jpg">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("social meta missing %q:\n%s", want, got)
		}
	}
}

func TestRenderDetailNoImageOmitsSocialImage(t *testing.T) {
	got := render(t, DetailPage{SiteName: "噜噜视频", Vod: Vod{Name: "无封面剧集"}})
	if strings.Contains(got, "og:image") || strings.Contains(got, "twitter:image") {
		t.Errorf("vod without a poster must not emit og:image/twitter:image:\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:type" content="video.other">`) {
		t.Errorf("og:type must still be present for a named vod:\n%s", got)
	}
}

func TestRenderDetailEscapesContent(t *testing.T) {
	const evil = `合成 <影片> "标题" & 详情`
	got := render(t, DetailPage{
		SiteName: "噜噜视频",
		Vod: Vod{
			Name:     evil,
			Content:  "第一集 <b>危险</b>",
			Blurb:    "简介 & <i>斜体</i>",
			Tags:     []string{"<危险>", "A&B"},
			Remarks:  "备注 <u>下划线</u>",
			Director: "导演 & 副手",
		},
	})

	// h1 title is the vod name, escaped.
	const escaped = "合成 &lt;影片&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<h1>"+escaped+"</h1>") {
		t.Errorf("escaped vod name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<影片>") {
		t.Errorf("raw markup in name was not escaped:\n%s", got)
	}
	// content is escaped text (documented divergence from v11 |raw).
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("content markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一集 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped content missing:\n%s", got)
	}
	// tag labels are escaped text and link via encoded search hrefs.
	if strings.Contains(got, "<危险>") {
		t.Errorf("tag markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;危险&gt;") {
		t.Errorf("escaped tag label missing:\n%s", got)
	}
	if !strings.Contains(got, "A&amp;B") {
		t.Errorf("ampersand in tag label not escaped:\n%s", got)
	}
	if strings.Contains(got, "备注 <u>下划线</u>") {
		t.Errorf("summary remarks markup was not escaped:\n%s", got)
	}
}

func TestRenderDetailLinkEscaping(t *testing.T) {
	got := render(t, DetailPage{
		SiteName:  "噜噜视频",
		Vod:       Vod{Name: "链接页", Tags: []string{"标签"}},
		PlayHref:  "/play/1-1-1.html?x=1&y=2",
		Canonical: "https://example.test/vod/1.html?a=1&b=2",
		Prev:      &Sibling{Name: "上", Href: "/vod/0?x=1&y=2"},
		Related: []RelatedItem{
			{Name: "危险协议", Href: "javascript:alert(1)"},
			{Name: "带参数", Href: "/vod/2?x=1&y=2"},
		},
	})

	if !strings.Contains(got, `href="/play/1-1-1.html?x=1&amp;y=2"`) {
		t.Errorf("ampersand in play href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/vod/1.html?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/0?x=1&amp;y=2"`) {
		t.Errorf("ampersand in sibling href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/2?x=1&amp;y=2"`) {
		t.Errorf("ampersand in related href not escaped:\n%s", got)
	}
	// html/template neutralizes unsafe URL schemes instead of emitting them.
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

func TestRenderDetailEmptyState(t *testing.T) {
	got := render(t, DetailPage{})

	if !strings.Contains(got, "<title>视频详情</title>") {
		t.Errorf("empty vod title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, "<h1>视频详情</h1>") {
		t.Errorf("empty vod h1 fallback missing:\n%s", got)
	}
	if !strings.Contains(got, "暂无封面") {
		t.Errorf("empty poster placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, "暂无更多") {
		t.Errorf("empty prev sibling placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "is-next") {
		t.Errorf("absent next sibling must render nothing:\n%s", got)
	}
	// No play href resolves to "#" exactly like v11 when the vod has no id.
	if !strings.Contains(got, `href="#"`) {
		t.Errorf("empty play href must fall back to #:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}

	// v11 empty related skeleton: twelve cards, numbered 1..12, category "推荐".
	if n := countSubstr(got, `class="vv-video-card"`); n != 12 {
		t.Errorf("empty related skeleton card count = %d, want 12:\n%s", n, got)
	}
	for _, num := range []string{"相关推荐 1", "相关推荐 5", "相关推荐 12"} {
		if !strings.Contains(got, num) {
			t.Errorf("empty skeleton numbered title %q missing:\n%s", num, got)
		}
	}
	if !strings.Contains(got, `class="vv-video-card__category">推荐<`) {
		t.Errorf("empty skeleton category fallback 推荐 missing:\n%s", got)
	}
}

func TestRenderDetailSummaryAndAuthor(t *testing.T) {
	v := Vod{Director: "  导演甲  , 副导演", Year: "2025", Area: "美国", Remarks: "更新至10集"}
	if got, want := v.Author(), "导演甲"; got != want {
		t.Errorf("Author() = %q, want %q", got, want)
	}
	if got, want := v.Summary(), "作者：导演甲 · 2025 · 美国 · 更新至10集"; got != want {
		t.Errorf("Summary() = %q, want %q", got, want)
	}

	// Director empty → falls back to first actor.
	v2 := Vod{Actor: "李四, 王五"}
	if got, want := v2.Author(), "李四"; got != want {
		t.Errorf("Author() actor fallback = %q, want %q", got, want)
	}

	// "0"/empty year and area are filtered out (v11 _ya block).
	v3 := Vod{Director: "导演", Year: "0", Area: ""}
	if got, want := v3.Summary(), "作者：导演"; got != want {
		t.Errorf("Summary() with filtered year/area = %q, want %q", got, want)
	}

	got := render(t, DetailPage{Vod: v})
	if !strings.Contains(got, "作者：导演甲 · 2025 · 美国 · 更新至10集") {
		t.Errorf("summary not rendered:\n%s", got)
	}
}

func TestRenderDetailTruncatesRelatedAndTags(t *testing.T) {
	// v11 slices related to 24, detail tags to 8 and per-item tags to 2.
	tags9 := make([]string, 9)
	for i := range tags9 {
		tags9[i] = "标签" + string(rune('A'+i))
	}
	related30 := make([]RelatedItem, 30)
	for i := range related30 {
		related30[i] = RelatedItem{
			ID:   int64(i + 1),
			Name: "相关" + string(rune('A'+i%26)),
			Href: "/vod/" + strconv.Itoa(i+1) + ".html",
			Tags: []string{"甲", "乙", "丙"},
		}
	}

	got := render(t, DetailPage{
		SiteName: "噜噜视频",
		Vod:      Vod{Name: "剧名", Tags: tags9},
		Related:  related30,
	})

	if n := countSubstr(got, `class="vv-video-card"`); n != 24 {
		t.Errorf("related card count = %d, want 24 (v11 slice(0,24)):\n%s", n, got)
	}
	if strings.Contains(got, "相关Z") {
		t.Errorf("related item beyond the 24 cap leaked:\n%s", got)
	}
	if n := countSubstr(got, `<a href="/search?wd=`); n != 8 {
		t.Errorf("detail tag link count = %d, want 8 (v11 slice(0,8)):\n%s", n, got)
	}
	if n := countSubstr(got, `<span class="vv-video-card__tag">`); n != 48 {
		t.Errorf("related tag span count = %d, want 48 (24 items × 2 tags):\n%s", n, got)
	}
}

func TestRenderDetailSiblingFallback(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: "噜噜视频",
		Vod:      Vod{Name: "剧名"},
		Prev:     &Sibling{},
		Next:     &Sibling{},
	})

	if strings.Contains(got, `href=""`) {
		t.Errorf("empty sibling href must not render href=\"\":\n%s", got)
	}
	// Prev/Next names fall back to v11's default labels.
	if !strings.Contains(got, `<strong>上一个视频</strong>`) {
		t.Errorf("prev name fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong>下一个视频</strong>`) {
		t.Errorf("next name fallback missing:\n%s", got)
	}
}

func TestRenderDetailRelatedLinkFallback(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: "噜噜视频",
		Vod:      Vod{Name: "剧名"},
		Related: []RelatedItem{
			{Name: "仅URL", URL: "/vod/7.html"},
			{Title: "仅标题无链接"},
		},
	})

	// URL fallback (v11 it.url) is used when Href is empty.
	if !strings.Contains(got, `href="/vod/7.html"`) {
		t.Errorf("related URL fallback missing:\n%s", got)
	}
	// Name falls back to Title (v11 it.title).
	if !strings.Contains(got, "仅标题无链接") {
		t.Errorf("related title fallback missing:\n%s", got)
	}
	// No href/url at all → "#", never href="".
	if strings.Contains(got, `href=""`) {
		t.Errorf("related item with no link must fall back to #, not href=\"\":\n%s", got)
	}
}

func TestRenderDetailAdImageFilter(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: "噜噜视频",
		Vod:      Vod{Name: "剧名"},
		IconAds: []AdItem{
			{Label: "无图图标广告"},
			{Label: "有图图标广告", Image: "https://ad.test/icon.jpg"},
		},
		BannerAds: []AdItem{
			{Label: "无图横幅广告"},
			{Label: "有图横幅广告", Image: "https://ad.test/banner.jpg"},
		},
	})

	if strings.Contains(got, "无图图标广告") {
		t.Errorf("image-less icon ad must be filtered out:\n%s", got)
	}
	if strings.Contains(got, "无图横幅广告") {
		t.Errorf("image-less banner ad must be filtered out:\n%s", got)
	}
	if !strings.Contains(got, "有图图标广告") || !strings.Contains(got, "有图横幅广告") {
		t.Errorf("image-bearing ads must render:\n%s", got)
	}
}

func TestRenderDetailInsertAds(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: "噜噜视频",
		Vod:      Vod{Name: "剧名"},
		Related: []RelatedItem{
			{Name: "一", Href: "/vod/1.html"},
			{Name: "二", Href: "/vod/2.html"},
			{Name: "三", Href: "/vod/3.html"},
			{Name: "四", Href: "/vod/4.html"},
		},
		InsertAds: []AdItem{
			{Label: "插入广告A", Image: "https://ad.test/a.jpg"},
			{Label: "插入广告B", Image: "https://ad.test/b.jpg"},
		},
	})

	// Positions 2 and 4 (1-based) each insert one ad; A after item 2, B after
	// item 4.
	if adCards := countSubstr(got, "vv-ad-card__action"); adCards != 2 {
		t.Errorf("insert ad card count = %d, want 2:\n%s", adCards, got)
	}
	if !strings.Contains(got, "插入广告A") || !strings.Contains(got, "插入广告B") {
		t.Errorf("insert ad labels missing:\n%s", got)
	}
	if idxA, idxB := strings.Index(got, "插入广告A"), strings.Index(got, "插入广告B"); idxA == -1 || idxB == -1 || idxA > idxB {
		t.Errorf("insert ads out of order (A should precede B):\n%s", got)
	}

	// No insert ads → no ad card in the related grid.
	noAd := render(t, DetailPage{SiteName: "噜噜视频", Vod: Vod{Name: "剧名"}, Related: []RelatedItem{{Name: "一", Href: "/vod/1.html"}}})
	if strings.Contains(noAd, "vv-ad-card__action") {
		t.Errorf("no insert ads must render no ad card:\n%s", noAd)
	}
}

func TestInsertAdAfterWraparound(t *testing.T) {
	ads := []AdItem{{Label: "A"}, {Label: "B"}, {Label: "C"}}
	cases := []struct {
		zeroBased int
		want      string
	}{
		{0, ""},  // pos 1 → none
		{1, "A"}, // pos 2 → idx 0
		{2, ""},  // pos 3 → none
		{3, "B"}, // pos 4 → idx 1
		{5, ""},  // pos 6 → none
		{6, "C"}, // pos 7 → idx 2
		{8, "A"}, // pos 9 → idx 0 (wraparound)
	}
	for _, c := range cases {
		ad := insertAdAfter(c.zeroBased, ads)
		if c.want == "" {
			if ad != nil {
				t.Errorf("insertAdAfter(%d) = %+v, want nil", c.zeroBased, ad)
			}
			continue
		}
		if ad == nil || ad.Label != c.want {
			t.Errorf("insertAdAfter(%d) = %+v, want label %q", c.zeroBased, ad, c.want)
		}
	}
	if insertAdAfter(1, nil) != nil {
		t.Errorf("insertAdAfter with empty ads must return nil")
	}
}

func TestDocTitleFallback(t *testing.T) {
	p := DetailPage{SiteName: "噜噜视频", Vod: Vod{Name: "剧名"}}
	if got, want := p.DocTitle(), "剧名 - 噜噜视频"; got != want {
		t.Errorf("DocTitle() fallback = %q, want %q", got, want)
	}
	if got := (DetailPage{Vod: Vod{Name: "剧名"}}).DocTitle(); got != "剧名" {
		t.Errorf("DocTitle() without site = %q, want %q", got, "剧名")
	}
	if got := (DetailPage{}).DocTitle(); got != "视频详情" {
		t.Errorf("DocTitle() empty = %q, want %q", got, "视频详情")
	}
	// v11 detail_name suffix: name_detail_name - site.
	if got, want := (DetailPage{SiteName: "噜噜视频", DetailName: "详情", Vod: Vod{Name: "剧名"}}).DocTitle(), "剧名_详情 - 噜噜视频"; got != want {
		t.Errorf("DocTitle() with detail_name = %q, want %q", got, want)
	}
}

func TestSearchHref(t *testing.T) {
	var p DetailPage
	if got, want := p.SearchHref("动作"), "/search?wd=%E5%8A%A8%E4%BD%9C"; got != want {
		t.Errorf("SearchHref(动作) = %q, want %q", got, want)
	}
	if got, want := p.SearchHref(""), "/search"; got != want {
		t.Errorf("SearchHref() = %q, want %q", got, want)
	}
}

func TestDetailPageJSONContract(t *testing.T) {
	p := DetailPage{
		SiteName:    "噜噜视频",
		Title:       "剧名 - 噜噜视频",
		Description: "合成描述",
		Keywords:    "动作,悬疑",
		Canonical:   "https://example.test/vod/1.html",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		DetailName:  "详情",
		TypeName:    "电影",
		MoreHref:    "/type/1",
		Vod: Vod{
			ID:       1,
			Name:     "第一集",
			Pic:      "https://example.test/poster/1.jpg",
			PicThumb: "https://example.test/thumb/1.jpg",
			Content:  "剧情介绍",
			Blurb:    "简介",
			Director: "导演甲",
			Actor:    "演员乙",
			Year:     "2025",
			Area:     "美国",
			Remarks:  "更新至10集",
			Tags:     []string{"动作", "悬疑"},
		},
		PlayHref: "/play/1-1-1.html",
		Prev:     &Sibling{ID: 0, Name: "上一集", Href: "/vod/0.html"},
		Next:     &Sibling{ID: 2, Name: "下一集", Href: "/vod/2.html"},
		Related: []RelatedItem{
			{ID: 2, Name: "相关一", Title: "相关一标题", Pic: "https://example.test/poster/2.jpg", PicThumb: "https://example.test/thumb/2.jpg", Href: "/vod/2.html", URL: "/vod/2.html", Category: "电影", Tags: []string{"动作", "悬疑", "冒险"}},
			{ID: 3, Name: "相关二", Href: "/vod/3.html"},
		},
		IconAds:   []AdItem{{URL: "https://ad.test/1", Label: "图标广告", Image: "https://ad.test/1.jpg"}},
		BannerAds: []AdItem{{URL: "https://ad.test/2", Label: "横幅广告", Image: "https://ad.test/2.jpg"}},
		InsertAds: []AdItem{{URL: "https://ad.test/3", Label: "插入广告", Image: "https://ad.test/3.jpg"}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"噜噜视频","title":"剧名 - 噜噜视频","description":"合成描述","keywords":"动作,悬疑","canonical":"https://example.test/vod/1.html","robots":"index,follow","lang":"zh-Hans","detail_name":"详情","type_name":"电影","more_href":"/type/1","vod":{"id":1,"name":"第一集","pic":"https://example.test/poster/1.jpg","pic_thumb":"https://example.test/thumb/1.jpg","content":"剧情介绍","blurb":"简介","director":"导演甲","actor":"演员乙","year":"2025","area":"美国","remarks":"更新至10集","tags":["动作","悬疑"]},"play_href":"/play/1-1-1.html","prev":{"id":0,"name":"上一集","href":"/vod/0.html"},"next":{"id":2,"name":"下一集","href":"/vod/2.html"},"related":[{"id":2,"name":"相关一","title":"相关一标题","pic":"https://example.test/poster/2.jpg","pic_thumb":"https://example.test/thumb/2.jpg","href":"/vod/2.html","url":"/vod/2.html","category":"电影","tags":["动作","悬疑","冒险"]},{"id":3,"name":"相关二","href":"/vod/3.html"}],"icon_ads":[{"url":"https://ad.test/1","label":"图标广告","image":"https://ad.test/1.jpg"}],"banner_ads":[{"url":"https://ad.test/2","label":"横幅广告","image":"https://ad.test/2.jpg"}],"insert_ads":[{"url":"https://ad.test/3","label":"插入广告","image":"https://ad.test/3.jpg"}]}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back DetailPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

func TestDetailPageJSONOmittedWhenEmpty(t *testing.T) {
	p := DetailPage{SiteName: "噜噜视频", Vod: Vod{Name: "剧名"}}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got := string(b)
	// Optional scalar/collection fields must be omitted when unset.
	for _, key := range []string{`"description"`, `"keywords"`, `"canonical"`, `"robots"`, `"lang"`, `"detail_name"`, `"type_name"`, `"more_href"`, `"play_href"`, `"prev"`, `"next"`, `"related"`, `"icon_ads"`, `"banner_ads"`, `"insert_ads"`} {
		if strings.Contains(got, key) {
			t.Errorf("unset field %s must be omitted, got: %s", key, got)
		}
	}
}
