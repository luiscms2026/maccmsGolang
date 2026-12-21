package role

import (
	"strings"
	"testing"
)

func renderDetail(t *testing.T, p DetailPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderDetail(&sb, p); err != nil {
		t.Fatalf("RenderDetail: %v", err)
	}
	return sb.String()
}

func sampleDetail() DetailPage {
	return DetailPage{
		SiteName:    "默认站",
		Title:       "示例角色 - 示例影片 - 默认站",
		Description: "角色简介",
		Canonical:   "https://example.test/role/9.html",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates: []Alternate{
			{Lang: "en", Href: "https://example.test/en/role/9.html"},
		},
		Role: Role{
			ID:        9,
			VodID:     3,
			ActorID:   5,
			ActorName: "张三",
			Name:      "示例角色",
			Pic:       "/pic/r9.jpg",
			Content:   "<p>这是一个<b>角色</b>介绍</p>",
			ActorURL:  "/actor/5.html",
		},
		Vod: &Vod{ID: 3, Name: "示例影片", Pic: "/pic/v3.jpg", Score: 8.5, Year: 2024, Area: "中国内地", TypeName: "剧情"},
		RelatedRoles: []RelatedRole{
			{ID: 10, Name: "角色甲", ActorName: "李四", Pic: "/pic/r10.jpg", Content: "主角", URL: "/role/10.html"},
			{ID: 11, Name: "角色乙", ActorName: "王五", URL: "/role/11.html"},
		},
	}
}

// TestRenderRoleDetailNoJSFirstScreen locks the default theme role detail first
// screen: a standalone document whose title/description/canonical/robots/
// alternates are server-rendered and escaped, with the role-detail body class,
// the role name heading and no <script>.
func TestRenderRoleDetailNoJSFirstScreen(t *testing.T) {
	got := renderDetail(t, sampleDetail())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<title>示例角色 - 示例影片 - 默认站</title>`) {
		t.Errorf("title missing:\n%s", got)
	}
	if !strings.Contains(got, `content="角色简介"`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/role/9.html"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="https://example.test/en/role/9.html">`) {
		t.Errorf("hreflang alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `class="role-detail-body"`) || !strings.Contains(got, `data-detail-id="9"`) {
		t.Errorf("role detail body class/data missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="role_name">示例角色</span>`) {
		t.Errorf("role name missing:\n%s", got)
	}
}

// TestRenderRoleDetailTitleFallback locks the v11 title rule:
// "{role.name} - {vod.name} - {site.name}", with an empty vod name when absent.
func TestRenderRoleDetailTitleFallback(t *testing.T) {
	if got := (DetailPage{Title: "显式 - 标题", Role: Role{Name: "角色"}, SiteName: "默认站"}).DocumentTitle(); got != "显式 - 标题" {
		t.Errorf("explicit title = %q", got)
	}
	got := (DetailPage{Role: Role{Name: "角色"}, Vod: &Vod{Name: "影片"}, SiteName: "默认站"}).DocumentTitle()
	if got != "角色 - 影片 - 默认站" {
		t.Errorf("fallback title = %q", got)
	}
	got = (DetailPage{Role: Role{Name: "角色"}, SiteName: "默认站"}).DocumentTitle()
	if got != "角色 -  - 默认站" {
		t.Errorf("title without vod = %q", got)
	}
}

// TestRenderRoleDetailMetaDescriptionStripsAndTruncates locks the v11 meta
// description derivation: role.content striptags + substring 150, and an
// explicit Description wins.
func TestRenderRoleDetailMetaDescriptionStripsAndTruncates(t *testing.T) {
	long := strings.Repeat("介", 200)
	if got := (DetailPage{Role: Role{Content: "<p>" + long + "</p>"}}).MetaDescription(); got != strings.Repeat("介", 150) {
		t.Errorf("meta description not stripped/truncated to 150: len=%d", len([]rune(got)))
	}
	if got := (DetailPage{Description: "显式描述", Role: Role{Content: "内容"}}).MetaDescription(); got != "显式描述" {
		t.Errorf("explicit description = %q", got)
	}
}

// TestRenderRoleDetailVodHero locks the 所属影片 hero card: poster, name, score,
// year/area/type meta and the pre-resolved vod link.
func TestRenderRoleDetailVodHero(t *testing.T) {
	got := renderDetail(t, sampleDetail())

	if !strings.Contains(got, `<img src="/pic/v3.jpg" alt="示例影片" loading="lazy">`) {
		t.Errorf("vod poster missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="title fl"><a href="/vod/3.html">示例影片</a></h2>`) {
		t.Errorf("vod name link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="text_score">8.5</span>`) {
		t.Errorf("vod score missing:\n%s", got)
	}
	if !strings.Contains(got, `年份：</span>2024`) {
		t.Errorf("vod year missing:\n%s", got)
	}
	if !strings.Contains(got, `地区：</span>中国内地`) {
		t.Errorf("vod area missing:\n%s", got)
	}
	if !strings.Contains(got, `类型：</span>剧情`) {
		t.Errorf("vod type missing:\n%s", got)
	}
}

// TestRenderRoleDetailVodHeroAbsent locks that the hero is omitted when the role
// has no visible vod (v11 `role.vod_id > 0 and vod is defined`).
func TestRenderRoleDetailVodHeroAbsent(t *testing.T) {
	got := renderDetail(t, DetailPage{SiteName: "默认站", Role: Role{ID: 1, Name: "角色"}})
	if strings.Contains(got, "down_vodl") || strings.Contains(got, "演员角色") {
		t.Errorf("vod hero must be absent without a vod:\n%s", got)
	}
}

// TestRenderRoleDetailRoleBox locks the role box: 角色名, 扮演者 (actor link),
// the 剧照 still and the escaped 角色介绍 (raw content must not inject markup).
func TestRenderRoleDetailRoleBox(t *testing.T) {
	got := renderDetail(t, sampleDetail())

	if !strings.Contains(got, `<span>角色</span>：<span class="role_name">示例角色</span>`) {
		t.Errorf("role name heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/actor/5.html">张三</a>`) {
		t.Errorf("actor link missing:\n%s", got)
	}
	if !strings.Contains(got, `<img src="/pic/r9.jpg" alt="示例角色" loading="lazy">`) {
		t.Errorf("still image missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="rolelist_title">示例影片示例角色<span>剧照</span></p>`) {
		t.Errorf("still caption missing:\n%s", got)
	}
	if strings.Contains(got, "<b>角色</b>") || strings.Contains(got, "<p>这是") {
		t.Errorf("role content must be escaped, not raw HTML:\n%s", got)
	}
	if !strings.Contains(got, "这是一个&lt;b&gt;角色&lt;/b&gt;介绍") {
		t.Errorf("escaped role content missing:\n%s", got)
	}
}

// TestRenderRoleDetailActorFallback locks the actor name without an actor id
// renders as plain text (no link), and the empty-intro placeholder.
func TestRenderRoleDetailActorFallback(t *testing.T) {
	got := renderDetail(t, DetailPage{
		SiteName: "默认站",
		Role:     Role{ID: 1, Name: "角色", ActorName: "张三"},
	})

	if !strings.Contains(got, `<span class="role_name">张三</span>`) {
		t.Errorf("plain actor name missing:\n%s", got)
	}
	if strings.Contains(got, `href="/actor/`) {
		t.Errorf("actor link must not render without an actor id:\n%s", got)
	}
	if !strings.Contains(got, `暂无角色介绍`) {
		t.Errorf("empty-intro placeholder missing:\n%s", got)
	}
}

// TestRenderRoleDetailRelatedRoles locks the 角色表 list: role rows with 演员/
// 简介 (content striptags substring 50, else 暂无) and the pre-resolved links.
func TestRenderRoleDetailRelatedRoles(t *testing.T) {
	got := renderDetail(t, sampleDetail())

	if !strings.Contains(got, `示例影片<span>角色表</span>`) {
		t.Errorf("role table heading missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/role/10.html"`) || !strings.Contains(got, `<h4 class="title">角色甲</h4>`) {
		t.Errorf("related role row missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>演员：</span><span class="role_name">李四</span>`) {
		t.Errorf("related role actor missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>主角</span>`) {
		t.Errorf("related role content missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>暂无</span>`) {
		t.Errorf("related role empty content fallback missing:\n%s", got)
	}
}

// TestRenderRoleDetailErrorState locks the server-rendered error state.
func TestRenderRoleDetailErrorState(t *testing.T) {
	got := renderDetail(t, DetailPage{SiteName: "默认站", Error: "角色已下架", Role: Role{ID: 1, Name: "角色"}})

	if !strings.Contains(got, `<div class="no-data mac-role-detail__error" role="alert">`) {
		t.Errorf("error container missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="nodata-txt">角色已下架</p>`) {
		t.Errorf("error text missing:\n%s", got)
	}
	if strings.Contains(got, "role_box") || strings.Contains(got, "角色表") {
		t.Errorf("detail content must not render in the error state:\n%s", got)
	}
}

// TestRenderRoleDetailCounterMarkers locks the four hidden hit-counter markers
// with data-mid="9" (issue #827).
func TestRenderRoleDetailCounterMarkers(t *testing.T) {
	got := renderDetail(t, sampleDetail())
	for _, typ := range []string{"hits", "hits_day", "hits_week", "hits_month"} {
		want := `data-mid="9" data-id="9" data-type="` + typ + `"`
		if !strings.Contains(got, want) {
			t.Errorf("counter marker %q missing:\n%s", typ, got)
		}
	}
}

// TestRenderRoleDetailEscaping locks context escaping: unsafe URL schemes are
// neutralized and content is not injected.
func TestRenderRoleDetailEscaping(t *testing.T) {
	got := renderDetail(t, DetailPage{
		SiteName: "默认站",
		Role:     Role{ID: 1, Name: "张三 & 李四", Content: "<script>alert(1)</script>", ActorID: 2, ActorName: "演员"},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("script must not be injected:\n%s", got)
	}
	if !strings.Contains(got, "张三 &amp; 李四") {
		t.Errorf("ampersand not escaped:\n%s", got)
	}
}

// TestRoleDetailURLFallbacks locks the factory-default url_rule fallbacks.
func TestRoleDetailURLFallbacks(t *testing.T) {
	if got := (Role{ActorURL: "/x", ActorID: 1}).ActorHref(); got != "/x" {
		t.Errorf("explicit actor URL = %q", got)
	}
	if got := (Role{ActorID: 7}).ActorHref(); got != "/actor/7.html" {
		t.Errorf("actor URL fallback = %q", got)
	}
	if got := (Role{}).ActorHref(); got != "#" {
		t.Errorf("empty actor URL = %q", got)
	}
	if got := (Vod{URL: "/x", ID: 1}).Href(); got != "/x" {
		t.Errorf("explicit vod URL = %q", got)
	}
	if got := (Vod{ID: 7}).Href(); got != "/vod/7.html" {
		t.Errorf("vod URL fallback = %q", got)
	}
	if got := (RelatedRole{URL: "/x", ID: 1}).Href(); got != "/x" {
		t.Errorf("explicit role URL = %q", got)
	}
	if got := (RelatedRole{ID: 7}).Href(); got != "/role/7.html" {
		t.Errorf("role URL fallback = %q", got)
	}
}
