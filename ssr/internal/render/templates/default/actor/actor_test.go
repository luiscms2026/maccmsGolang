package actor

import (
	"errors"
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

func renderIndex(t *testing.T, m page.Model) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderIndex(&sb, m); err != nil {
		t.Fatalf("RenderIndex: %v", err)
	}
	return sb.String()
}

func renderDetail(t *testing.T, m page.Model) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderDetail(&sb, m); err != nil {
		t.Fatalf("RenderDetail: %v", err)
	}
	return sb.String()
}

func indexModel() page.Model {
	return page.Model{
		Template:    "default/actor/index",
		Title:       "演员",
		Description: "演员列表",
		Canonical:   "https://example.test/actor?blood=A",
		Robots:      "index,follow",
		Data: page.Data{Actors: &page.ActorData{
			SiteName: "默认站",
			Lang:     "zh-Hans",
			Keywords: "演员,明星",
			Alternates: []page.ActorAlternate{
				{Lang: "en", Href: "https://example.test/en/actor"},
			},
			ListQuery:  map[string]string{"blood": "A"},
			Pagination: page.ActorPagination{Page: 2, PerPage: 20, Total: 100, TotalPages: 5},
			Items: []page.ActorCard{
				{ID: 1, Name: "张三", URL: "/actor/1.html", PicThumb: "/pic/1t.jpg", Pic: "/pic/1.jpg", Remarks: "内地", Sub: "美国 & 中国"},
				{ID: 2, Name: "李四", URL: "/actor/2.html"},
			},
		}},
	}
}

// TestRenderIndexFromPageModel drives the contract entry point with a synthetic
// page.Model and asserts it produces the real actor index HTML: the SEO shell
// (title/description/canonical/robots/hreflang), the filter bar, the card grid
// (with pic_thumb over pic and the remarks badge) and the filter-preserving
// pager — without re-testing the actor_index slice in depth.
func TestRenderIndexFromPageModel(t *testing.T) {
	got := renderIndex(t, indexModel())

	for _, want := range []string{
		"<title>演员 - 默认站</title>",
		`content="演员列表"`,
		`href="https://example.test/actor?blood=A"`,
		`<link rel="alternate" hreflang="en" href="https://example.test/en/actor">`,
		`<h1 class="title">演员</h1>`,
		`data-filter="blood"`,
		`<a href="/actor?blood=A&amp;page=1">首页</a>`,
		`<a href="/actor?blood=A&amp;page=3">下一页</a>`,
		`href="/actor/1.html"`,
		`<img src="/pic/1t.jpg" alt="张三" loading="lazy">`,
		`<span class="pic_text">内地</span>`,
		"美国 &amp; 中国",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("index output missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("index first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderIndexBaseFromCanonical locks the base-path derivation: the
// canonical path is the link base, and a language-prefixed canonical is kept.
func TestRenderIndexBaseFromCanonical(t *testing.T) {
	en := indexModel()
	en.Data.Actors.Lang = "en"
	en.Data.Actors.ListQuery = nil
	en.Data.Actors.Pagination = page.ActorPagination{Page: 1, TotalPages: 3, Total: 30}
	en.Canonical = "https://example.test/en/actor"
	en.Data.Actors.Alternates = nil
	en.Data.Actors.Items = []page.ActorCard{{ID: 1, Name: "张三", URL: "/en/actor/1.html"}}

	got := renderIndex(t, en)
	if !strings.Contains(got, `<a href="/en/actor?page=2">Next</a>`) || strings.Contains(got, `>下一页</a>`) {
		t.Errorf("language-prefixed base not preserved in pager links:\n%s", got)
	}
}

// TestRenderDetailFromPageModel drives the detail entry point with a synthetic
// page.Model and asserts the real actor detail HTML: the og:type profile shell,
// the actor hero, the 相关作品 related-vod cards and the 参演角色 role rows.
func TestRenderDetailFromPageModel(t *testing.T) {
	m := page.Model{
		Template:    "default/actor/detail",
		Title:       "张三 - 默认站",
		Description: "演员简介",
		Canonical:   "https://example.test/actor/1.html",
		Robots:      "index,follow",
		Data: page.Data{Actors: &page.ActorData{
			SiteName: "默认站",
			Lang:     "zh-Hans",
			Actor: &page.ActorCard{
				ID:        1,
				Name:      "张三",
				URL:       "/actor/1.html",
				Pic:       "/pic/1.jpg",
				Content:   "<p>个人介绍</p>",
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
				Works:     "《代表作》",
				Up:        128,
			},
			RelatedVods: []page.ActorCard{
				{ID: 9, Name: "影片A", URL: "/vod/9.html", PicThumb: "/pic/v9t.jpg", Pic: "/pic/v9.jpg", Remarks: "已完结", Sub: "主演作品"},
			},
			Roles: []page.ActorCard{
				{ID: 10, Name: "角色甲", URL: "/role/10.html", Pic: "/pic/r10.jpg", VodName: "影片A", Remarks: "主角"},
			},
		}},
	}

	got := renderDetail(t, m)
	for _, want := range []string{
		"<title>张三 - 默认站</title>",
		`<meta property="og:type" content="profile">`,
		`class="actor-detail-csr-body"`,
		`<h3 class="title show-pc">张三</h3>`,
		`<em class="digg_num">128</em>`,
		`<span>性别：</span>男`,
		`<span>毕业院校：</span>中央戏剧学院`,
		`<span>别名：</span>三哥`,
		`<div class="content_body">个人介绍</div>`,
		`<h3>代表作品</h3>`,
		`href="/vod/9.html"`,
		`<img src="/pic/v9t.jpg" alt="影片A" loading="lazy">`,
		`<h2>参演角色</h2>`,
		`href="/role/10.html"`,
		`<h4 class="title">角色甲</h4>`,
		`《影片A》`,
		`data-mid="8" data-id="1" data-type="hits"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("detail output missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("detail first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderIndexMissingActors locks the contract error: a model without
// Data.Actors is not an actor page and must not render as one.
func TestRenderIndexMissingActors(t *testing.T) {
	err := RenderIndex(&strings.Builder{}, page.Model{Template: "default/actor/index"})
	if !errors.Is(err, ErrMissingActorData) {
		t.Fatalf("RenderIndex error = %v, want ErrMissingActorData", err)
	}
}

// TestRenderDetailMissingActor locks the contract error: a detail model without
// an actor (or without actors data) is rejected.
func TestRenderDetailMissingActor(t *testing.T) {
	if err := RenderDetail(&strings.Builder{}, page.Model{Template: "default/actor/detail"}); !errors.Is(err, ErrMissingActorData) {
		t.Fatalf("RenderDetail(nil actors) error = %v, want ErrMissingActorData", err)
	}
	m := page.Model{Template: "default/actor/detail", Data: page.Data{Actors: &page.ActorData{}}}
	if err := RenderDetail(&strings.Builder{}, m); !errors.Is(err, ErrMissingActor) {
		t.Fatalf("RenderDetail(nil actor) error = %v, want ErrMissingActor", err)
	}
}

// TestIndexBase locks the base-path fallback: canonical path wins, then the
// language-prefixed default, then the bare default.
func TestIndexBase(t *testing.T) {
	if got := indexBase("https://example.test/actor?blood=A", "zh-Hans"); got != "/actor" {
		t.Errorf("canonical path = %q", got)
	}
	if got := indexBase("", "en"); got != "/en/actor" {
		t.Errorf("lang fallback = %q", got)
	}
	if got := indexBase("", "zh-Hans"); got != "/actor" {
		t.Errorf("default fallback = %q", got)
	}
	if got := indexBase("not a url", ""); got != "/actor" {
		t.Errorf("unparsable canonical fallback = %q", got)
	}
}

// TestThumbFallback locks the v11 `pic_thumb|default(pic)` resolution.
func TestThumbFallback(t *testing.T) {
	if got := thumb(page.ActorCard{PicThumb: "/t.jpg", Pic: "/p.jpg"}); got != "/t.jpg" {
		t.Errorf("pic_thumb should win: %q", got)
	}
	if got := thumb(page.ActorCard{Pic: "/p.jpg"}); got != "/p.jpg" {
		t.Errorf("pic fallback = %q", got)
	}
	if got := thumb(page.ActorCard{}); got != "" {
		t.Errorf("empty thumb = %q", got)
	}
}
