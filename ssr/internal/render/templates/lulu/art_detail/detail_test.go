package art_detail

import (
	"encoding/json"
	"reflect"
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
		SiteName:    "噜噜小说",
		Title:       "测试小说 - 噜噜小说",
		Description: "合成简介",
		Keywords:    "都市,玄幻",
		Canonical:   "https://example.test/art/1.html",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		DetailName:  "详情",
		BackHref:    "/art",
		Art: Art{
			ID:        1,
			Name:      "测试小说",
			Pic:       "https://example.test/cover/1.jpg",
			PicThumb:  "https://example.test/thumb/1.jpg",
			Remarks:   "连载中",
			Blurb:     "这是一个测试小说的简介",
			Hits:      123,
			UpdatedAt: "2025-01-01 12:00:00",
			Pages: []Page{
				{Page: 1, Title: "第一章"},
				{Page: 2, Title: "第二章"},
			},
		},
	}
}

func TestRenderArtDetailNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, "<h1>测试小说</h1>") {
		t.Errorf("novel name missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `<a class="novel-detail-page__primary-action" href="/art/1/1">开始阅读</a>`) {
		t.Errorf("read action link missing:\n%s", got)
	}
	if !strings.Contains(got, `class="lulu-novel-compact__btn is-back" href="/art"`) {
		t.Errorf("back link missing:\n%s", got)
	}
	if !strings.Contains(got, `aria-label="返回上一层"`) {
		t.Errorf("back button aria-label missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 id="novel-dir-title" class="vv-section-layout__title">全部章节</h2>`) {
		t.Errorf("directory heading missing:\n%s", got)
	}
}

func TestRenderArtDetailMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "<title>测试小说 - 噜噜小说</title>") {
		t.Errorf("title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成简介">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="都市,玄幻">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/art/1.html"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang missing:\n%s", got)
	}

	// Open Graph / Twitter cards (v11 seo_meta.twig → SocialMeta, kind=art).
	for _, want := range []string{
		`<meta property="og:type" content="article">`,
		`<meta property="og:title" content="测试小说">`,
		`<meta property="og:description" content="合成简介">`,
		`<meta property="og:url" content="https://example.test/art/1.html">`,
		`<meta property="og:image" content="https://example.test/cover/1.jpg">`,
		`<meta name="twitter:card" content="summary_large_image">`,
		`<meta name="twitter:title" content="测试小说">`,
		`<meta name="twitter:description" content="合成简介">`,
		`<meta name="twitter:image" content="https://example.test/cover/1.jpg">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("social meta missing %q:\n%s", want, got)
		}
	}
}

func TestRenderArtDetailMetadataRows(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "<dt>最新章节</dt>") {
		t.Errorf("latest chapter row missing:\n%s", got)
	}
	if !strings.Contains(got, "第二章") {
		t.Errorf("latest chapter title missing:\n%s", got)
	}
	if !strings.Contains(got, "<dt>更新时间</dt>") {
		t.Errorf("updated-at row missing:\n%s", got)
	}
	if !strings.Contains(got, "2025-01-01 12:00:00") {
		t.Errorf("updated-at value missing:\n%s", got)
	}
	if !strings.Contains(got, "<dt>浏览</dt>") {
		t.Errorf("hits row missing:\n%s", got)
	}
	if !strings.Contains(got, `data-mac-hits-id="1">123<`) {
		t.Errorf("hits value or data-mac-hits-id missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>小说</span>`) {
		t.Errorf("小说 badge missing:\n%s", got)
	}
	if !strings.Contains(got, "<span>连载中</span>") {
		t.Errorf("remarks badge missing:\n%s", got)
	}

	// Latest chapter / updated-at rows are omitted when absent.
	empty := render(t, DetailPage{SiteName: "噜噜小说", Art: Art{Name: "小说"}})
	if strings.Contains(empty, "<dt>最新章节</dt>") || strings.Contains(empty, "<dt>更新时间</dt>") {
		t.Errorf("absent latest/updated rows must not render:\n%s", empty)
	}
}

func TestRenderArtDetailNoCoverOmitsSocialImage(t *testing.T) {
	got := render(t, DetailPage{SiteName: "噜噜小说", Art: Art{Name: "无封面小说"}})
	if strings.Contains(got, "og:image") || strings.Contains(got, "twitter:image") {
		t.Errorf("novel without a cover must not emit og:image/twitter:image:\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:type" content="article">`) {
		t.Errorf("og:type must still be present for a named novel:\n%s", got)
	}
}

func TestRenderArtDetailEscapes(t *testing.T) {
	const evil = `合成 <小说> "标题" & 详情`
	got := render(t, DetailPage{
		SiteName: "噜噜小说",
		Art: Art{
			Name:    evil,
			Blurb:   "简介 <b>加粗</b>",
			Remarks: "备注 <u>下划线</u>",
			Pages: []Page{
				{Page: 1, Title: "章节 <i>斜体</i>"},
			},
		},
	})

	// h1 title is the novel name, escaped.
	const escaped = "合成 &lt;小说&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<h1>"+escaped+"</h1>") {
		t.Errorf("escaped novel name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<小说>") {
		t.Errorf("raw markup in name was not escaped:\n%s", got)
	}
	// blurb is escaped text.
	if strings.Contains(got, "<b>加粗</b>") {
		t.Errorf("blurb markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "简介 &lt;b&gt;加粗&lt;/b&gt;") {
		t.Errorf("escaped blurb missing:\n%s", got)
	}
	// remarks badge is escaped text.
	if strings.Contains(got, "备注 <u>下划线</u>") {
		t.Errorf("remarks markup was not escaped:\n%s", got)
	}
	// chapter title is escaped text.
	if strings.Contains(got, "章节 <i>斜体</i>") {
		t.Errorf("chapter title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "章节 &lt;i&gt;斜体&lt;/i&gt;") {
		t.Errorf("escaped chapter title missing:\n%s", got)
	}
}

func TestRenderArtDetailLinkEscaping(t *testing.T) {
	got := render(t, DetailPage{
		SiteName:  "噜噜小说",
		Canonical: "https://example.test/art/1.html?a=1&b=2",
		Art: Art{
			ID:   1,
			Name: "小说",
			Pic:  "https://example.test/cover/1.jpg?x=1&y=2",
			Pages: []Page{
				{Page: 1, Title: "第一章"},
			},
		},
		PopupAds: []AdItem{
			{Label: "广告", Image: "https://ad.test/i.jpg?a=1&b=2", URL: "https://ad.test/c?a=1&b=2"},
		},
	})

	if !strings.Contains(got, `href="https://example.test/art/1.html?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `src="https://example.test/cover/1.jpg?x=1&amp;y=2"`) {
		t.Errorf("ampersand in cover src not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="https://ad.test/c?a=1&amp;b=2"`) {
		t.Errorf("ampersand in popup ad href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `src="https://ad.test/i.jpg?a=1&amp;b=2"`) {
		t.Errorf("ampersand in popup ad image src not escaped:\n%s", got)
	}
}

func TestRenderArtDetailUnsafeScheme(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: "噜噜小说",
		Art: Art{
			ID:   1,
			Name: "小说",
			Pic:  "javascript:alert(1)",
			Pages: []Page{
				{Page: 1, Title: "第一章"},
			},
		},
		PopupAds: []AdItem{{Label: "广告", Image: "javascript:alert(2)", URL: "javascript:alert(3)"}},
	})

	// The cover <img src> and the popup <a href>/<img src> are URL attributes
	// and must be neutralized by html/template. (The og:image/twitter:image meta
	// `content` is inert text and is covered by the metadata tests instead.)
	if strings.Contains(got, `src="javascript:`) || strings.Contains(got, `href="javascript:`) {
		t.Errorf("unsafe URL scheme emitted in a URL attribute:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

func TestRenderArtDetailEmptyState(t *testing.T) {
	got := render(t, DetailPage{})

	if !strings.Contains(got, "<title>文章详情</title>") {
		t.Errorf("empty title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, "<h1>未命名小说</h1>") {
		t.Errorf("empty novel h1 fallback missing:\n%s", got)
	}
	if !strings.Contains(got, "暂无封面") {
		t.Errorf("empty cover placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, "暂无简介") {
		t.Errorf("empty intro placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, "暂无章节") {
		t.Errorf("empty directory placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, "0 / 0 章") {
		t.Errorf("empty chapter count missing:\n%s", got)
	}
	if !strings.Contains(got, `class="novel-detail-page__intro is-empty"`) {
		t.Errorf("empty intro is-empty class missing:\n%s", got)
	}
	// No chapters → the read action is a disabled span, never a link.
	if strings.Contains(got, `<a class="novel-detail-page__primary-action"`) {
		t.Errorf("empty novel must render a disabled read action, not a link:\n%s", got)
	}
	if !strings.Contains(got, `class="novel-detail-page__primary-action is-disabled" aria-disabled="true">开始阅读</span>`) {
		t.Errorf("disabled read action missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	// Back href falls back to /art (v11 back_href default).
	if !strings.Contains(got, `class="lulu-novel-compact__btn is-back" href="/art"`) {
		t.Errorf("empty back href must fall back to /art:\n%s", got)
	}
}

func TestRenderArtDetailChapters(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: "噜噜小说",
		Art: Art{
			ID:   42,
			Name: "测试小说",
			Pages: []Page{
				{Page: 1, Title: "第一章"},
				{Page: 2},       // title fallback 第2章
				{Title: "无编号章"}, // page fallback to loop index 3
				{Page: 12, Title: "第十二章"},
			},
		},
	})

	if !strings.Contains(got, "4 / 4 章") {
		t.Errorf("chapter count missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="novel-detail-page__primary-action" href="/art/42/1">开始阅读</a>`) {
		t.Errorf("read action must link the first page:\n%s", got)
	}
	for _, link := range []string{`href="/art/42/1"`, `href="/art/42/2"`, `href="/art/42/3"`, `href="/art/42/12"`} {
		if !strings.Contains(got, link) {
			t.Errorf("chapter link %q missing:\n%s", link, got)
		}
	}
	// v11 zero-padding: numbers below 10 render as 01..09.
	for _, pad := range []string{">01<", ">02<", ">03<", ">12<"} {
		if !strings.Contains(got, pad) {
			t.Errorf("padded chapter number %q missing:\n%s", pad, got)
		}
	}
	// Chapter titles fall back to 第{n}章 when empty.
	if !strings.Contains(got, "<strong>第一章</strong>") ||
		!strings.Contains(got, "<strong>第2章</strong>") ||
		!strings.Contains(got, "<strong>无编号章</strong>") ||
		!strings.Contains(got, "<strong>第十二章</strong>") {
		t.Errorf("chapter titles/fallbacks missing:\n%s", got)
	}
}

func TestRenderArtDetailNopicDetection(t *testing.T) {
	cases := []struct {
		name string
		art  Art
	}{
		{"db placeholder", Art{Name: "小说", Pic: "[db:123]"}},
		{"nopic name", Art{Name: "小说", Pic: "https://x/nopic.jpg"}},
		{"no_pic name", Art{Name: "小说", Pic: "https://x/no_pic.jpg"}},
		{"nopic prefix", Art{Name: "小说", Pic: "https://x/nopic.1.jpg"}},
		{"no_pic prefix", Art{Name: "小说", Pic: "https://x/no_pic.1.jpg"}},
		{"empty pic", Art{Name: "小说"}},
	}
	for _, c := range cases {
		if got := c.art.Cover(); got != "" {
			t.Errorf("%s: Cover() = %q, want empty (placeholder)", c.name, got)
		}
	}

	if got, want := (Art{Name: "小说", Pic: "https://x/real.jpg"}).Cover(), "https://x/real.jpg"; got != want {
		t.Errorf("valid pic Cover() = %q, want %q", got, want)
	}
	if got, want := (Art{Name: "小说", PicThumb: "https://x/thumb.jpg"}).Cover(), "https://x/thumb.jpg"; got != want {
		t.Errorf("pic_thumb fallback Cover() = %q, want %q", got, want)
	}

	// Render-level: a nopic row still shows the server-side placeholder.
	got := render(t, DetailPage{SiteName: "噜噜小说", Art: Art{Name: "小说", Pic: "https://x/nopic.jpg"}})
	if !strings.Contains(got, "暂无封面") {
		t.Errorf("nopic cover must render the placeholder:\n%s", got)
	}
	if strings.Contains(got, "nopic.jpg") {
		t.Errorf("nopic cover must not be emitted as an image src:\n%s", got)
	}
}

func TestRenderArtDetailPopAd(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: "噜噜小说",
		Art:      Art{Name: "小说"},
		PopupAds: []AdItem{
			{Label: "无图弹窗"},
			{Label: "弹窗一", Image: "https://ad.test/pop.jpg", URL: "https://ad.test/click"},
		},
	})

	if strings.Contains(got, "无图弹窗") {
		t.Errorf("image-less popup ad must be filtered out:\n%s", got)
	}
	if !strings.Contains(got, "弹窗一") {
		t.Errorf("image-bearing popup ad must render:\n%s", got)
	}
	if !strings.Contains(got, "data-k-novel-popup-ad") {
		t.Errorf("popup ad slot marker missing:\n%s", got)
	}

	// No popup ads → no popup section at all (v11 `{% if _popup_pad %}`).
	noAd := render(t, DetailPage{SiteName: "噜噜小说", Art: Art{Name: "小说"}})
	if strings.Contains(noAd, "data-k-novel-popup-ad") {
		t.Errorf("absent popup ad must render no popup section:\n%s", noAd)
	}
}

func TestArtChapterHelpers(t *testing.T) {
	a := Art{ID: 7, Pages: []Page{{Page: 3, Title: "第三章"}, {Title: "第四章"}}}
	if got, want := a.FirstPage(), 3; got != want {
		t.Errorf("FirstPage() = %d, want %d", got, want)
	}
	if got, want := a.LatestTitle(), "第四章"; got != want {
		t.Errorf("LatestTitle() = %q, want %q", got, want)
	}
	if got, want := a.ReadHref(), "/art/7/3"; got != want {
		t.Errorf("ReadHref() = %q, want %q", got, want)
	}
	if got, want := a.ChapterHref(3), "/art/7/3"; got != want {
		t.Errorf("ChapterHref(3) = %q, want %q", got, want)
	}

	empty := Art{}
	if empty.HasPages() {
		t.Errorf("empty art must not report pages")
	}
	if got, want := empty.PageCount(), 0; got != want {
		t.Errorf("empty PageCount() = %d, want %d", got, want)
	}
	if got, want := empty.FirstPage(), 1; got != want {
		t.Errorf("empty FirstPage() = %d, want %d", got, want)
	}
	if empty.ReadHref() != "" {
		t.Errorf("empty ReadHref() = %q, want empty", empty.ReadHref())
	}

	// Page number fallback (v11 p.page|default(loop.index)).
	if got, want := (Page{}).Number(4), 4; got != want {
		t.Errorf("Page{}.Number(4) = %d, want %d", got, want)
	}
	if got, want := (Page{Page: 9}).Number(1), 9; got != want {
		t.Errorf("Page{9}.Number(1) = %d, want %d", got, want)
	}

	// Chapter title fallback (v11 T.t('read_chapter_n') 第{n}章).
	if got, want := (Page{}).ChapterTitle(5), "第5章"; got != want {
		t.Errorf("Page{}.ChapterTitle(5) = %q, want %q", got, want)
	}
	if got, want := (Page{Title: "序章"}).ChapterTitle(1), "序章"; got != want {
		t.Errorf("Page{序章}.ChapterTitle(1) = %q, want %q", got, want)
	}
}

func TestDocTitleFallback(t *testing.T) {
	if got, want := (DetailPage{SiteName: "噜噜小说", Art: Art{Name: "小说名"}}).DocTitle(), "小说名 - 噜噜小说"; got != want {
		t.Errorf("DocTitle() fallback = %q, want %q", got, want)
	}
	if got, want := (DetailPage{SiteName: "噜噜小说", DetailName: "详情", Art: Art{Name: "小说名"}}).DocTitle(), "小说名_详情 - 噜噜小说"; got != want {
		t.Errorf("DocTitle() with detail_name = %q, want %q", got, want)
	}
	if got, want := (DetailPage{}).DocTitle(), "文章详情"; got != want {
		t.Errorf("DocTitle() empty = %q, want %q", got, want)
	}
	if got, want := (DetailPage{Art: Art{Name: "小说名"}}).DocTitle(), "小说名"; got != want {
		t.Errorf("DocTitle() without site = %q, want %q", got, want)
	}
	if got, want := (DetailPage{Title: "自定义标题", Art: Art{Name: "小说名"}}).DocTitle(), "自定义标题"; got != want {
		t.Errorf("DocTitle() explicit = %q, want %q", got, want)
	}
}

func TestArtDetailJSONContract(t *testing.T) {
	p := DetailPage{
		SiteName:    "噜噜小说",
		Title:       "测试小说 - 噜噜小说",
		Description: "合成简介",
		Keywords:    "都市,玄幻",
		Canonical:   "https://example.test/art/1.html",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		DetailName:  "详情",
		BackHref:    "/art",
		Art: Art{
			ID:        1,
			Name:      "测试小说",
			Pic:       "https://example.test/cover/1.jpg",
			PicThumb:  "https://example.test/thumb/1.jpg",
			Remarks:   "连载中",
			Blurb:     "简介",
			Hits:      123,
			UpdatedAt: "2025-01-01 12:00:00",
			Pages: []Page{
				{Page: 1, Title: "第一章"},
				{Page: 2, Title: "第二章"},
			},
		},
		PopupAds: []AdItem{{URL: "https://ad.test/1", Label: "弹窗广告", Image: "https://ad.test/1.jpg"}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"噜噜小说","title":"测试小说 - 噜噜小说","description":"合成简介","keywords":"都市,玄幻","canonical":"https://example.test/art/1.html","robots":"index,follow","lang":"zh-Hans","detail_name":"详情","back_href":"/art","art":{"id":1,"name":"测试小说","pic":"https://example.test/cover/1.jpg","pic_thumb":"https://example.test/thumb/1.jpg","remarks":"连载中","blurb":"简介","hits":123,"updated_at":"2025-01-01 12:00:00","pages":[{"page":1,"title":"第一章"},{"page":2,"title":"第二章"}]},"popup_ads":[{"url":"https://ad.test/1","label":"弹窗广告","image":"https://ad.test/1.jpg"}]}`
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

func TestArtDetailJSONOmittedWhenEmpty(t *testing.T) {
	p := DetailPage{SiteName: "噜噜小说", Art: Art{Name: "小说名"}}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got := string(b)
	for _, key := range []string{`"title"`, `"description"`, `"keywords"`, `"canonical"`, `"robots"`, `"lang"`, `"detail_name"`, `"back_href"`, `"remarks"`, `"blurb"`, `"hits"`, `"updated_at"`, `"pages"`, `"pic"`, `"pic_thumb"`, `"popup_ads"`} {
		if strings.Contains(got, key) {
			t.Errorf("unset field %s must be omitted, got: %s", key, got)
		}
	}
}
