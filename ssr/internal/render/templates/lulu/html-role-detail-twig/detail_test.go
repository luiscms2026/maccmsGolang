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

// fullPage returns a populated detail page for positive-path assertions. It
// deliberately omits Vod so the "no visible owning film" behaviour (no social
// meta) is exercised by the positive path; the vod-present case is covered by
// dedicated social-meta tests.
func fullPage() Page {
	return Page{
		SiteName:    "噜噜视频",
		Title:       "林晓 - 噜噜视频",
		Description: "合成描述",
		Keywords:    "角色,演员",
		Canonical:   "https://example.test/role/1",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/role/1"},
			{Lang: "zh-Hant", Href: "/zh-Hant/role/1"},
		},
		PageTitle: "角色详情",
		Role: Role{
			ID:        1,
			VodID:     9,
			ActorID:   7,
			ActorName: "王五",
			Name:      "林晓",
			En:        "lin-xiao",
			Remarks:   "主角",
			Pic:       "https://example.test/role/1.jpg",
			Content:   "本剧女主角，勇敢果断。",
		},
	}
}

func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-detail__title">林晓</h1>`) {
		t.Errorf("role name missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">角色详情</span>`) {
		t.Errorf("title-bar text missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-page__back" href="/" data-k-safe-back aria-label="返回">返回</a>`) {
		t.Errorf("back link missing or wrong label (v11 page_back = 返回):\n%s", got)
	}
}

func TestRenderMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "<title>林晓 - 噜噜视频</title>") {
		t.Errorf("title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="角色,演员">`) {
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

// TestRenderNoSocialMetaWhenNoVod verifies that, when the owning film is not
// visible (Vod is nil), the role detail page renders no Open Graph / Twitter
// meta and no JSON-LD. v11 SocialMeta::KINDS only covers vod/art/topic/actor,
// so the bare `role` kind emits nothing — this is the no-vod negative case.
func TestRenderNoSocialMetaWhenNoVod(t *testing.T) {
	got := render(t, fullPage())

	for _, banned := range []string{
		"og:type", "og:title", "og:image", "og:url", "og:description",
		"twitter:card", "twitter:title", "twitter:image", "twitter:description",
		"application/ld+json",
	} {
		if strings.Contains(got, banned) {
			t.Errorf("role detail without a visible film must not emit social meta %q:\n%s", banned, got)
		}
	}
}

// TestRenderSocialMetaWhenVodPresent verifies the vod-driven conditional social
// meta: when Role::show passes a visible owning film (`vod`), v11 seo_meta.twig
// selects `vod` ahead of `role` and emits og:type=video.other plus the Open
// Graph / Twitter tags. JSON-LD remains omitted per D05 H.3 (pending author
// decision, codebase-wide).
func TestRenderSocialMetaWhenVodPresent(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Description: "合成描述",
		Canonical:   "https://example.test/role/1",
		Role:        Role{ID: 1, Name: "林晓", Content: "本剧女主角。"},
		Vod:         &Vod{ID: 9, Name: "长风渡", Pic: "https://example.test/vod/9.jpg"},
	})

	for _, want := range []string{
		`<meta property="og:type" content="video.other">`,
		`<meta property="og:title" content="长风渡">`,
		`<meta property="og:description" content="合成描述">`,
		`<meta property="og:url" content="https://example.test/role/1">`,
		`<meta property="og:image" content="https://example.test/vod/9.jpg">`,
		`<meta name="twitter:card" content="summary_large_image">`,
		`<meta name="twitter:title" content="长风渡">`,
		`<meta name="twitter:description" content="合成描述">`,
		`<meta name="twitter:image" content="https://example.test/vod/9.jpg">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("social meta %q missing when vod is present:\n%s", want, got)
		}
	}
	// JSON-LD is intentionally omitted (D05 H.3 pending author decision).
	if strings.Contains(got, "application/ld+json") {
		t.Errorf("JSON-LD must be omitted (D05 H.3):\n%s", got)
	}
	// The body still renders the role, not the vod.
	if !strings.Contains(got, `<h1 class="k-detail__title">林晓</h1>`) {
		t.Errorf("role <h1> missing when vod is present:\n%s", got)
	}
}

// TestRenderSocialMetaDescriptionFallback verifies SocialMeta::render's
// "description falls back to the title" rule: an empty Description renders the
// vod name as the social description.
func TestRenderSocialMetaDescriptionFallback(t *testing.T) {
	got := render(t, Page{
		Role: Role{Name: "林晓"},
		Vod:  &Vod{ID: 9, Name: "长风渡", Pic: "https://example.test/vod/9.jpg"},
	})

	if !strings.Contains(got, `<meta property="og:description" content="长风渡">`) {
		t.Errorf("empty description must fall back to the vod name:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="twitter:description" content="长风渡">`) {
		t.Errorf("empty description must fall back to the vod name (twitter):\n%s", got)
	}
}

// TestRenderSocialMetaEmptyVodName verifies SocialMeta::render's empty-title
// guard: a present vod with an empty name renders no social meta at all.
func TestRenderSocialMetaEmptyVodName(t *testing.T) {
	got := render(t, Page{
		Role: Role{Name: "林晓"},
		Vod:  &Vod{ID: 9, Pic: "https://example.test/vod/9.jpg"},
	})

	for _, banned := range []string{"og:type", "og:title", "twitter:card", "og:image"} {
		if strings.Contains(got, banned) {
			t.Errorf("vod with empty name must not emit social meta %q:\n%s", banned, got)
		}
	}
}

// TestRenderSocialMetaEscapes verifies that the vod-driven social meta escapes
// the name, description and image URL contextually.
func TestRenderSocialMetaEscapes(t *testing.T) {
	got := render(t, Page{
		Description: `"引号" <尖括号> & 符号`,
		Canonical:   "https://example.test/role/1?a=1&b=2",
		Role:        Role{Name: "林晓"},
		Vod:         &Vod{ID: 9, Name: `长风渡 "引号" <尖>`, Pic: "https://example.test/vod/9.jpg?a=1&b=2"},
	})

	if strings.Contains(got, `content="长风渡 "引号" <尖>"`) {
		t.Errorf("vod name in og:title was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `content="长风渡 &#34;引号&#34; &lt;尖&gt;"`) {
		t.Errorf("escaped vod og:title missing:\n%s", got)
	}
	if !strings.Contains(got, `content="https://example.test/vod/9.jpg?a=1&amp;b=2"`) {
		t.Errorf("ampersand in og:image not escaped:\n%s", got)
	}
	if !strings.Contains(got, `content="https://example.test/role/1?a=1&amp;b=2"`) {
		t.Errorf("ampersand in og:url not escaped:\n%s", got)
	}
	if !strings.Contains(got, `content="&#34;引号&#34; &lt;尖括号&gt; &amp; 符号"`) {
		t.Errorf("escaped social description missing:\n%s", got)
	}
}

func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Role: Role{
			Name:    `林晓 <主角> "标题" & 详情`,
			Remarks: "备注 <u>下划线</u>",
			Content: "介绍 <b>危险</b>",
		},
	})

	const escaped = "林晓 &lt;主角&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<h1 class=\"k-detail__title\">"+escaped+"</h1>") {
		t.Errorf("escaped role name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<主角>") {
		t.Errorf("raw markup in name was not escaped:\n%s", got)
	}
	// content is escaped text (documented divergence from v11 |raw).
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("content markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "介绍 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped content missing:\n%s", got)
	}
	// remarks badge is escaped.
	if strings.Contains(got, "备注 <u>下划线</u>") {
		t.Errorf("remarks markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "备注 &lt;u&gt;下划线&lt;/u&gt;") {
		t.Errorf("escaped remarks missing:\n%s", got)
	}
}

func TestRenderLinkEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		Role:      Role{Name: "链接页", Pic: "https://example.test/role/1.jpg?a=1&b=2"},
		Canonical: "https://example.test/role/1?a=1&b=2",
	})

	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/role/1?a=1&amp;b=2">`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `src="https://example.test/role/1.jpg?a=1&amp;b=2"`) {
		t.Errorf("ampersand in poster src not escaped:\n%s", got)
	}
}

func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, "<title>角色详情</title>") {
		t.Errorf("empty role title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-detail__title\">角色详情</h1>") {
		t.Errorf("empty role h1 fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `src="`+PlaceholderPoster+`"`) {
		t.Errorf("empty poster placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-lcard__tag") {
		t.Errorf("role without remarks must not render the badge:\n%s", got)
	}
	if strings.Contains(got, "k-detail__content") {
		t.Errorf("empty content must not render a content block:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	// No social meta on the empty page either (no vod).
	if strings.Contains(got, "og:type") || strings.Contains(got, "twitter:") || strings.Contains(got, "ld+json") {
		t.Errorf("empty role page must not emit social meta:\n%s", got)
	}
}

func TestRenderRemarksBadge(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Role: Role{Name: "林晓", Remarks: "主角"}})
	if !strings.Contains(got, `<span class="k-lcard__tag">主角</span>`) {
		t.Errorf("remarks badge missing:\n%s", got)
	}
	noBadge := render(t, Page{SiteName: "噜噜视频", Role: Role{Name: "林晓"}})
	if strings.Contains(noBadge, "k-lcard__tag") {
		t.Errorf("role without remarks must not render a badge:\n%s", noBadge)
	}
}

func TestRenderContentBlock(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Role: Role{Name: "林晓", Content: "角色介绍"}})
	if !strings.Contains(got, `<div class="k-detail__content">角色介绍</div>`) {
		t.Errorf("content block missing:\n%s", got)
	}
	noContent := render(t, Page{SiteName: "噜噜视频", Role: Role{Name: "林晓"}})
	if strings.Contains(noContent, "k-detail__content") {
		t.Errorf("role without content must not render a content block:\n%s", noContent)
	}
}

func TestDocTitleFallback(t *testing.T) {
	if got := (Page{SiteName: "噜噜视频", Role: Role{Name: "林晓"}}).DocTitle(); got != "林晓 - 噜噜视频" {
		t.Errorf("fallback title composition mismatch, got %q", got)
	}
	if got := (Page{Role: Role{Name: "林晓"}}).DocTitle(); got != "林晓" {
		t.Errorf("no-site fallback mismatch, got %q", got)
	}
	if got := (Page{}).DocTitle(); got != "角色详情" {
		t.Errorf("empty role fallback mismatch, got %q", got)
	}
	if got := (Page{SiteName: "噜噜视频", Title: "显式标题", Role: Role{Name: "林晓"}}).DocTitle(); got != "显式标题" {
		t.Errorf("explicit Title must win, got %q", got)
	}
	if got := (Page{}).BarTitle(); got != "角色详情" {
		t.Errorf("empty BarTitle must default to 角色详情, got %q", got)
	}
	if got := (Page{PageTitle: "自定义"}).BarTitle(); got != "自定义" {
		t.Errorf("explicit PageTitle must win, got %q", got)
	}
}

func TestRoleTitleAndPoster(t *testing.T) {
	if got := (Role{Name: "林晓"}).Title(); got != "林晓" {
		t.Errorf("Title() = %q, want %q", got, "林晓")
	}
	if got := (Role{}).Title(); got != "角色详情" {
		t.Errorf("empty Title() = %q, want %q", got, "角色详情")
	}
	if got := (Role{Pic: "https://example.test/r/1.jpg"}).Poster(); got != "https://example.test/r/1.jpg" {
		t.Errorf("Poster() = %q", got)
	}
	if got := (Role{}).Poster(); got != "" {
		t.Errorf("empty Poster() = %q, want empty", got)
	}
}

func TestPageJSONContract(t *testing.T) {
	p := fullPage()

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"title":"林晓 - 噜噜视频"`,
		`"description":"合成描述"`,
		`"keywords":"角色,演员"`,
		`"canonical":"https://example.test/role/1"`,
		`"robots":"index,follow"`,
		`"lang":"zh-Hans"`,
		`"alternates":[{"lang":"zh-Hans","href":"/role/1"},{"lang":"zh-Hant","href":"/zh-Hant/role/1"}]`,
		`"page_title":"角色详情"`,
		`"role":{"id":1,"vod_id":9,"actor_id":7,"actor_name":"王五","name":"林晓","en":"lin-xiao","remarks":"主角","pic":"https://example.test/role/1.jpg","content":"本剧女主角，勇敢果断。"}`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n got: %s", want, b)
		}
	}
	// Vod is nil in fullPage, so it must be omitted from the JSON.
	if strings.Contains(string(b), `"vod"`) {
		t.Errorf("nil vod must be omitted from JSON:\n got: %s", b)
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

func TestPageJSONWithVod(t *testing.T) {
	p := Page{Role: Role{Name: "林晓"}, Vod: &Vod{ID: 9, Name: "长风渡", Pic: "https://example.test/vod/9.jpg"}}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(b), `"vod":{"id":9,"name":"长风渡","pic":"https://example.test/vod/9.jpg"}`) {
		t.Errorf("vod field missing from JSON:\n got: %s", b)
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.Vod == nil || back.Vod.ID != 9 || back.Vod.Name != "长风渡" || back.Vod.Pic != "https://example.test/vod/9.jpg" {
		t.Errorf("vod round-trip mismatch:\n got: %+v", back.Vod)
	}
}

func TestPageJSONOmittedWhenEmpty(t *testing.T) {
	p := Page{Role: Role{Name: "林晓"}}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got := string(b)
	for _, key := range []string{`"site_name"`, `"title"`, `"description"`, `"keywords"`, `"canonical"`, `"robots"`, `"lang"`, `"alternates"`, `"page_title"`, `"vod"`, `"vod_id"`, `"actor_id"`, `"actor_name"`, `"en"`, `"remarks"`, `"pic"`, `"content"`} {
		if strings.Contains(got, key) {
			t.Errorf("unset field %s must be omitted, got: %s", key, got)
		}
	}
	if !strings.Contains(got, `"name":"林晓"`) {
		t.Errorf("name must be present, got: %s", got)
	}
	if !strings.Contains(got, `"id":0`) {
		t.Errorf("role id must be present (non-omitempty), got: %s", got)
	}
}
