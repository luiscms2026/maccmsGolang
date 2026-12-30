package role

import (
	"encoding/json"
	"reflect"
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

// fullDetailPage returns a populated role detail page for positive-path
// assertions.
func fullDetailPage() DetailPage {
	return DetailPage{
		SiteName:    "噜噜视频",
		Title:       "叶文洁 - 噜噜视频",
		Description: "合成描述",
		Keywords:    "角色,人物",
		Canonical:   "https://example.test/role/1",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/role/1"},
			{Lang: "zh-Hant", Href: "/zh-Hant/role/1"},
		},
		PageTitle: "角色详情",
		Role: RoleDetail{
			ID:      1,
			Name:    "叶文洁",
			Pic:     "https://example.test/role/1.jpg",
			Remarks: "主角",
			Content: "合成角色介绍",
		},
		Vod: &VodCard{
			ID:   42,
			Name: "三体",
			Pic:  "https://example.test/poster/42.jpg",
		},
	}
}

func TestRenderDetailNoJSFirstScreen(t *testing.T) {
	got := renderDetail(t, fullDetailPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-detail__title">叶文洁</h1>`) {
		t.Errorf("role name missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">角色详情</span>`) {
		t.Errorf("title-bar text missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-page__back" href="/" data-k-safe-back aria-label="返回">返回</a>`) {
		t.Errorf("back link missing or wrong label (v11 page_back = 返回):\n%s", got)
	}
	// v11 _generic/detail.twig renders the generic tags/year·area/blurb·sub
	// blocks only when the fields exist; `role` has none of them, so they must
	// not appear (role has no class/classes/year/area/blurb/sub).
	if strings.Contains(got, "k-detail__tags") {
		t.Errorf("tagless role must not render the tags block:\n%s", got)
	}
	if strings.Contains(got, "k-detail__sub") {
		t.Errorf("role without year/area/blurb/sub must not render a sub line:\n%s", got)
	}
	// No related grid: v11's role controller passes related_roles, not the
	// `related` variable _generic/detail.twig reads.
	if strings.Contains(got, "k-sec") || strings.Contains(got, "k-grid") {
		t.Errorf("role detail must not render a related grid:\n%s", got)
	}
}

func TestRenderDetailMetadata(t *testing.T) {
	got := renderDetail(t, fullDetailPage())

	if !strings.Contains(got, "<title>叶文洁 - 噜噜视频</title>") {
		t.Errorf("title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="角色,人物">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/role/1">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/role/1">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hant" href="/zh-Hant/role/1">`) {
		t.Errorf("zh-Hant alternate missing:\n%s", got)
	}
}

func TestRenderDetailSocialMetaFromParentVod(t *testing.T) {
	got := renderDetail(t, fullDetailPage())

	// lulu seo_meta.twig picks the parent `vod` first (role is not in
	// SocialMeta::KINDS), so the social meta is for the video, og:type video.other.
	for _, want := range []string{
		`<meta property="og:type" content="video.other">`,
		`<meta property="og:title" content="三体">`,
		`<meta property="og:description" content="合成描述">`,
		`<meta property="og:url" content="https://example.test/role/1">`,
		`<meta property="og:image" content="https://example.test/poster/42.jpg">`,
		`<meta name="twitter:card" content="summary_large_image">`,
		`<meta name="twitter:title" content="三体">`,
		`<meta name="twitter:description" content="合成描述">`,
		`<meta name="twitter:image" content="https://example.test/poster/42.jpg">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("social meta missing %q:\n%s", want, got)
		}
	}
	// The social meta is for the parent video, not the role name.
	if strings.Contains(got, `<meta property="og:title" content="叶文洁">`) {
		t.Errorf("social meta must use the parent video title, not the role name:\n%s", got)
	}
}

func TestRenderDetailNoParentVodOmitsSocialMeta(t *testing.T) {
	got := renderDetail(t, DetailPage{
		SiteName:    "噜噜视频",
		Description: "合成描述",
		Role:        RoleDetail{ID: 1, Name: "叶文洁", Pic: "https://example.test/role/1.jpg"},
	})

	// role is not in SocialMeta::KINDS; without a parent video no og/twitter is
	// emitted (v11 social_meta('role', …) returns '').
	if strings.Contains(got, "og:") || strings.Contains(got, "twitter:") {
		t.Errorf("role without a visible parent video must not emit social meta:\n%s", got)
	}
	if strings.Contains(got, "ld+json") {
		t.Errorf("JSON-LD must be omitted (D05 H.3):\n%s", got)
	}
}

func TestRenderDetailNoImageOmitsSocialImage(t *testing.T) {
	got := renderDetail(t, DetailPage{
		SiteName: "噜噜视频",
		Role:     RoleDetail{Name: "无名角色"},
		Vod:      &VodCard{Name: "三体"},
	})
	if strings.Contains(got, "og:image") || strings.Contains(got, "twitter:image") {
		t.Errorf("parent video without a poster must not emit og:image/twitter:image:\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:type" content="video.other">`) {
		t.Errorf("og:type must still be present for a named parent video:\n%s", got)
	}
}

func TestRenderDetailEscapesContent(t *testing.T) {
	const evil = `合成 <角色> "标题" & 详情`
	got := renderDetail(t, DetailPage{
		SiteName: "噜噜视频",
		Role: RoleDetail{
			Name:    evil,
			Content: "角色介绍 <b>危险</b>",
			Remarks: "备注 <u>下划线</u>",
		},
	})

	const escaped = "合成 &lt;角色&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<h1 class=\"k-detail__title\">"+escaped+"</h1>") {
		t.Errorf("escaped role name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<角色>") {
		t.Errorf("raw markup in name was not escaped:\n%s", got)
	}
	// content is escaped text (documented divergence from v11 |raw).
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("content markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "角色介绍 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped content missing:\n%s", got)
	}
	// remarks badge is escaped.
	if strings.Contains(got, "备注 <u>下划线</u>") {
		t.Errorf("remarks markup was not escaped:\n%s", got)
	}
}

func TestRenderDetailEscapesSocialMeta(t *testing.T) {
	got := renderDetail(t, DetailPage{
		SiteName: "噜噜视频",
		Role:     RoleDetail{Name: "叶文洁"},
		Vod: &VodCard{
			Name: `合成 <视频> "标题" & 详情`,
		},
	})

	if strings.Contains(got, `<视频>`) {
		t.Errorf("raw markup in parent video title was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `合成 &lt;视频&gt;`) {
		t.Errorf("escaped parent video title missing from og:title:\n%s", got)
	}
}

func TestRenderDetailLinkEscaping(t *testing.T) {
	got := renderDetail(t, DetailPage{
		SiteName:  "噜噜视频",
		Role:      RoleDetail{Name: "链接页"},
		Canonical: "https://example.test/role/1?a=1&b=2",
		Vod:       &VodCard{Name: "三体", Pic: "https://example.test/p/42.jpg?x=1&y=2"},
	})

	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/role/1?a=1&amp;b=2">`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:image" content="https://example.test/p/42.jpg?x=1&amp;y=2">`) {
		t.Errorf("ampersand in og:image not escaped:\n%s", got)
	}
}

func TestRenderDetailEmptyState(t *testing.T) {
	got := renderDetail(t, DetailPage{})

	if !strings.Contains(got, "<title>角色详情</title>") {
		t.Errorf("empty role title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-detail__title\">角色详情</h1>") {
		t.Errorf("empty role h1 fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">角色详情</span>`) {
		t.Errorf("empty role bar-title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `src="`+PlaceholderPoster+`"`) {
		t.Errorf("empty poster placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-lcard__tag") {
		t.Errorf("remark-less role must not render the badge:\n%s", got)
	}
	if strings.Contains(got, "k-detail__content") {
		t.Errorf("empty content must not render a content block:\n%s", got)
	}
	if strings.Contains(got, "og:") || strings.Contains(got, "twitter:") {
		t.Errorf("empty model must not emit social meta:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

func TestRenderDetailURLSchemeNeutralized(t *testing.T) {
	got := renderDetail(t, DetailPage{
		SiteName:  "噜噜视频",
		Role:      RoleDetail{Name: "危险协议", Pic: "javascript:alert(1)"},
		Canonical: "javascript:alert(3)",
		Vod:       &VodCard{Name: "三体", Pic: "https://example.test/poster/42.jpg"},
	})

	// html/template neutralizes unsafe URL schemes in URL contexts instead of
	// emitting them: the cover <img src> and the canonical <link href>.
	if strings.Contains(got, `src="javascript:`) {
		t.Errorf("unsafe URL scheme emitted in cover src:\n%s", got)
	}
	if !strings.Contains(got, `src="#ZgotmplZ"`) {
		t.Errorf("unsafe cover src not neutralized:\n%s", got)
	}
	if strings.Contains(got, `href="javascript:`) {
		t.Errorf("unsafe URL scheme emitted in canonical href:\n%s", got)
	}
	if !strings.Contains(got, `href="#ZgotmplZ"`) {
		t.Errorf("unsafe canonical href not neutralized:\n%s", got)
	}
}

func TestRenderDetailContentPresent(t *testing.T) {
	got := renderDetail(t, DetailPage{
		SiteName: "噜噜视频",
		Role:     RoleDetail{Name: "叶文洁", Remarks: "主角", Content: "合成角色介绍"},
	})

	if !strings.Contains(got, `<span class="k-lcard__tag">主角</span>`) {
		t.Errorf("remarks badge missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-detail__content">合成角色介绍</div>`) {
		t.Errorf("content block missing:\n%s", got)
	}
}

func TestRenderDetailDocumentTitleFallback(t *testing.T) {
	if got := (DetailPage{SiteName: "噜噜视频", Role: RoleDetail{Name: "叶文洁"}}).DocumentTitle(); got != "叶文洁 - 噜噜视频" {
		t.Errorf("fallback title composition mismatch, got %q", got)
	}
	if got := (DetailPage{Role: RoleDetail{Name: "叶文洁"}}).DocumentTitle(); got != "叶文洁" {
		t.Errorf("no-site fallback mismatch, got %q", got)
	}
	if got := (DetailPage{}).DocumentTitle(); got != "角色详情" {
		t.Errorf("empty role fallback mismatch, got %q", got)
	}
	if got := (DetailPage{SiteName: "噜噜视频", Title: "显式标题", Role: RoleDetail{Name: "叶文洁"}}).DocumentTitle(); got != "显式标题" {
		t.Errorf("explicit Title must win, got %q", got)
	}
	if got := (DetailPage{}).BarTitle(); got != "角色详情" {
		t.Errorf("empty BarTitle must default to 角色详情, got %q", got)
	}
	if got := (DetailPage{PageTitle: "自定义"}).BarTitle(); got != "自定义" {
		t.Errorf("explicit PageTitle must win, got %q", got)
	}
	if got := (RoleDetail{}).Title(); got != "角色详情" {
		t.Errorf("empty RoleDetail.Title must default to 角色详情, got %q", got)
	}
}

func TestRenderDetailPageJSONContract(t *testing.T) {
	p := fullDetailPage()

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"title":"叶文洁 - 噜噜视频"`,
		`"description":"合成描述"`,
		`"keywords":"角色,人物"`,
		`"canonical":"https://example.test/role/1"`,
		`"robots":"index,follow"`,
		`"lang":"zh-Hans"`,
		`"alternates":[{"lang":"zh-Hans","href":"/role/1"},{"lang":"zh-Hant","href":"/zh-Hant/role/1"}]`,
		`"page_title":"角色详情"`,
		`"role":{"id":1,"name":"叶文洁","pic":"https://example.test/role/1.jpg","remarks":"主角","content":"合成角色介绍"}`,
		`"vod":{"id":42,"name":"三体","pic":"https://example.test/poster/42.jpg"}`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n got: %s", want, b)
		}
	}

	var back DetailPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

func TestRenderDetailPageJSONOmittedWhenEmpty(t *testing.T) {
	p := DetailPage{Role: RoleDetail{Name: "叶文洁"}}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got := string(b)
	for _, key := range []string{`"site_name"`, `"title"`, `"description"`, `"keywords"`, `"canonical"`, `"robots"`, `"lang"`, `"alternates"`, `"page_title"`, `"vod"`} {
		if strings.Contains(got, key) {
			t.Errorf("unset field %s must be omitted, got: %s", key, got)
		}
	}
}

// TestRenderDetailParentVodSocialMetaOnly locks the 详情关联作品 theme
// difference: the parent video (vod) is consumed only by the social meta
// (og/twitter), never rendered in the body. v11 _generic/detail.twig sets
// _it = role (not vod) and reads `related` (not related_roles), so the role
// detail body carries the role only; the vod name appears exactly twice
// (og:title + twitter:title).
func TestRenderDetailParentVodSocialMetaOnly(t *testing.T) {
	got := renderDetail(t, fullDetailPage())

	if !strings.Contains(got, `<h1 class="k-detail__title">叶文洁</h1>`) {
		t.Errorf("role name missing from h1:\n%s", got)
	}
	if n := strings.Count(got, "三体"); n != 2 {
		t.Errorf("parent video name must appear only in og:title+twitter:title (2x), got %d:\n%s", n, got)
	}
	// related_roles is passed by the controller but _generic/detail.twig reads
	// `related`, so there is no related grid.
	if strings.Contains(got, "k-sec") || strings.Contains(got, "相关结果") {
		t.Errorf("role detail must not render a related grid:\n%s", got)
	}
}
