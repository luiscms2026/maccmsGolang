package playlists

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func renderMine(t *testing.T, p MinePage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderMine(&sb, p); err != nil {
		t.Fatalf("RenderMine: %v", err)
	}
	return sb.String()
}

// TestRenderMineNoJSFirstScreen asserts the mine first screen is a standalone
// HTML document whose title is server-rendered (escaped), whose SEO metadata is
// present, and which has no <script>.
func TestRenderMineNoJSFirstScreen(t *testing.T) {
	got := renderMine(t, MinePage{
		SiteName:    "看剧站",
		Title:       `合成 <片单> "标题" & 详情`,
		Description: "合成描述",
		Canonical:   "https://example.test/playlists",
		Robots:      "index,follow",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;片单&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if strings.Contains(got, "<片单>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/playlists"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
}

// TestRenderMineTitleFallback locks the <title> fallback chain: explicit Title
// wins; otherwise "片单 - {site}"; otherwise the bare "片单".
func TestRenderMineTitleFallback(t *testing.T) {
	t.Run("explicit-title-wins", func(t *testing.T) {
		got := renderMine(t, MinePage{SiteName: "站", Title: "显式标题"})
		if !strings.Contains(got, "<title>显式标题</title>") {
			t.Errorf("explicit title missing:\n%s", got)
		}
	})
	t.Run("composed-title", func(t *testing.T) {
		got := renderMine(t, MinePage{SiteName: "站"})
		if !strings.Contains(got, "<title>片单 - 站</title>") {
			t.Errorf("composed title missing:\n%s", got)
		}
	})
	t.Run("bare-title", func(t *testing.T) {
		got := renderMine(t, MinePage{})
		if !strings.Contains(got, "<title>片单</title>") {
			t.Errorf("bare title missing:\n%s", got)
		}
	})
}

// TestRenderMineLoggedInPanels asserts a signed-in first screen renders the
// search form, the quota badge, the kind tabs and the created/collected
// sections — still without any <script>.
func TestRenderMineLoggedInPanels(t *testing.T) {
	got := renderMine(t, MinePage{
		SiteName:       "看剧站",
		LoggedIn:       true,
		Limit:          20,
		FavoritesCount: 7,
		Created:        []MineCard{{ID: 1, Title: "片单A", Num: 2}},
	})

	if !strings.Contains(got, `<div class="k-page k-plpage k-plpage--mine" data-k-pl-limit="20">`) {
		t.Errorf("page shell / data-k-pl-limit missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" role="tab" class="is-active" data-k-pl-kind="movies" aria-selected="true">影视片单`) {
		t.Errorf("movies kind tab active state missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-pl-kind="midnight" aria-selected="false">午夜片单`) {
		t.Errorf("midnight kind tab inactive state missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-open="create-playlist"`) {
		t.Errorf("create-playlist button missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-plquota" aria-label="片单配额">1/20</span>`) {
		t.Errorf("quota badge missing:\n%s", got)
	}
	if !strings.Contains(got, `<form class="k-plsearch k-plsearch--mine" action="/playlists" method="get" role="search">`) {
		t.Errorf("mine search form missing:\n%s", got)
	}
	if !strings.Contains(got, `type="search" name="q" value="" placeholder="搜索片单"`) {
		t.Errorf("mine search input missing:\n%s", got)
	}
	if !strings.Contains(got, `<section id="k-pl-created" class="k-plmine-panel" data-k-pl-panel="created">`) {
		t.Errorf("created panel missing:\n%s", got)
	}
	if !strings.Contains(got, `id="k-pl-collected" class="k-plmine-panel" data-k-pl-panel="collected" hidden`) {
		t.Errorf("collected panel (hidden) missing:\n%s", got)
	}
	if strings.Contains(got, "k-plguest") {
		t.Errorf("logged-in page must not render the guest prompt:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderMineGuestPrompt asserts the guest first screen renders only the
// "登录后管理片单" prompt (no search form, no quota, no created/collected
// panels) and is still JavaScript-free.
func TestRenderMineGuestPrompt(t *testing.T) {
	got := renderMine(t, MinePage{SiteName: "看剧站", LoggedIn: false})

	if !strings.Contains(got, `<div class="k-plguest">`) {
		t.Errorf("guest prompt missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-plguest__title">登录后管理片单</p>`) {
		t.Errorf("guest prompt title missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-open="login">登录或注册`) {
		t.Errorf("login button missing:\n%s", got)
	}
	if strings.Contains(got, "k-plsearch--mine") {
		t.Errorf("guest page must not render the search form:\n%s", got)
	}
	if strings.Contains(got, "k-plquota") {
		t.Errorf("guest page must not render the quota badge:\n%s", got)
	}
	// The movies "created" panel is login-only, but the midnight panel
	// (k-pl-created-midnight) is always rendered, so match the exact id.
	if strings.Contains(got, `id="k-pl-created"`) {
		t.Errorf("guest page must not render the created panel:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("guest first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderMineFavCard asserts the system "我的收藏" card renders with the
// fav cover, the count and the "部影片" unit, linking to /user/favs.
func TestRenderMineFavCard(t *testing.T) {
	got := renderMine(t, MinePage{
		SiteName:       "看剧站",
		LoggedIn:       true,
		FavoritesCount: 7,
		FavoritesCover: "/pics/fav.jpg",
	})

	if !strings.Contains(got, `<a class="k-plsys" href="/user/favs" data-k-pl-favs-card>`) {
		t.Errorf("favs card link missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/pics/fav.jpg"`) {
		t.Errorf("fav cover missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong>我的收藏</strong>`) {
		t.Errorf("favs title missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-plsys__badge">默认片单</span>`) {
		t.Errorf("favs badge missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-k-pl-fav-count>7</span> 部影片`) {
		t.Errorf("favs count meta missing:\n%s", got)
	}
}

// TestRenderMineFavCoverFallback asserts the fav cover falls back to the first
// collected cover, then the first created cover, then the empty decorative
// cover — exactly like mine.twig.
func TestRenderMineFavCoverFallback(t *testing.T) {
	t.Run("explicit", func(t *testing.T) {
		got := renderMine(t, MinePage{
			FavoritesCover: "/a.jpg",
			Collected:      []MineCard{{Pic: "/b.jpg"}},
		})
		if !strings.Contains(got, `src="/a.jpg"`) || strings.Contains(got, `src="/b.jpg"`) {
			t.Errorf("explicit cover must win:\n%s", got)
		}
	})
	t.Run("collected-first", func(t *testing.T) {
		got := renderMine(t, MinePage{
			Collected: []MineCard{{Pic: "/b.jpg"}},
			Created:   []MineCard{{Pic: "/c.jpg"}},
		})
		if !strings.Contains(got, `src="/b.jpg"`) {
			t.Errorf("collected cover fallback missing:\n%s", got)
		}
	})
	t.Run("created-second", func(t *testing.T) {
		got := renderMine(t, MinePage{Created: []MineCard{{Pic: "/c.jpg"}}})
		if !strings.Contains(got, `src="/c.jpg"`) {
			t.Errorf("created cover fallback missing:\n%s", got)
		}
	})
	t.Run("empty-decorative", func(t *testing.T) {
		got := renderMine(t, MinePage{})
		if !strings.Contains(got, `k-plsys__cover k-plsys__cover--empty`) {
			t.Errorf("empty decorative cover missing:\n%s", got)
		}
	})
}

// TestRenderMineCards asserts the created, collected and midnight grids render
// each card with the /playlists/{id} link, the poster (with placeholder
// fallback) and the correct meta line.
func TestRenderMineCards(t *testing.T) {
	got := renderMine(t, MinePage{
		SiteName: "看剧站",
		LoggedIn: true,
		Created: []MineCard{
			{ID: 7, Pic: "/pics/7.jpg", Title: "经典港片", Sub: "公开", Num: 12},
			{ID: 9, Title: "科幻合集", Num: 3},
		},
		Collected: []MineCard{
			{ID: 21, Pic: "/pics/21.jpg", Title: "收藏的片单", Num: 5},
		},
		CreatedMidnight: []MineCard{
			{ID: 31, Title: "午夜片单A", Num: 4},
		},
	})

	if !strings.Contains(got, `<div class="k-plgrid k-plgrid--mine">`) {
		t.Errorf("grid missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-plcard" href="/playlists/7"`) {
		t.Errorf("card link /playlists/7 missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/pics/7.jpg"`) {
		t.Errorf("card poster missing:\n%s", got)
	}
	if !strings.Contains(got, "经典港片") {
		t.Errorf("card title missing:\n%s", got)
	}
	// created card meta: "num 部影片" (no sub).
	if !strings.Contains(got, "12 部影片") {
		t.Errorf("created card meta missing:\n%s", got)
	}
	// created card must not render the visibility sub in the meta line.
	if strings.Contains(got, "公开 · 12") {
		t.Errorf("created card must not render sub in meta:\n%s", got)
	}
	// collected card meta: "我收藏的 · num 部影片".
	if !strings.Contains(got, "我收藏的 · 5 部影片") {
		t.Errorf("collected card meta missing:\n%s", got)
	}
	// midnight card meta: "num 部影片".
	if !strings.Contains(got, "4 部影片") {
		t.Errorf("midnight card meta missing:\n%s", got)
	}
	// placeholder poster fallback for cards without a pic.
	if !strings.Contains(got, `src="`+PlaceholderPoster+`"`) {
		t.Errorf("placeholder poster fallback missing:\n%s", got)
	}
	// card alt text is the title (unlike share_code, which used alt="").
	if !strings.Contains(got, `alt="经典港片"`) {
		t.Errorf("card alt text missing:\n%s", got)
	}
}

// TestRenderMineEmptyStates asserts the three empty states render server-side
// with their v11 titles, descriptions and action links — still without JS.
func TestRenderMineEmptyStates(t *testing.T) {
	got := renderMine(t, MinePage{SiteName: "看剧站", LoggedIn: true})

	if !strings.Contains(got, `<p class="k-plempty__title">还没有自定义片单</p>`) {
		t.Errorf("created empty title missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-plempty__desc">按题材、心情或想分享的人，建立第一份片单。</p>`) {
		t.Errorf("created empty desc missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-open="create-playlist" data-k-pl-kind="movies">创建片单`) {
		t.Errorf("created empty create button missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-plempty__title">还没有收藏片单</p>`) {
		t.Errorf("collected empty title missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-plpage__empty-btn" href="/playlists/explore">去探索</a>`) {
		t.Errorf("collected empty explore link missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-plempty__title">还没有午夜片单</p>`) {
		t.Errorf("midnight empty title missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-plpage__empty-btn" href="/midnight-theater">进入午夜剧场</a>`) {
		t.Errorf("midnight empty enter link missing:\n%s", got)
	}
	if strings.Contains(got, "k-plgrid") {
		t.Errorf("empty page must not render the grid:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderMineErrorState asserts the error state takes precedence over the
// panels/grids/empty states and that the page shell (header + kind tabs) is
// still rendered.
func TestRenderMineErrorState(t *testing.T) {
	got := renderMine(t, MinePage{
		SiteName: "看剧站",
		LoggedIn: true,
		Error:    "片单加载失败，请稍后重试",
		Created:  []MineCard{{ID: 1, Title: "片单"}},
	})

	if !strings.Contains(got, `<div class="k-rail-error" role="alert">片单加载失败，请稍后重试</div>`) {
		t.Errorf("error-state block missing:\n%s", got)
	}
	if strings.Contains(got, "k-plgrid") {
		t.Errorf("error page must not render the card grid:\n%s", got)
	}
	if strings.Contains(got, "k-plempty") {
		t.Errorf("error page must not render the empty state:\n%s", got)
	}
	if strings.Contains(got, "k-plguest") {
		t.Errorf("error page must not render the guest prompt:\n%s", got)
	}
	if !strings.Contains(got, `data-k-pl-limit="20"`) {
		t.Errorf("error page must keep the page shell:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("error first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderMineEscapesItems asserts item title markup and hostile URLs are
// escaped, never emitted as executable markup (XSS counter-example).
func TestRenderMineEscapesItems(t *testing.T) {
	got := renderMine(t, MinePage{
		SiteName: "看剧站",
		LoggedIn: true,
		Created: []MineCard{
			{ID: 1, Title: "第一片单 <b>危险</b>", Num: 2},
			{ID: 2, Title: "第二片单", Pic: "javascript:alert(1)"},
		},
		Collected: []MineCard{
			{ID: 3, Title: `收藏 <img src=x onerror=alert(1)>`, Num: 1},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一片单 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped item title missing:\n%s", got)
	}
	if strings.Contains(got, "<img src=x") {
		t.Errorf("hostile collected title was not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderMineEscapesErrorState is the XSS counter-example for the error
// state: a hostile error message must not inject markup.
func TestRenderMineEscapesErrorState(t *testing.T) {
	got := renderMine(t, MinePage{
		SiteName: "看剧站",
		Error:    `<img src=x onerror=alert(1)>加载失败`,
	})

	if strings.Contains(got, "<img src=x") {
		t.Errorf("hostile error message was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;img src=x onerror=alert(1)&gt;加载失败") {
		t.Errorf("escaped error message missing:\n%s", got)
	}
}

// TestMinePageJSONContract locks the wire shape the internal page API must
// produce for the kanju playlist mine page, and that a round-trip through json
// preserves the value.
func TestMinePageJSONContract(t *testing.T) {
	p := MinePage{
		SiteName:       "看剧站",
		Title:          "片单 - 看剧站",
		Description:    "示例描述",
		Canonical:      "https://example.test/playlists",
		Robots:         "index,follow",
		Lang:           "zh-Hans",
		LoggedIn:       true,
		Limit:          20,
		FavoritesCount: 7,
		FavoritesCover: "/pics/fav.jpg",
		Created:        []MineCard{{ID: 7, Pic: "/pics/7.jpg", Title: "经典港片", Sub: "公开", Num: 12}},
		Collected:      []MineCard{{ID: 21, Title: "收藏的片单", Num: 5}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	for _, want := range []string{
		`"site_name":"看剧站"`,
		`"title":"片单 - 看剧站"`,
		`"description":"示例描述"`,
		`"canonical":"https://example.test/playlists"`,
		`"robots":"index,follow"`,
		`"lang":"zh-Hans"`,
		`"logged_in":true`,
		`"limit":20`,
		`"favorites_count":7`,
		`"favorites_cover":"/pics/fav.jpg"`,
		`"created":[{"id":7,"pic":"/pics/7.jpg","title":"经典港片","sub":"公开","num":12}]`,
		`"collected":[{"id":21,"title":"收藏的片单","num":5}]`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal contract missing %s:\n got: %s", want, b)
		}
	}

	var back MinePage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestMineCardOmitEmpty locks the omitempty wire behavior for the optional
// id/pic/sub/num fields (zero values must serialize away).
func TestMineCardOmitEmpty(t *testing.T) {
	p := MinePage{Created: []MineCard{{Title: "片单"}}}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(b), `"created":[{"title":"片单"}]`) {
		t.Errorf("item omitempty not honored:\n%s", b)
	}
}

// TestRenderMineTemplateName locks the lookup name: ParseFS names the template
// by its base name ("mine.html"), which is the exact value the internal page
// API must dispatch on once the shared renderer learns theme dispatch.
func TestRenderMineTemplateName(t *testing.T) {
	if mineTmpl.Name() != "mine.html" {
		t.Errorf("template base name = %q, want %q", mineTmpl.Name(), "mine.html")
	}
	if mineTmpl.Lookup("mine.html") == nil {
		t.Errorf("Lookup(%q) is nil", "mine.html")
	}
}
