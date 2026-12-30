package voddetail

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// render executes the default theme vod detail template for p and returns HTML.
func render(t *testing.T, p DetailPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// fullPage returns a synthetic vod detail page exercising every rendered block.
func fullPage() DetailPage {
	return DetailPage{
		SiteName:    "默认站",
		Title:       "示例影片 - 默认站",
		Description: "示例影片的描述",
		Keywords:    "动作,剧情",
		Canonical:   "https://example.test/vod/1.html",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Vod: Vod{
			ID:       1,
			Name:     "示例影片",
			Sub:      "第二季",
			Pic:      "https://example.test/upload/pic.jpg",
			Year:     "2024",
			Area:     "大陆",
			Classes:  []string{"动作", "剧情"},
			Remarks:  "更新至第10集",
			Blurb:    "一段简介 <b>文字</b> & 更多",
			Content:  "剧情内容 <b>富文本</b> & 转义",
			Score:    8.5,
			ScoreNum: 128,
			PlayURL:  "/play/1/1/1.html",
			DownURL:  "/down/1/1/1.html",
			Persons: Persons{
				Actor:    []string{"张三", "李四"},
				Director: []string{"王五"},
				Writer:   []string{"赵六"},
			},
			PlaySources: []PlaySource{
				{SID: 1, ShowName: "线路一", Episodes: []Episode{{NID: 1, Name: "第1集", URL: "/play/1/1/1.html"}, {NID: 2, Name: "第2集", URL: "/play/1/1/2.html"}}},
				{SID: 2, From: "备用源", Episodes: []Episode{{NID: 1, Name: "第1集", URL: "/play/1/2/1.html"}}},
			},
			DownSources: []DownSource{
				{SID: 1, ShowName: "下载源", Episodes: []Episode{{NID: 1, Name: "第1集", URL: "/down/1/1/1.html"}}},
			},
			Plots: []Plot{{Name: "第1集", Detail: "主角登场"}, {Name: "第2集", Detail: "剧情推进"}},
		},
		Actors: []Actor{
			{ID: 10, Name: "张三", Pic: "https://example.test/upload/a1.jpg", URL: "/actor/10.html"},
			{ID: 11, Name: "李四", URL: "/actor/11.html"},
		},
	}
}

// TestVodDetailDocumentShell locks the default theme document shell: a
// standalone HTML document with the default theme language, mobile viewport
// and the v11 detail-wrap body class.
func TestVodDetailDocumentShell(t *testing.T) {
	got := render(t, DetailPage{SiteName: "默认站", Vod: Vod{ID: 1, Name: "示例影片"}})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default theme document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="viewport" content="width=device-width, initial-scale=1.0">`) {
		t.Errorf("default theme viewport meta missing:\n%s", got)
	}
	if !strings.Contains(got, `class="detail-wrap"`) {
		t.Errorf("detail-wrap body class missing:\n%s", got)
	}
}

// TestVodDetailNoJSFirstScreen asserts the page is a standalone document whose
// title and vod name are server-rendered and escaped, with no <script>
// dependency at all.
func TestVodDetailNoJSFirstScreen(t *testing.T) {
	const name = `合成 <影片> "标题" & 详情`
	got := render(t, DetailPage{Title: "合成标题", Vod: Vod{ID: 1, Name: name}})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;影片&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<h1 class=\"title\">"+escaped) {
		t.Errorf("escaped vod name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<影片>") {
		t.Errorf("raw vod name markup was not escaped:\n%s", got)
	}
}

// TestVodDetailTitleFallback asserts TitleOr resolves the document title from
// Title, else vod name + site name, else site name alone.
func TestVodDetailTitleFallback(t *testing.T) {
	cases := []struct {
		name string
		p    DetailPage
		want string
	}{
		{"explicit", DetailPage{Title: "T", SiteName: "S", Vod: Vod{Name: "N"}}, "T"},
		{"name-site", DetailPage{SiteName: "S", Vod: Vod{Name: "N"}}, "N - S"},
		{"name-only", DetailPage{Vod: Vod{Name: "N"}}, "N"},
		{"site-only", DetailPage{SiteName: "S"}, "S"},
		{"detail-name-site", DetailPage{SiteName: "S", DetailName: "D", Vod: Vod{Name: "N"}}, "N_D - S"},
		{"detail-name-only", DetailPage{DetailName: "D", Vod: Vod{Name: "N"}}, "N_D"},
		{"explicit-overrides-detail-name", DetailPage{Title: "T", SiteName: "S", DetailName: "D", Vod: Vod{Name: "N"}}, "T"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.p.TitleOr(); got != tc.want {
				t.Errorf("TitleOr() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestVodDetailMetadata asserts description, keywords, canonical, robots and
// the v11 SocialMeta Open Graph / Twitter Card tags are rendered.
func TestVodDetailMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<title>示例影片 - 默认站</title>`) {
		t.Errorf("document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="示例影片的描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="动作,剧情">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/vod/1.html">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:type" content="video.other">`) {
		t.Errorf("og:type missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:title" content="示例影片">`) {
		t.Errorf("og:title missing (must be vod name, not document title):\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:url" content="https://example.test/vod/1.html">`) {
		t.Errorf("og:url missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:image" content="https://example.test/upload/pic.jpg">`) {
		t.Errorf("og:image missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="twitter:card" content="summary_large_image">`) {
		t.Errorf("twitter:card missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="twitter:title" content="示例影片">`) {
		t.Errorf("twitter:title missing:\n%s", got)
	}
}

// TestVodDetailHeroEscapes asserts the hero meta line, status, persons and
// blurb are rendered and escaped.
func TestVodDetailHeroEscapes(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "年份：</span>2024") {
		t.Errorf("year missing:\n%s", got)
	}
	if !strings.Contains(got, "地区：</span>大陆") {
		t.Errorf("area missing:\n%s", got)
	}
	if !strings.Contains(got, "类型：</span>动作 剧情") {
		t.Errorf("joined classes missing:\n%s", got)
	}
	if !strings.Contains(got, "状态：</span><span class=\"data_style\">更新至第10集</span>") {
		t.Errorf("status remark missing:\n%s", got)
	}
	if !strings.Contains(got, "主演：</span>张三、李四") {
		t.Errorf("joined actors missing:\n%s", got)
	}
	if !strings.Contains(got, "导演：</span>王五") {
		t.Errorf("director missing:\n%s", got)
	}
	if !strings.Contains(got, "编剧：</span>赵六") {
		t.Errorf("writer missing:\n%s", got)
	}
	if !strings.Contains(got, "简介：</span><span>一段简介 &lt;b&gt;文字&lt;/b&gt; &amp; 更多</span>") {
		t.Errorf("escaped blurb missing:\n%s", got)
	}
	if strings.Contains(got, "<b>文字</b>") {
		t.Errorf("blurb markup was not escaped:\n%s", got)
	}
}

// TestVodDetailRating asserts score/people render for a rated vod and the
// 暂无评分 fallback for an unrated one.
func TestVodDetailRating(t *testing.T) {
	got := render(t, fullPage())
	if !strings.Contains(got, `<span class="rating-svg__score">8.5</span>`) {
		t.Errorf("score missing:\n%s", got)
	}
	if !strings.Contains(got, "128</span><span>人评分</span>") {
		t.Errorf("people count missing:\n%s", got)
	}

	empty := render(t, DetailPage{Vod: Vod{ID: 1, Name: "未评分影片"}})
	if !strings.Contains(empty, "暂无评分") {
		t.Errorf("unrated fallback missing:\n%s", empty)
	}
}

// TestVodDetailContentEscaped asserts the 剧情介绍 content is escaped and the
// 暂无 fallback appears when empty.
func TestVodDetailContentEscaped(t *testing.T) {
	got := render(t, fullPage())
	if !strings.Contains(got, "剧情内容 &lt;b&gt;富文本&lt;/b&gt; &amp; 转义") {
		t.Errorf("escaped content missing:\n%s", got)
	}
	if strings.Contains(got, "<b>富文本</b>") {
		t.Errorf("content markup was not escaped:\n%s", got)
	}

	empty := render(t, DetailPage{Vod: Vod{ID: 1, Name: "示例影片"}})
	if !strings.Contains(empty, "暂无") {
		t.Errorf("empty content fallback missing:\n%s", empty)
	}
}

// TestVodDetailPlayList asserts play sources render with their episode links
// and the show_name fallback to from.
func TestVodDetailPlayList(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<h3 class="title">播放列表</h3>`) {
		t.Errorf("play list heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<h4 class="play_source_name">线路一</h4>`) {
		t.Errorf("first source show_name missing:\n%s", got)
	}
	if !strings.Contains(got, `<h4 class="play_source_name">备用源</h4>`) {
		t.Errorf("source from fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/play/1/1/1.html">第1集</a>`) {
		t.Errorf("episode link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/play/1/2/1.html">第1集</a>`) {
		t.Errorf("second source episode link missing:\n%s", got)
	}
}

// TestVodDetailDownList asserts download sources render with episode links.
func TestVodDetailDownList(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<h3 class="title">下载列表</h3>`) {
		t.Errorf("down list heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/down/1/1/1.html" class="episode-link">第1集</a>`) {
		t.Errorf("down episode link missing:\n%s", got)
	}
}

// TestVodDetailPlayButtons asserts the 立即播放 / 下载观看 links render only
// when their URLs are present.
func TestVodDetailPlayButtons(t *testing.T) {
	got := render(t, fullPage())
	if !strings.Contains(got, `<a class="btn btn_primary" href="/play/1/1/1.html">立即播放</a>`) {
		t.Errorf("play button missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="btn btn_primary" href="/down/1/1/1.html">下载观看</a>`) {
		t.Errorf("down button missing:\n%s", got)
	}

	empty := render(t, DetailPage{Vod: Vod{ID: 1, Name: "示例影片"}})
	if strings.Contains(empty, "立即播放") || strings.Contains(empty, "下载观看") {
		t.Errorf("play buttons should be absent without sources:\n%s", empty)
	}
}

// TestVodDetailPlots asserts 分集剧情 renders with names, details and the
// fixed /plot/{id} 查看详情 link (v11 plot route has no url_rule).
func TestVodDetailPlots(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<h3 class="title">分集剧情</h3>`) {
		t.Errorf("plot heading missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/plot/1"`) {
		t.Errorf("plot 查看详情 link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="page_link">第1集</span> - 主角登场`) {
		t.Errorf("plot entry missing:\n%s", got)
	}
}

// TestVodDetailActors asserts the 演员表 cast renders names, pics and links.
func TestVodDetailActors(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<h3 class="title">演员表</h3>`) {
		t.Errorf("cast heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/actor/10.html" class="cast_card">`) {
		t.Errorf("actor link missing:\n%s", got)
	}
	if !strings.Contains(got, `<img src="https://example.test/upload/a1.jpg" alt="张三" loading="lazy">`) {
		t.Errorf("actor pic missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="cast_name">李四</div>`) {
		t.Errorf("picless actor name missing:\n%s", got)
	}
}

// TestVodDetailEmptyState asserts a minimal vod renders a valid page with
// 已完结 status, 暂无评分 and 暂无 content, and no play/down/plot/cast
// sections, still without JavaScript.
func TestVodDetailEmptyState(t *testing.T) {
	got := render(t, DetailPage{SiteName: "默认站", Vod: Vod{ID: 1, Name: "空态影片"}})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<title>空态影片 - 默认站</title>`) {
		t.Errorf("fallback title missing:\n%s", got)
	}
	if !strings.Contains(got, "已完结") {
		t.Errorf("default status 已完结 missing:\n%s", got)
	}
	if !strings.Contains(got, "暂无评分") {
		t.Errorf("unrated fallback missing:\n%s", got)
	}
	for _, absent := range []string{"播放列表", "下载列表", "分集剧情", "演员表", "立即播放", "下载观看"} {
		if strings.Contains(got, absent) {
			t.Errorf("empty state must not render %q:\n%s", absent, got)
		}
	}
}

// TestVodDetailAccessRestricted asserts the restriction notice and points are
// rendered when the vod is restricted.
func TestVodDetailAccessRestricted(t *testing.T) {
	got := render(t, DetailPage{Vod: Vod{ID: 1, Name: "受限影片", AccessRestricted: true, Points: 100, PointsPlay: 50}})

	if !strings.Contains(got, "本片当前受限（会员组权限不足 / 需要密码 / 需要积分解锁），播放与下载地址不可见。") {
		t.Errorf("restriction notice missing:\n%s", got)
	}
	if !strings.Contains(got, "需要积分：</span>100") {
		t.Errorf("points missing:\n%s", got)
	}
	if !strings.Contains(got, "播放积分：</span>50") {
		t.Errorf("play points missing:\n%s", got)
	}
}

// TestVodDetailTrysee asserts the try-see notice renders when not restricted.
func TestVodDetailTrysee(t *testing.T) {
	got := render(t, DetailPage{Vod: Vod{ID: 1, Name: "试看影片", TryseeMinutes: 5}})

	if !strings.Contains(got, "当前身份仅可试看前</span> 5 <span>分钟，完整观看请升级会员组。") {
		t.Errorf("try-see notice missing:\n%s", got)
	}
	if strings.Contains(got, "本片当前受限") {
		t.Errorf("restriction notice must not render for try-see:\n%s", got)
	}
}

// TestVodDetailLinkEscaping asserts URLs are context-escaped and unsafe schemes
// are neutralized by html/template (never emitted as executable javascript:).
func TestVodDetailLinkEscaping(t *testing.T) {
	got := render(t, DetailPage{
		Title:       "链接页",
		Description: "d&e",
		Canonical:   "https://example.test/vod/1.html?a=1&b=2",
		Vod: Vod{
			ID:      1,
			Name:    "链接影片",
			Pic:     "https://example.test/pic.jpg?x=1&y=2",
			PlayURL: "/play/1/1/1.html?x=1&y=2",
			PlaySources: []PlaySource{
				{SID: 1, ShowName: "源", Episodes: []Episode{
					{NID: 1, Name: "第1集", URL: "/play/1/1/1.html?x=1&y=2"},
					{NID: 2, Name: "危险", URL: "javascript:alert(1)"},
				}},
			},
		},
		Actors: []Actor{{ID: 9, Name: "危险演员", URL: "javascript:alert(2)"}},
	})

	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/vod/1.html?a=1&amp;b=2">`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/1/1/1.html?x=1&amp;y=2"`) {
		t.Errorf("ampersand in play href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestDetailPageJSONContract locks the wire shape the internal page API must
// produce: exact field names and a faithful round-trip.
func TestDetailPageJSONContract(t *testing.T) {
	p := DetailPage{
		SiteName:    "默认站",
		Title:       "示例影片 - 默认站",
		Description: "描述",
		Canonical:   "https://example.test/vod/1.html",
		Vod: Vod{
			ID:       1,
			Name:     "示例影片",
			Score:    8.5,
			ScoreNum: 128,
			Persons:  Persons{Actor: []string{"张三"}},
			PlaySources: []PlaySource{
				{SID: 1, ShowName: "线路一", Episodes: []Episode{{NID: 1, Name: "第1集", URL: "/play/1/1/1.html"}}},
			},
		},
		Actors: []Actor{{ID: 10, Name: "张三", URL: "/actor/10.html"}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"默认站","title":"示例影片 - 默认站","description":"描述","canonical":"https://example.test/vod/1.html","vod":{"id":1,"name":"示例影片","score":8.5,"score_num":128,"persons":{"actor":["张三"]},"play_sources":[{"sid":1,"show_name":"线路一","episodes":[{"nid":1,"name":"第1集","url":"/play/1/1/1.html"}]}]},"actors":[{"id":10,"name":"张三","url":"/actor/10.html"}]}`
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

// TestVodDetailTitleEscapes asserts the document <title> escapes HTML special
// characters on both the pre-resolved Title and the TitleOr fallback path.
func TestVodDetailTitleEscapes(t *testing.T) {
	const evil = `合成 <影片> "标题" & 详情`
	got := render(t, DetailPage{Title: evil, Vod: Vod{ID: 1, Name: "示例影片"}})

	const want = `<title>合成 &lt;影片&gt; &#34;标题&#34; &amp; 详情</title>`
	if !strings.Contains(got, want) {
		t.Errorf("escaped document title missing:\n%s", got)
	}
	if strings.Contains(got, "<影片>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}

	// Fallback path (no pre-resolved Title) must escape the vod name + suffix too.
	fallback := render(t, DetailPage{SiteName: `站点 <x>`, DetailName: "D", Vod: Vod{ID: 1, Name: `影片 <x>`}})
	if !strings.Contains(fallback, `<title>影片 &lt;x&gt;_D - 站点 &lt;x&gt;</title>`) {
		t.Errorf("escaped fallback title missing:\n%s", fallback)
	}
}

// TestVodDetailPlotsTruncated asserts v11 `plots|slice(0,4)` truncation and the
// empty-name 第N集 fallback.
func TestVodDetailPlotsTruncated(t *testing.T) {
	plots := []Plot{
		{Name: "第1集", Detail: "a"},
		{Name: "", Detail: "b"}, // empty name -> 第2集
		{Name: "第3集", Detail: "c"},
		{Name: "第4集", Detail: "d"},
		{Name: "第5集", Detail: "e"}, // beyond slice(0,4): dropped
		{Name: "第6集", Detail: "f"}, // beyond slice(0,4): dropped
	}
	got := render(t, DetailPage{Vod: Vod{ID: 1, Name: "示例影片", Plots: plots}})

	if !strings.Contains(got, `<span class="page_link">第2集</span> - b`) {
		t.Errorf("empty plot name 第N集 fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="page_link">第1集</span> - a`) {
		t.Errorf("first plot missing:\n%s", got)
	}
	if strings.Contains(got, "第5集") || strings.Contains(got, "第6集") {
		t.Errorf("plots beyond v11 slice(0,4) must not render:\n%s", got)
	}
}

// TestVodDetailRestrictedPerDimension asserts v11 per-dimension restriction
// semantics: access_restricted = playBlocked || downBlocked, and each dimension
// blanks its own address independently. The play button is driven by PlayURL and
// the down button by DownURL, so a download-restricted-but-play-allowed vod keeps
// 立即播放 while hiding 下载观看, and a restricted dimension never leaks its
// address.
func TestVodDetailRestrictedPerDimension(t *testing.T) {
	// 下载受限、播放仍允许：access_restricted 为真（任一维度受限），但立即播放
	// 按钮仍显示，下载按钮隐藏，受限提示照常渲染。
	got := render(t, DetailPage{Vod: Vod{
		ID:               1,
		Name:             "下载受限影片",
		AccessRestricted: true,
		PlayURL:          "/play/1/1/1.html",
		DownURL:          "", // download dimension restricted: address blanked
	}})
	if !strings.Contains(got, "本片当前受限") {
		t.Errorf("restriction notice missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="btn btn_primary" href="/play/1/1/1.html">立即播放</a>`) {
		t.Errorf("play button must remain visible when only download is restricted:\n%s", got)
	}
	if strings.Contains(got, "下载观看") {
		t.Errorf("download button must be hidden when download dimension is restricted:\n%s", got)
	}

	// 播放受限、下载仍允许：对称验证下载按钮保留、播放按钮隐藏。
	rev := render(t, DetailPage{Vod: Vod{
		ID:               2,
		Name:             "播放受限影片",
		AccessRestricted: true,
		PlayURL:          "", // play dimension restricted
		DownURL:          "/down/2/1/1.html",
	}})
	if !strings.Contains(rev, `<a class="btn btn_primary" href="/down/2/1/1.html">下载观看</a>`) {
		t.Errorf("download button must remain visible when only play is restricted:\n%s", rev)
	}
	if strings.Contains(rev, "立即播放") {
		t.Errorf("play button must be hidden when play dimension is restricted:\n%s", rev)
	}

	// 两维都受限：两按钮均隐藏，受限维度不泄露地址。
	both := render(t, DetailPage{Vod: Vod{ID: 3, Name: "全受限影片", AccessRestricted: true}})
	if strings.Contains(both, "立即播放") || strings.Contains(both, "下载观看") {
		t.Errorf("both buttons must be hidden when both dimensions restricted:\n%s", both)
	}
	if strings.Contains(both, "/play/") || strings.Contains(both, "/down/") {
		t.Errorf("restricted dimension must not leak play/down addresses:\n%s", both)
	}
}

// TestVodDetailTemplateName locks the lookup name: ParseFS names the template
// by its base name ("detail.html"), which is the exact value the internal page
// API must return in page.Model.Template once the render embed glob includes
// templates/default/vod_detail/*.html. A rename here breaks render.Render.
func TestVodDetailTemplateName(t *testing.T) {
	if detailTmpl.Name() != "detail.html" {
		t.Errorf("template base name = %q, want %q", detailTmpl.Name(), "detail.html")
	}
	if detailTmpl.Lookup("detail.html") == nil {
		t.Errorf("Lookup(%q) is nil", "detail.html")
	}
}

// TestRenderDetailAlternates locks the hreflang alternates on the detail page.
func TestRenderDetailAlternates(t *testing.T) {
	got := render(t, DetailPage{
		SiteName:   "默认站",
		Vod:        Vod{ID: 1, Name: "影片"},
		Alternates: []Alternate{{Lang: "zh-Hans", Href: "https://example.test/vod/1.html"}, {Lang: "en", Href: "https://example.test/en/vod/1.html"}},
	})
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="https://example.test/vod/1.html">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="https://example.test/en/vod/1.html">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
}
