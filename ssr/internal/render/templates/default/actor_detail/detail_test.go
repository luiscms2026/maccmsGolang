package actordetail

import (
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

func sampleActor() Actor {
	return Actor{
		ID:        42,
		Name:      "张三",
		URL:       "/actor/42.html",
		Pic:       "/pic/42.jpg",
		Content:   "<p>这是一段<b>介绍</b>文字</p>",
		Sex:       "男",
		Area:      "中国内地",
		Birthday:  "1990-01-01",
		BirthArea: "北京",
		Height:    "180cm",
		Weight:    "70kg",
		Blood:     "O",
		Starsign:  "白羊座",
		School:    "中央戏剧学院",
		Alias:     "三哥",
		Works:     "《代表作一》、《代表作二》",
		Up:        128,
	}
}

// TestRenderActorDetailNoJSFirstScreen locks the default theme actor detail
// first screen: a standalone document whose title, description, canonical,
// robots, og/twitter meta and hreflang alternates are server-rendered and
// escaped, with the actor-detail body class, the actor name heading and no
// <script> (JSON-LD is intentionally omitted per D05 H.3, pending author
// decision).
func TestRenderActorDetailNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "默认站",
		Title:       `合成 <演员> "标题" & 详情`,
		Description: "合成描述 <meta>",
		Canonical:   "https://example.test/actor/42.html",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates: []Alternate{
			{Lang: "en", Href: "https://example.test/en/actor/42.html"},
		},
		Actor: sampleActor(),
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escapedTitle = "合成 &lt;演员&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escapedTitle+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `content="合成描述 &lt;meta&gt;"`) {
		t.Errorf("escaped description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/actor/42.html"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `content="index,follow"`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="https://example.test/en/actor/42.html">`) {
		t.Errorf("hreflang alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `class="actor-detail-csr-body"`) {
		t.Errorf("actor detail body class missing:\n%s", got)
	}
	if !strings.Contains(got, `<h3 class="title show-pc">张三</h3>`) {
		t.Errorf("actor name heading missing:\n%s", got)
	}
	if strings.Contains(got, "<演员>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
}

// TestActorDetailSocialMeta locks the v11 social_meta('actor', …) og/twitter
// output: og:type profile, summary_large_image card, with the title/description/
// url/image filled and no JSON-LD.
func TestActorDetailSocialMeta(t *testing.T) {
	got := render(t, Page{
		SiteName:    "默认站",
		Description: "演员简介",
		Canonical:   "https://example.test/actor/42.html",
		Actor:       sampleActor(),
	})

	if !strings.Contains(got, `<meta property="og:type" content="profile">`) {
		t.Errorf("og:type profile missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:title" content="张三">`) {
		t.Errorf("og:title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:image" content="/pic/42.jpg">`) {
		t.Errorf("og:image missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="twitter:card" content="summary_large_image">`) {
		t.Errorf("twitter:card missing:\n%s", got)
	}
	if strings.Contains(got, "application/ld+json") {
		t.Errorf("JSON-LD must be omitted (D05 H.3):\n%s", got)
	}
}

// TestActorDetailDocumentTitleFallback locks the v11 title rule:
// {actor.name} - {site.name}, then the bare name, then 演员.
func TestActorDetailDocumentTitleFallback(t *testing.T) {
	if got := (Page{Title: "明星 - 默认站", Actor: Actor{Name: "张三"}, SiteName: "默认站"}).DocumentTitle(); got != "明星 - 默认站" {
		t.Errorf("explicit title = %q", got)
	}
	if got := (Page{Actor: Actor{Name: "张三"}, SiteName: "默认站"}).DocumentTitle(); got != "张三 - 默认站" {
		t.Errorf("fallback title = %q, want %q", got, "张三 - 默认站")
	}
	if got := (Page{Actor: Actor{Name: "张三"}}).DocumentTitle(); got != "张三" {
		t.Errorf("bare name title = %q", got)
	}
	if got := (Page{}).DocumentTitle(); got != "演员" {
		t.Errorf("empty title = %q", got)
	}
}

// TestActorDetailMetaDescriptionStripsAndTruncates locks the v11 meta
// description derivation: actor.content striptags + substring 150, and an
// explicit Description wins.
func TestActorDetailMetaDescriptionStripsAndTruncates(t *testing.T) {
	long := strings.Repeat("长", 200)
	got := (Page{Actor: Actor{Content: "<p>" + long + "</p>"}}).MetaDescription()
	if got != strings.Repeat("长", 150) {
		t.Errorf("meta description not stripped/truncated to 150: len=%d", len([]rune(got)))
	}
	if got := (Page{Description: "显式描述", Actor: Actor{Content: "<p>内容</p>"}}).MetaDescription(); got != "显式描述" {
		t.Errorf("explicit description = %q", got)
	}
}

// TestActorDetailHeroCard locks the hero card: the up count, the meta line
// (sex/area bare, the rest labelled, joined by " / "), the stripped+truncated
// short bio and the portrait image.
func TestActorDetailHeroCard(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Actor: sampleActor()})

	if !strings.Contains(got, `<em class="digg_num">128</em>`) {
		t.Errorf("up count missing:\n%s", got)
	}
	if !strings.Contains(got, `data-mid="8" data-type="up"`) {
		t.Errorf("digg data attributes missing:\n%s", got)
	}
	if !strings.Contains(got, `<li class="data">男 / 中国内地 / 生日：1990-01-01 / 出生地：北京 / 身高：180cm / 体重：70kg / 血型：O / 星座：白羊座 / 毕业院校：中央戏剧学院</li>`) {
		t.Errorf("hero meta line missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `class="desc hidden_xs">这是一段介绍文字`) {
		t.Errorf("stripped short bio missing:\n%s", got)
	}
	if !strings.Contains(got, `<img class="vodlist_thumb" src="/pic/42.jpg" alt="张三" loading="lazy">`) {
		t.Errorf("portrait image missing:\n%s", got)
	}
}

// TestActorDetailShortBioFallback locks the 暂无简介 placeholder and the 100
// rune truncation.
func TestActorDetailShortBioFallback(t *testing.T) {
	if got := (Actor{}).ShortBio(); got != noBio {
		t.Errorf("empty short bio = %q, want %q", got, noBio)
	}
	long := strings.Repeat("介", 120)
	if got := (Actor{Content: long}).ShortBio(); len([]rune(got)) != 100 {
		t.Errorf("short bio length = %d, want 100", len([]rune(got)))
	}
}

// TestActorDetailContentStripped locks the rich-text divergence: the full
// 个人介绍 body is rendered as stripped plain text, so no markup (including
// script) is injected, and the 个人资料 fields render with their labels.
func TestActorDetailContentStripped(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Actor: Actor{
			Name:    "张三",
			Content: "<p>第一段</p><script>alert(1)</script><img src=x onerror=alert(2)>",
			Sex:     "男",
			Alias:   "三哥",
		},
	})

	if strings.Contains(got, "<script") || strings.Contains(got, "<img") || strings.Contains(got, "onerror") {
		t.Errorf("content markup was not stripped:\n%s", got)
	}
	if !strings.Contains(got, `<div class="content_body">第一段alert(1)</div>`) {
		t.Errorf("stripped content body missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>性别：</span>男`) {
		t.Errorf("性别 field missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>别名：</span>三哥`) {
		t.Errorf("别名 field missing:\n%s", got)
	}
	if !strings.Contains(got, "<h2>个人介绍</h2>") {
		t.Errorf("个人介绍 heading missing:\n%s", got)
	}
}

// TestActorDetailRelatedVods locks the 相关作品 section: the 代表作品 text and
// the related-vod card grid (mid=1 essentials), and the 暂无相关作品 empty
// placeholder when there are none.
func TestActorDetailRelatedVods(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Actor:    Actor{Name: "张三", Works: "《片一》、《片二》"},
		RelatedVods: []RelatedVod{
			{ID: 1, Name: "影片A", URL: "/vod/1.html", Thumb: "/pic/v1.jpg", Remarks: "已完结", Sub: "美国 & 中国"},
			{ID: 2, Name: "影片B", URL: "/vod/2.html"},
		},
	})

	if !strings.Contains(got, "<h3>代表作品</h3>") || !strings.Contains(got, "<p>《片一》、《片二》</p>") {
		t.Errorf("代表作品 missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/1.html"`) || !strings.Contains(got, `href="/vod/2.html"`) {
		t.Errorf("related vod links missing:\n%s", got)
	}
	if !strings.Contains(got, `<img src="/pic/v1.jpg" alt="影片A" loading="lazy">`) {
		t.Errorf("related vod thumb missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="pic_text">已完结</span>`) {
		t.Errorf("related vod remarks badge missing:\n%s", got)
	}
	if !strings.Contains(got, "美国 &amp; 中国") {
		t.Errorf("related vod subtitle not escaped:\n%s", got)
	}

	empty := render(t, Page{SiteName: "默认站", Actor: Actor{Name: "张三"}})
	if !strings.Contains(empty, `暂无相关作品`) {
		t.Errorf("related-vod empty placeholder missing:\n%s", empty)
	}
}

// TestActorDetailRoles locks the 参演角色 section: the role row (演员/简介/片名),
// the blurb fallback chain (remarks → content striptags substring 220 → 未填写),
// the 片名 未填写 fallback and the empty placeholder.
func TestActorDetailRoles(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Actor:    Actor{Name: "张三"},
		Roles: []Role{
			{ID: 10, Name: "角色甲", URL: "/role/10.html", Pic: "/pic/r10.jpg", VodName: "影片A", Remarks: "主角简介"},
			{ID: 11, Name: "角色乙", URL: "/role/11.html", Content: strings.Repeat("介", 300)},
			{ID: 12, Name: "角色丙", URL: "/role/12.html"},
		},
	})

	if !strings.Contains(got, `<h2>参演角色</h2>`) {
		t.Errorf("参演角色 heading missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/role/10.html"`) || !strings.Contains(got, `<h4 class="title">角色甲</h4>`) {
		t.Errorf("role row missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>演员：</span> 张三`) {
		t.Errorf("role actor name missing:\n%s", got)
	}
	// remarks wins for the blurb.
	if !strings.Contains(got, `<span>简介：</span> 主角简介`) {
		t.Errorf("role blurb from remarks missing:\n%s", got)
	}
	// content fallback truncated to 220 for the second row.
	blurb220 := strings.Repeat("介", 220)
	if !strings.Contains(got, `<span>简介：</span> `+blurb220) {
		t.Errorf("role blurb from content (truncated 220) missing:\n%s", got)
	}
	// empty blurb and empty vod_name fall back to 未填写.
	if !strings.Contains(got, `<span>简介：</span> 未填写`) {
		t.Errorf("role blurb 未填写 fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `《未填写》`) {
		t.Errorf("role vod_name 未填写 fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `《影片A》`) {
		t.Errorf("role vod_name missing:\n%s", got)
	}

	empty := render(t, Page{SiteName: "默认站", Actor: Actor{Name: "张三"}})
	if !strings.Contains(empty, `暂无参演角色`) {
		t.Errorf("role empty placeholder missing:\n%s", empty)
	}
}

// TestActorDetailErrorState locks the server-rendered error state: when Error
// is set the page renders a friendly notice and none of the detail content.
func TestActorDetailErrorState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Error: "该演员已下架", Actor: sampleActor()})

	if !strings.Contains(got, `<div class="no-data mac-actor-detail__error" role="alert">`) {
		t.Errorf("error state container missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="nodata-txt">该演员已下架</p>`) {
		t.Errorf("error text missing:\n%s", got)
	}
	if strings.Contains(got, "actor_ber") || strings.Contains(got, "参演角色") {
		t.Errorf("detail content must not render in the error state:\n%s", got)
	}
}

// TestActorDetailCounterMarkers locks the four hidden hit-counter markers with
// data-mid="8" (issue #827).
func TestActorDetailCounterMarkers(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Actor: sampleActor()})

	for _, typ := range []string{"hits", "hits_day", "hits_week", "hits_month"} {
		want := `data-mid="8" data-id="42" data-type="` + typ + `"`
		if !strings.Contains(got, want) {
			t.Errorf("counter marker %q missing:\n%s", typ, got)
		}
	}
}

// TestActorDetailEscaping locks context escaping: ampersands are escaped and
// unsafe URL schemes are neutralized (never emitted as javascript:).
func TestActorDetailEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "默认站",
		Canonical: "https://example.test/actor/1.html?a=1&b=2",
		Actor:     Actor{Name: "张三 & 李四", Pic: "/pic/1.jpg"},
		RelatedVods: []RelatedVod{
			{Name: "危险", URL: "javascript:alert(1)"},
		},
	})

	if !strings.Contains(got, `href="https://example.test/actor/1.html?a=1&amp;b=2"`) {
		t.Errorf("canonical ampersand not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestActorDetailRelatedVodHrefFallback locks the factory-default url_rule.vod
// fallback and the "#" last resort.
func TestActorDetailRelatedVodHrefFallback(t *testing.T) {
	if got := (RelatedVod{URL: "/x", ID: 1}).Href(); got != "/x" {
		t.Errorf("explicit URL = %q", got)
	}
	if got := (RelatedVod{ID: 7}).Href(); got != "/vod/7.html" {
		t.Errorf("vod URL fallback = %q", got)
	}
	if got := (RelatedVod{}).Href(); got != "#" {
		t.Errorf("empty URL = %q", got)
	}
}

// TestActorDetailRoleHrefFallback locks the factory-default url_rule.role
// fallback and the "#" last resort.
func TestActorDetailRoleHrefFallback(t *testing.T) {
	if got := (Role{URL: "/x", ID: 1}).Href(); got != "/x" {
		t.Errorf("explicit URL = %q", got)
	}
	if got := (Role{ID: 7}).Href(); got != "/role/7.html" {
		t.Errorf("role URL fallback = %q", got)
	}
	if got := (Role{}).Href(); got != "#" {
		t.Errorf("empty URL = %q", got)
	}
}
