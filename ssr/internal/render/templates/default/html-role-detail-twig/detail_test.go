package roledetail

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

func fullPage() Page {
	return Page{
		SiteName:    "默认站",
		Title:       "叶文洁 - 三体 - 默认站",
		Description: "叶文洁的角色介绍",
		Keywords:    "角色,三体",
		Canonical:   "https://example.test/role/1.html",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/role/1.html"}},
		Role: Role{
			ID:        1,
			VodID:     42,
			ActorID:   7,
			ActorName: "王子文",
			Name:      "叶文洁",
			Pic:       "https://example.test/upload/role1.jpg",
			Content:   "天体物理学家叶文洁，<b>三体</b>文明的引路人。",
			ActorURL:  "/actor/7.html",
		},
		Vod: &Vod{
			ID:       42,
			Name:     "三体",
			Pic:      "https://example.test/upload/vod42.jpg",
			Score:    9.5,
			Year:     2023,
			Area:     "大陆",
			TypeName: "科幻",
			URL:      "/vod/42.html",
		},
		RelatedRoles: []RelatedRole{
			{ID: 2, Name: "罗辑", ActorName: "张鲁一", Pic: "https://example.test/upload/role2.jpg", URL: "/role/2.html"},
			{ID: 3, Name: "史强", ActorName: "于和伟", URL: "/role/3.html"},
		},
	}
}

// TestRenderRoleDetailNoJSFirstScreen locks the default theme role detail first
// screen: a standalone document whose title, description, canonical, robots and
// alternates are server-rendered and escaped, with no <script>.
func TestRenderRoleDetailNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Role:     Role{ID: 1, Name: `合成 <角色> "标题" & 详情`},
		Vod:      &Vod{ID: 42, Name: "三体"},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escapedTitle = "合成 &lt;角色&gt; &#34;标题&#34; &amp; 详情 - 三体 - 默认站"
	if !strings.Contains(got, "<title>"+escapedTitle+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if strings.Contains(got, "<角色>") {
		t.Errorf("raw role name markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `class="role-detail-body"`) {
		t.Errorf("role detail body class missing:\n%s", got)
	}
	if !strings.Contains(got, `data-detail-id="1"`) {
		t.Errorf("data-detail-id missing:\n%s", got)
	}
}

// TestDocumentTitleFallback locks the v11 title rule: the explicit Title wins,
// otherwise "{role.name} - {vod.name} - {site.name}".
func TestDocumentTitleFallback(t *testing.T) {
	if got := (Page{Title: "叶文洁 - 三体 - 默认站"}).DocumentTitle(); got != "叶文洁 - 三体 - 默认站" {
		t.Errorf("explicit title not preserved: %q", got)
	}
	if got := (Page{SiteName: "默认站", Role: Role{Name: "叶文洁"}, Vod: &Vod{Name: "三体"}}).DocumentTitle(); got != "叶文洁 - 三体 - 默认站" {
		t.Errorf("fallback title = %q, want %q", got, "叶文洁 - 三体 - 默认站")
	}
	if got := (Page{SiteName: "默认站", Role: Role{Name: "叶文洁"}}).DocumentTitle(); got != "叶文洁 -  - 默认站" {
		t.Errorf("no-vod title = %q, want %q", got, "叶文洁 -  - 默认站")
	}
	if got := (Page{Role: Role{Name: "叶文洁"}}).DocumentTitle(); got != "叶文洁 -  - " {
		t.Errorf("bare title = %q, want %q", got, "叶文洁 -  - ")
	}
}

// TestMetaDescriptionDerivation locks the v11 meta block derivation
// `role.content|striptags|substring(150)`, and that an explicit Description
// wins.
func TestMetaDescriptionDerivation(t *testing.T) {
	p := Page{Role: Role{Name: "叶文洁", Content: "天体物理学家 <b>叶文洁</b>，三体文明的引路人。"}}
	if got := p.MetaDescription(); got != "天体物理学家 叶文洁，三体文明的引路人。" {
		t.Errorf("MetaDescription = %q", got)
	}

	if got := (Page{Description: "自定义描述", Role: Role{Name: "叶文洁"}}).MetaDescription(); got != "自定义描述" {
		t.Errorf("explicit Description not preserved: %q", got)
	}

	// Truncation to 150 runes.
	long := strings.Repeat("长", 200)
	if got := (Page{Role: Role{Name: "叶文洁", Content: long}}).MetaDescription(); len([]rune(got)) != 150 {
		t.Errorf("MetaDescription length = %d runes, want 150", len([]rune(got)))
	}
}

// TestRenderRoleDetailMetadata locks the rendered metadata: title, description,
// keywords, canonical, robots and alternates are all escaped.
func TestRenderRoleDetailMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<meta name="description" content="叶文洁的角色介绍">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="角色,三体">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/role/1.html"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `content="index,follow"`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/role/1.html">`) {
		t.Errorf("alternate link missing:\n%s", got)
	}
	if !strings.Contains(got, `lang="zh-Hans"`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
}

// TestRenderRoleDetailVodHero locks the 所属影片 hero card: poster, name link,
// score, year/area/type meta, escaped, with the 演员角色 tag.
func TestRenderRoleDetailVodHero(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<div class="pannel clearfix">`) {
		t.Errorf("vod hero panel missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="title fl"><a href="/vod/42.html">三体</a></h2>`) {
		t.Errorf("vod name link missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="string_role_yyjs"`) || !strings.Contains(got, "演员角色") {
		t.Errorf("演员角色 tag missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="text_score">9.5</span>`) {
		t.Errorf("score missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="string_vod_age"`) || !strings.Contains(got, "年份：") {
		t.Errorf("year meta label missing:\n%s", got)
	}
	if !strings.Contains(got, "2023") {
		t.Errorf("year value missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="string_vod_region"`) || !strings.Contains(got, "地区：") || !strings.Contains(got, "大陆") {
		t.Errorf("area meta missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="string_vod_type"`) || !strings.Contains(got, "类型：") || !strings.Contains(got, "科幻") {
		t.Errorf("type meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<img src="https://example.test/upload/vod42.jpg" alt="三体" loading="lazy">`) {
		t.Errorf("vod poster img missing:\n%s", got)
	}
}

// TestRenderRoleDetailVodHeroConditional locks the vod hero condition: a role
// with vod_id=0 or no vod must not render the hero card.
func TestRenderRoleDetailVodHeroConditional(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Role: Role{ID: 1, Name: "叶文洁"}})

	if strings.Contains(got, `class="down_vodl"`) {
		t.Errorf("no vod must not render the hero card:\n%s", got)
	}
	if strings.Contains(got, "演员角色") {
		t.Errorf("no vod must not render the 演员角色 tag:\n%s", got)
	}
}

// TestRenderRoleDetailRoleBox locks the role box: name, 扮演者 actor link,
// 剧照 still and 角色介绍, with the v11 data-lang/data-title attributes.
func TestRenderRoleDetailRoleBox(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `data-lang="string_role"`) || !strings.Contains(got, "角色") {
		t.Errorf("角色 tag missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="role_name">叶文洁</span>`) {
		t.Errorf("role name missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="string_actor_syz"`) || !strings.Contains(got, "扮演者") {
		t.Errorf("扮演者 tag missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/actor/7.html">王子文</a>`) {
		t.Errorf("actor link missing:\n%s", got)
	}
	if !strings.Contains(got, `data-title="role_still_of"`) {
		t.Errorf("role still data-title missing:\n%s", got)
	}
	if !strings.Contains(got, `<img src="https://example.test/upload/role1.jpg" alt="叶文洁" loading="lazy">`) {
		t.Errorf("role still img missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="ui_a3e1888cf5"`) || !strings.Contains(got, "剧照") {
		t.Errorf("剧照 tag missing:\n%s", got)
	}
	if !strings.Contains(got, "天体物理学家叶文洁，&lt;b&gt;三体&lt;/b&gt;文明的引路人。") {
		t.Errorf("escaped role content missing:\n%s", got)
	}
}

// TestRenderRoleDetailRoleBoxNoActor locks the actor-less case: no 扮演者 tag,
// and an actor_id>0 without an Actor still links the name.
func TestRenderRoleDetailRoleBoxNoActor(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Role:     Role{ID: 1, Name: "叶文洁"},
	})

	if strings.Contains(got, "扮演者") {
		t.Errorf("no actor_name must not render 扮演者:\n%s", got)
	}
	if strings.Contains(got, `data-title="role_played_by"`) {
		t.Errorf("no actor card must not render the played-by card:\n%s", got)
	}

	// actor_id>0 renders a link; the Actor card (扮演者 still) is unwired.
	linked := render(t, Page{
		SiteName: "默认站",
		Role:     Role{ID: 1, Name: "叶文洁", ActorID: 7, ActorName: "王子文"},
	})
	if !strings.Contains(linked, `<a href="/actor/7.html">王子文</a>`) {
		t.Errorf("actor_id>0 must render an actor link:\n%s", linked)
	}
	if strings.Contains(linked, `data-title="role_played_by"`) {
		t.Errorf("Actor card must stay unwired without an Actor:\n%s", linked)
	}
}

// TestRenderRoleDetailNoContentIntro locks the empty-intro placeholder
// (暂无角色介绍, ui_44f84de019).
func TestRenderRoleDetailNoContentIntro(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Role: Role{ID: 1, Name: "叶文洁"}})

	if !strings.Contains(got, `data-lang="ui_44f84de019"`) || !strings.Contains(got, "暂无角色介绍") {
		t.Errorf("empty intro placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="role_txt">`) {
		t.Errorf("role_txt block missing:\n%s", got)
	}
}

// TestRenderRoleDetailRelatedRoles locks the 角色表 list: name, actor, link and
// the intro line (暂无 in v11 since related roles carry no content).
func TestRenderRoleDetailRelatedRoles(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `data-lang="ui_72db75ec7c"`) || !strings.Contains(got, "角色表") {
		t.Errorf("角色表 tag missing:\n%s", got)
	}
	if !strings.Contains(got, `<ul class="vodlist_smt role_show clearfix">`) {
		t.Errorf("related-role list missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/role/2.html" title="三体">`) {
		t.Errorf("related-role link with vod title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h4 class="title">罗辑</h4>`) || !strings.Contains(got, `<h4 class="title">史强</h4>`) {
		t.Errorf("related-role names missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="string_actor_yy"`) || !strings.Contains(got, "演员：") {
		t.Errorf("演员 tag missing:\n%s", got)
	}
	if !strings.Contains(got, "张鲁一") || !strings.Contains(got, "于和伟") {
		t.Errorf("related-role actor names missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="string_type_no_data"`) || !strings.Contains(got, "暂无") {
		t.Errorf("related-role intro 暂无 missing:\n%s", got)
	}
	if !strings.Contains(got, `<img src="https://example.test/upload/role2.jpg" alt="罗辑" loading="lazy">`) {
		t.Errorf("related-role thumb missing:\n%s", got)
	}
}

// TestRenderRoleDetailNoRelatedRoles locks the empty related list: no 角色表
// panel when the role has no related roles.
func TestRenderRoleDetailNoRelatedRoles(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Role: Role{ID: 1, Name: "叶文洁"}})

	if strings.Contains(got, "角色表") {
		t.Errorf("no related roles must not render 角色表:\n%s", got)
	}
	if strings.Contains(got, "vodlist_smt") {
		t.Errorf("no related roles must not render the list:\n%s", got)
	}
}

// TestRenderRoleDetailActorVods locks the 近期作品 block (unwired in v11): only
// renders when ActorVods and role.actor_name are both present, with the 更多
// actor link and the escaped actor line.
func TestRenderRoleDetailActorVods(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Role:     Role{ID: 1, Name: "叶文洁", ActorID: 7, ActorName: "王子文", ActorURL: "/actor/7.html"},
		ActorVods: []ActorVod{
			{ID: 42, Name: "三体", Year: 2023, Actor: "张鲁一 & 于和伟", URL: "/vod/42.html"},
		},
	})

	if !strings.Contains(got, `data-lang="ui_c0c494c8bb"`) || !strings.Contains(got, "近期作品") {
		t.Errorf("近期作品 tag missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="text_muted pull_right" href="/actor/7.html">`) {
		t.Errorf("更多 actor link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/42.html" target="_blank">《三体》</a>`) {
		t.Errorf("actor-vod link missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="string_vod_zy"`) || !strings.Contains(got, "主演：") {
		t.Errorf("主演 tag missing:\n%s", got)
	}
	if !strings.Contains(got, "张鲁一 &amp; 于和伟") {
		t.Errorf("escaped actor line missing:\n%s", got)
	}

	// Unwired in v11: no actor_vods and no actor_name → no block.
	empty := render(t, Page{SiteName: "默认站", Role: Role{ID: 1, Name: "叶文洁"}})
	if strings.Contains(empty, "近期作品") {
		t.Errorf("unwired actor_vods must not render 近期作品:\n%s", empty)
	}
}

// TestRenderRoleDetailCounterSpans locks the issue #827 hit markers: four
// hidden .mac_hits spans with data-mid="9" and the role id.
func TestRenderRoleDetailCounterSpans(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Role: Role{ID: 1, Name: "叶文洁"}})

	for _, typ := range []string{"hits", "hits_day", "hits_week", "hits_month"} {
		want := `class="mac_hits ` + typ + `" data-mid="9" data-id="1" data-type="` + typ + `"`
		if !strings.Contains(got, want) {
			t.Errorf("hit marker for %q missing:\n%s", typ, got)
		}
	}
	if !strings.Contains(got, `style="display:none"`) {
		t.Errorf("hit markers must be display:none:\n%s", got)
	}
}

// TestRenderRoleDetailSidebarRank locks the sidebar 影视热播榜: server-rendered
// only when rank items are supplied (v11 rank_list is always empty).
func TestRenderRoleDetailSidebarRank(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Role:     Role{ID: 1, Name: "叶文洁"},
		RankList: []RankItem{
			{ID: 42, Name: "三体", Pic: "/pic/vod42.jpg", Score: 9.5, Year: "2023", Area: "大陆", TypeName: "科幻", Remarks: "更新至30集", IsEnd: false, URL: "/vod/42.html"},
			{ID: 43, Name: "流浪地球", Hits: 1024, URL: "/vod/43.html"},
		},
	})

	if !strings.Contains(got, `<div class="right_row pa_left fr hidden_xs hidden_mi">`) {
		t.Errorf("sidebar right column missing:\n%s", got)
	}
	if !strings.Contains(got, "影视热播榜") {
		t.Errorf("sidebar heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="part_nums part_num1">1</span>`) {
		t.Errorf("first rank number missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="part_nums part_num2">2</span>`) {
		t.Errorf("second rank number missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="text_muted pull_right">9.5分</span>`) {
		t.Errorf("first rank score missing:\n%s", got)
	}
	if !strings.Contains(got, "2023&nbsp;/&nbsp;大陆&nbsp;/&nbsp;科幻") {
		t.Errorf("first rank meta line missing:\n%s", got)
	}
	if !strings.Contains(got, "更新至30集") {
		t.Errorf("first rank remarks missing:\n%s", got)
	}
	if !strings.Contains(got, "1024") {
		t.Errorf("second rank hits missing:\n%s", got)
	}

	// Empty rank_list → no sidebar (v11 always-empty behaviour).
	empty := render(t, Page{SiteName: "默认站", Role: Role{ID: 1, Name: "叶文洁"}})
	if strings.Contains(empty, "影视热播榜") {
		t.Errorf("empty rank_list must not render the sidebar:\n%s", empty)
	}
}

// TestRenderRoleDetailErrorState locks the error state: Error renders a friendly
// notice instead of the detail content, escaped and JavaScript-free.
func TestRenderRoleDetailErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Role:     Role{ID: 1, Name: "叶文洁"},
		Error:    `角色详情加载失败 <retry> & "重试"`,
	})

	if !strings.Contains(got, `class="no-data mac-role-detail__error" role="alert"`) {
		t.Errorf("error container missing:\n%s", got)
	}
	if !strings.Contains(got, `角色详情加载失败 &lt;retry&gt; &amp; &#34;重试&#34;`) {
		t.Errorf("escaped error message missing:\n%s", got)
	}
	if strings.Contains(got, "role_box") {
		t.Errorf("error state must not render the role box:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("error first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderRoleDetailXSSEscaping is the negative case: hostile input in every
// rendered field must be escaped, never emitted as live markup or a script.
func TestRenderRoleDetailXSSEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName: `站<script>alert(1)</script>`,
		Role: Role{
			ID:        1,
			VodID:     42,
			ActorID:   7,
			ActorName: `演员"><script>alert(2)</script>`,
			Name:      `角色<img src=x onerror=alert(3)>`,
			Pic:       "/pic/role.jpg",
			Content:   `介绍<script>alert(4)</script><b>危险</b>`,
			ActorURL:  "/actor/7.html",
		},
		Vod: &Vod{ID: 42, Name: `影片"><script>alert(5)</script>`, Area: `地区"><script>`, TypeName: "科幻"},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("hostile input produced a live <script> tag:\n%s", got)
	}
	if strings.Contains(got, "<img src=x") {
		t.Errorf("hostile input produced a live <img> tag:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("hostile content markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("site name script was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;img src=x onerror=alert(3)&gt;") {
		t.Errorf("role name markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(4)&lt;/script&gt;") {
		t.Errorf("role content script was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(5)&lt;/script&gt;") {
		t.Errorf("vod name script was not escaped:\n%s", got)
	}
}

// TestRenderRoleDetailLinkEscaping asserts URLs are context-escaped and unsafe
// schemes are neutralized by html/template (never emitted as javascript:).
func TestRenderRoleDetailLinkEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "默认站",
		Canonical: "https://example.test/role/1.html?a=1&b=2",
		Role:      Role{ID: 1, Name: "叶文洁", VodID: 42, ActorID: 7, ActorName: "王子文"},
		Vod:       &Vod{ID: 42, Name: "三体", URL: "javascript:alert(1)"},
		RelatedRoles: []RelatedRole{
			{ID: 2, Name: "罗辑", URL: "/role/2?x=1&y=2"},
		},
	})

	if !strings.Contains(got, `href="https://example.test/role/1.html?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/role/2?x=1&amp;y=2"`) {
		t.Errorf("ampersand in related-role href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderRoleDetailURLFallbacks locks the factory-default url_rule fallbacks
// (v11 url_rule): vod → /vod/{id}.html, role → /role/{id}.html, actor →
// /actor/{id}.html.
func TestRenderRoleDetailURLFallbacks(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Role:     Role{ID: 1, Name: "叶文洁", VodID: 42, ActorID: 7, ActorName: "王子文"},
		Vod:      &Vod{ID: 42, Name: "三体", Year: 2023, Area: "大陆", TypeName: "科幻"},
		RelatedRoles: []RelatedRole{
			{ID: 2, Name: "罗辑"},
		},
	})

	if !strings.Contains(got, `href="/vod/42.html"`) {
		t.Errorf("vod hero link must fall back to /vod/42.html:\n%s", got)
	}
	if !strings.Contains(got, `href="/actor/7.html"`) {
		t.Errorf("actor link must fall back to /actor/7.html:\n%s", got)
	}
	if !strings.Contains(got, `href="/role/2.html"`) {
		t.Errorf("related-role link must fall back to /role/2.html:\n%s", got)
	}
}

// TestRenderRoleDetailTemplateName locks the lookup name: ParseFS names the
// template by its base name ("detail.html"), the name the shared renderer must
// dispatch to once the embed glob includes templates/default/html-role-detail-twig/*.
func TestRenderRoleDetailTemplateName(t *testing.T) {
	if detailTmpl.Name() != "detail.html" {
		t.Errorf("template base name = %q, want %q", detailTmpl.Name(), "detail.html")
	}
	if detailTmpl.Lookup("detail.html") == nil {
		t.Errorf("Lookup(%q) is nil", "detail.html")
	}
}

// TestRelatedRoleContentText locks the related-role intro derivation: empty →
// 暂无 (v11 role list items never carry content), else striptags + substring 50.
func TestRelatedRoleContentText(t *testing.T) {
	if got := (RelatedRole{ID: 1, Name: "罗辑"}).ContentText(); got != "暂无" {
		t.Errorf("empty ContentText = %q, want 暂无", got)
	}
	if got := (RelatedRole{ID: 1, Name: "罗辑", Content: "面壁者 <b>罗辑</b>，执剑人。"}).ContentText(); got != "面壁者 罗辑，执剑人。" {
		t.Errorf("ContentText = %q", got)
	}
}

// TestRankItemHelpers locks the sidebar rank helper fallbacks.
func TestRankItemHelpers(t *testing.T) {
	if got := (RankItem{Score: 8.5}).ScoreText(); got != "8.5分" {
		t.Errorf("ScoreText(8.5) = %q", got)
	}
	if got := (RankItem{}).ScoreText(); got != "" {
		t.Errorf("empty ScoreText = %q", got)
	}
	if got := (RankItem{Year: "2023"}).YearText(); got != "2023" {
		t.Errorf("YearText(2023) = %q", got)
	}
	if got := (RankItem{}).YearText(); got != "暂无" {
		t.Errorf("empty YearText = %q", got)
	}
	if got := (RankItem{Remarks: "更新至30集"}).StatusText(); got != "更新至30集" {
		t.Errorf("StatusText(remarks) = %q", got)
	}
	if got := (RankItem{IsEnd: true}).StatusText(); got != "已完结" {
		t.Errorf("StatusText(end) = %q", got)
	}
	if got := (RankItem{}).StatusText(); got != "连载中" {
		t.Errorf("StatusText(default) = %q", got)
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for the role detail page must populate, and that it
// round trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := fullPage()
	p.Actor = &Actor{ID: 7, Name: "王子文", Pic: "/pic/actor7.jpg"}
	p.ActorVods = []ActorVod{{ID: 42, Name: "三体", Year: 2023, Actor: "张鲁一", URL: "/vod/42.html"}}
	p.RankList = []RankItem{{ID: 42, Name: "三体", Score: 9.5, Year: "2023", Area: "大陆", TypeName: "科幻", Remarks: "更新至30集", IsEnd: false, URL: "/vod/42.html"}}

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
