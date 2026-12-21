package actor

import (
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

// TestRenderIndexFullPage drives the export entrypoint with a synthetic
// page.Model and asserts the real HTML it produces carries the shell fields
// from page.Model, the actor fields from page.ActorData, the card grid and the
// server-rendered pager — all without JavaScript. It does not re-test the
// actor_index package's card/pager internals; it locks the model mapping.
func TestRenderIndexFullPage(t *testing.T) {
	m := page.Model{
		Title:       "演员 - 噜噜视频",
		Description: "合成描述",
		Canonical:   "https://example.test/actor",
		Robots:      "index,follow",
		Data: page.Data{
			Actors: &page.ActorData{
				SiteName: "噜噜视频",
				Lang:     "zh-Hans",
				Keywords: "演员,明星",
				Alternates: []page.ActorAlternate{
					{Lang: "zh-Hans", Href: "/actor"},
					{Lang: "zh-Hant", Href: "/zh-Hant/actor"},
				},
				Items: []page.ActorCard{
					{ID: 42, TypeID: 8, Name: "张三", URL: "/actor/42.html", Pic: "/p/42.jpg", Remarks: "演员", Blurb: "代表作《第一集》", Area: "内地"},
					{ID: 43, Name: "李四", Pic: "/p/43.jpg"},
				},
				Pagination: page.ActorPagination{Page: 2, PerPage: 20, Total: 60, TotalPages: 3},
			},
		},
	}

	got := renderIndex(t, m)

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<title>演员 - 噜噜视频</title>`,
		`<meta name="description" content="合成描述">`,
		`<meta name="keywords" content="演员,明星">`,
		`<link rel="canonical" href="https://example.test/actor">`,
		`<meta name="robots" content="index,follow">`,
		`<html lang="zh-Hans">`,
		`<link rel="alternate" hreflang="zh-Hans" href="/actor">`,
		`<link rel="alternate" hreflang="zh-Hant" href="/zh-Hant/actor">`,
		`<h1 class="k-page__title">演员</h1>`,
		`href="/actor/42.html"`,
		`<span class="k-lcard__title">张三</span>`,
		`<span class="k-lcard__meta">代表作《第一集》</span>`,
		// Server resolved URL is absent for the second card, so the
		// content_card fallback applies: /play/43/1/1.html.
		`href="/play/43/1/1.html"`,
		`href="?page=1"`, // prev
		`href="?page=3"`, // next
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in rendered HTML:\n%s", want, got)
		}
	}
}

// TestRenderIndexEmptyAndNil asserts a nil Data.Actors and an empty items
// slice both render the server-side empty state (no grid, no pager) instead of
// panicking, without JavaScript.
func TestRenderIndexEmptyAndNil(t *testing.T) {
	for name, m := range map[string]page.Model{
		"nil actors": {Title: "演员 - 噜噜视频"},
		"empty items": {Title: "演员 - 噜噜视频", Data: page.Data{
			Actors: &page.ActorData{SiteName: "噜噜视频", Pagination: page.ActorPagination{Page: 1, TotalPages: 1}},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			got := renderIndex(t, m)
			if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
				t.Errorf("empty-state placeholder missing:\n%s", got)
			}
			if strings.Contains(got, "k-grid") || strings.Contains(got, "lulu-browse__pager") {
				t.Errorf("empty page must not render a grid or pager:\n%s", got)
			}
			if strings.Contains(got, "<script") {
				t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
			}
		})
	}
}

// TestRenderIndexEscapesContent asserts fields arriving through page.Model are
// escaped and unsafe URL schemes neutralized, exercising the adapter's mapping
// rather than the theme slice's escaping logic in isolation.
func TestRenderIndexEscapesContent(t *testing.T) {
	got := renderIndex(t, page.Model{
		Title: `合成 <演员> "标题" & 详情`,
		Data: page.Data{Actors: &page.ActorData{
			SiteName: "噜噜视频",
			Items: []page.ActorCard{
				{Name: "张三 <b>危险</b>", URL: "javascript:alert(1)", Pic: "/p/1.jpg"},
			},
		}},
	})

	if !strings.Contains(got, "合成 &lt;演员&gt; &#34;标题&#34; &amp; 详情") {
		t.Errorf("escaped document title missing:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("card markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme was emitted verbatim:\n%s", got)
	}
}

// TestRenderDetailFullPage drives the detail entrypoint with a synthetic
// page.Model and asserts the real HTML carries the shell fields, the actor
// profile and the social metadata, without JavaScript.
func TestRenderDetailFullPage(t *testing.T) {
	m := page.Model{
		Title:       "张三 - 噜噜视频",
		Description: "合成描述",
		Canonical:   "https://example.test/actor/1",
		Robots:      "index,follow",
		Data: page.Data{Actors: &page.ActorData{
			SiteName: "噜噜视频",
			Lang:     "zh-Hans",
			Keywords: "演员,明星",
			Alternates: []page.ActorAlternate{
				{Lang: "zh-Hans", Href: "/actor/1"},
				{Lang: "zh-Hant", Href: "/zh-Hant/actor/1"},
			},
			Actor: &page.ActorCard{
				ID:      1,
				TypeID:  8,
				Name:    "张三",
				Pic:     "https://example.test/actor/1.jpg",
				Classes: []string{"动作", "悬疑"},
				Year:    "1990",
				Area:    "内地",
				Remarks: "演员",
				Blurb:   "代表作《第一集》",
				Content: "个人介绍",
			},
		}},
	}

	got := renderDetail(t, m)

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<title>张三 - 噜噜视频</title>`,
		`<meta name="description" content="合成描述">`,
		`<meta name="keywords" content="演员,明星">`,
		`<link rel="canonical" href="https://example.test/actor/1">`,
		`<meta name="robots" content="index,follow">`,
		`<html lang="zh-Hans">`,
		`<link rel="alternate" hreflang="zh-Hans" href="/actor/1">`,
		`<link rel="alternate" hreflang="zh-Hant" href="/zh-Hant/actor/1">`,
		`<span class="k-page__bar-title">演员详情</span>`,
		`<h1 class="k-detail__title">张三</h1>`,
		`<span class="k-lcard__tag">演员</span>`,
		`<span>动作</span>`,
		`<span>悬疑</span>`,
		`>1990 · 内地<`,
		`<div class="k-detail__content">个人介绍</div>`,
		`<meta property="og:type" content="profile">`,
		`<meta property="og:title" content="张三">`,
		`<meta property="og:image" content="https://example.test/actor/1.jpg">`,
		`<meta name="twitter:card" content="summary_large_image">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in rendered HTML:\n%s", want, got)
		}
	}
}

// TestRenderDetailEscapesContent asserts the adapter maps the actor fields
// through to a rendering that escapes markup (content, blurb, tags).
func TestRenderDetailEscapesContent(t *testing.T) {
	got := renderDetail(t, page.Model{
		Data: page.Data{Actors: &page.ActorData{
			Actor: &page.ActorCard{
				Name:    "张三 <b>危险</b>",
				Content: "个人介绍 <b>危险</b>",
				Blurb:   "简介 & <i>斜体</i>",
				Classes: []string{"<危险>", "A&B"},
			},
		}},
	})

	if !strings.Contains(got, "<h1 class=\"k-detail__title\">张三 &lt;b&gt;危险&lt;/b&gt;</h1>") {
		t.Errorf("escaped actor name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("content markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "个人介绍 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped content missing:\n%s", got)
	}
	if strings.Contains(got, "<危险>") {
		t.Errorf("tag markup was not escaped:\n%s", got)
	}
}

// TestRenderDetailEmptyAndNil asserts a nil Data.Actors and a nil Actor both
// render the empty detail shell ("演员详情" title fallback + placeholder
// poster) without panicking or JavaScript.
func TestRenderDetailEmptyAndNil(t *testing.T) {
	for name, m := range map[string]page.Model{
		"nil actors": {},
		"nil actor":  {Data: page.Data{Actors: &page.ActorData{}}},
	} {
		t.Run(name, func(t *testing.T) {
			got := renderDetail(t, m)
			if !strings.Contains(got, `<title>演员详情</title>`) {
				t.Errorf("empty actor title fallback missing:\n%s", got)
			}
			if !strings.Contains(got, `<h1 class="k-detail__title">演员详情</h1>`) {
				t.Errorf("empty actor h1 fallback missing:\n%s", got)
			}
			if strings.Contains(got, "k-sec") {
				t.Errorf("empty detail must not render a related grid:\n%s", got)
			}
			if strings.Contains(got, "<script") {
				t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
			}
		})
	}
}

// TestRenderDetailIgnoresRelatedVodsRoles locks the v11 lulu theme difference:
// Actor::show() provides related_vods/roles, but _generic/detail.twig reads
// `related`, which the actor controller never sets, so the lulu actor detail
// page renders no related grid. The adapter must not invent one.
func TestRenderDetailIgnoresRelatedVodsRoles(t *testing.T) {
	got := renderDetail(t, page.Model{
		Data: page.Data{Actors: &page.ActorData{
			Actor: &page.ActorCard{Name: "张三"},
			RelatedVods: []page.ActorCard{
				{ID: 2, Name: "第一集", URL: "/vod/2.html"},
			},
			Roles: []page.ActorCard{
				{ID: 3, Name: "角色甲", VodName: "第一集", URL: "/role/3.html"},
			},
		}},
	})

	if strings.Contains(got, "k-sec") || strings.Contains(got, "相关结果") {
		t.Errorf("lulu actor detail must not render a related grid (v11 reads `related`, not related_vods/roles):\n%s", got)
	}
	if strings.Contains(got, "/vod/2.html") || strings.Contains(got, "/role/3.html") {
		t.Errorf("related_vods/roles URLs must not leak into the lulu actor detail page:\n%s", got)
	}
}
