package website_detail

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

// TestRenderWebsiteDetailShell locks the kanju website detail document shell:
// the back bar "网址详情", the website name <h1>, the cover, remarks badge,
// class tags, area meta line, blurb and escaped content, with no <script>.
func TestRenderWebsiteDetailShell(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Website: Website{
			ID:      1,
			Name:    "示例站",
			Pic:     "/pic/site.jpg",
			Classes: []string{"影视", "导航"},
			Area:    "大陆",
			Remarks: "推荐",
			Blurb:   "网站简介",
			Content: "这是网站的正文。",
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">网址详情</span>`) {
		t.Errorf("back-bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-detail__title">示例站</h1>`) {
		t.Errorf("website name missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `<img src="/pic/site.jpg" alt="示例站"`) {
		t.Errorf("website cover missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__tag">推荐</span>`) {
		t.Errorf("remarks badge missing:\n%s", got)
	}
	for _, tag := range []string{"影视", "导航"} {
		if !strings.Contains(got, "<span>"+tag+"</span>") {
			t.Errorf("class tag %q missing:\n%s", tag, got)
		}
	}
	if !strings.Contains(got, `<p class="k-detail__sub">大陆</p>`) {
		t.Errorf("area meta line missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-detail__sub">网站简介</p>`) {
		t.Errorf("blurb sub-line missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-detail__content">这是网站的正文。</div>`) {
		t.Errorf("website content missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/website"`) {
		t.Errorf("no-JS back link to /website missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>示例站 - 看剧站</title>") {
		t.Errorf("document title missing:\n%s", got)
	}
}

// TestRenderWebsiteDetailMeta asserts the SEO head metas (referrer/theme-color/
// keywords/description/canonical/alternates/robots) are emitted once.
func TestRenderWebsiteDetailMeta(t *testing.T) {
	got := render(t, Page{
		SiteName:    "看剧站",
		Keywords:    "网址,导航",
		Description: "网址描述",
		Canonical:   "https://example.test/website/1.html",
		Robots:      "index,follow",
		Alternates:  []Alternate{{Lang: "en", Href: "/en/website/1.html"}},
		Website:     Website{Name: "示例站"},
	})

	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="网址,导航">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="网址描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/website/1.html">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/website/1.html">`) {
		t.Errorf("alternate link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
}

// TestRenderWebsiteDetailEscapes asserts the website name/blurb/content are
// contextually escaped and content markup is neutralized (v11 `|raw` is
// replaced by contextual escaping).
func TestRenderWebsiteDetailEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Website: Website{
			Name:    `站点 <b>危险</b> & "详情"`,
			Blurb:   "简介 <i>标签</i> & 更多",
			Content: `正文 <img src=x onerror=alert(1)> & 结尾`,
		},
	})

	const escapedName = "站点 &lt;b&gt;危险&lt;/b&gt; &amp; &#34;详情&#34;"
	if !strings.Contains(got, "<h1 class=\"k-detail__title\">"+escapedName+"</h1>") {
		t.Errorf("escaped website name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("website name markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-detail__sub">简介 &lt;i&gt;标签&lt;/i&gt; &amp; 更多</p>`) {
		t.Errorf("escaped blurb missing:\n%s", got)
	}
	if strings.Contains(got, "<img src=x") {
		t.Errorf("content markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, "正文 &lt;img src=x onerror=alert(1)&gt; &amp; 结尾") {
		t.Errorf("escaped content missing:\n%s", got)
	}
}

// TestRenderWebsiteDetailEmptyState asserts an empty website renders the
// placeholder poster and the "网址详情" fallback, with no tags/meta/blurb/
// content.
func TestRenderWebsiteDetailEmptyState(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, `<h1 class="k-detail__title">网址详情</h1>`) {
		t.Errorf("empty website must fall back to 网址详情 in <h1>:\n%s", got)
	}
	if !strings.Contains(got, `src="/theme/kanju/images/placeholder/poster-1.svg"`) {
		t.Errorf("placeholder poster missing:\n%s", got)
	}
	if strings.Contains(got, "k-lcard__tag") {
		t.Errorf("remarks tag must be absent when empty:\n%s", got)
	}
	if strings.Contains(got, "k-detail__tags") {
		t.Errorf("tags paragraph must be absent when empty:\n%s", got)
	}
	if strings.Contains(got, "k-detail__content") {
		t.Errorf("content block must be absent when empty:\n%s", got)
	}
}

// TestRenderWebsiteDetailErrorState asserts the in-band error state (role=alert)
// suppresses the detail body and escapes the message.
func TestRenderWebsiteDetailErrorState(t *testing.T) {
	got := render(t, Page{
		Website: Website{Name: "示例站"},
		Error:   `加载失败 <b>详情</b>`,
	})

	if !strings.Contains(got, `<div class="k-rail-error" role="alert">`) {
		t.Errorf("error alert missing:\n%s", got)
	}
	if !strings.Contains(got, `加载失败 &lt;b&gt;详情&lt;/b&gt;`) {
		t.Errorf("escaped error message missing:\n%s", got)
	}
	if strings.Contains(got, "k-detail") {
		t.Errorf("detail body must be suppressed in error state:\n%s", got)
	}
}

// TestWebsiteDetailHelpers locks the pure fallback logic (Title, Meta, Subtext,
// TagList cap, area "0" filtering).
func TestWebsiteDetailHelpers(t *testing.T) {
	if got := (Website{Name: "站点"}).Title(); got != "站点" {
		t.Errorf("Title() = %q, want 站点", got)
	}
	if got := (Website{}).Title(); got != "网址详情" {
		t.Errorf("empty Title() = %q, want 网址详情", got)
	}
	if got := (Website{Area: "大陆"}).Meta(); got != "大陆" {
		t.Errorf("Meta() = %q, want 大陆", got)
	}
	if got := (Website{Area: "0"}).Meta(); got != "" {
		t.Errorf("Meta() area=0 = %q, want empty", got)
	}
	if got := (Website{Blurb: "简介", Sub: "副标题"}).Subtext(); got != "简介" {
		t.Errorf("Subtext() = %q, want 简介", got)
	}
	if got := (Website{Sub: "副标题"}).Subtext(); got != "副标题" {
		t.Errorf("Subtext() fallback = %q, want 副标题", got)
	}

	tags := Website{Classes: []string{"a", "b", "c", "d", "e", "f", "g"}}.TagList()
	if len(tags) != 6 || tags[5] != "f" {
		t.Errorf("TagList() cap = %v, want 6 entries ending in f", tags)
	}
}

// TestWebsiteDetailPageJSONContract locks the wire shape: snake_case field
// names and a clean round-trip.
func TestWebsiteDetailPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:    "看剧站",
		Title:       "示例站 - 看剧站",
		Description: "网址描述",
		Keywords:    "网址,导航",
		Canonical:   "https://example.test/website/1.html",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/website/1.html"}, {Lang: "en", Href: "/en/website/1.html"}},
		Website: Website{
			ID:      1,
			Name:    "示例站",
			Pic:     "https://example.test/site.jpg",
			Classes: []string{"影视", "导航"},
			Area:    "大陆",
			Remarks: "推荐",
			Blurb:   "网站简介",
			Sub:     "副标题",
			Content: "网站正文",
		},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	for _, key := range []string{
		`"site_name"`, `"title"`, `"description"`, `"keywords"`, `"canonical"`,
		`"robots"`, `"lang"`, `"alternates"`, `"website"`, `"name"`, `"pic"`,
		`"classes"`, `"area"`, `"remarks"`, `"blurb"`, `"sub"`, `"content"`,
	} {
		if !strings.Contains(s, key) {
			t.Errorf("wire key %s missing from JSON:\n%s", key, s)
		}
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestWebsiteDetailPageJSONZeroShape asserts an empty model still carries the
// always-present website object (never omitted) so the wire shape is stable.
func TestWebsiteDetailPageJSONZeroShape(t *testing.T) {
	b, err := json.Marshal(Page{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"website":{"id":0}}`
	if string(b) != want {
		t.Errorf("zero marshal mismatch:\n got: %s\nwant: %s", b, want)
	}
}

// TestWebsiteDetailTemplateName locks the lookup name ("detail.html").
func TestWebsiteDetailTemplateName(t *testing.T) {
	if detailTmpl.Name() != "detail.html" {
		t.Errorf("template base name = %q, want %q", detailTmpl.Name(), "detail.html")
	}
	if detailTmpl.Lookup("detail.html") == nil {
		t.Errorf("Lookup(%q) is nil", "detail.html")
	}
}
