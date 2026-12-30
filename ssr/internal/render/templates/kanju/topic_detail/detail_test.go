package topic_detail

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

// TestRenderTopicDetailShell locks the kanju topic detail document shell: the
// back bar "专题详情", the topic name <h1>, the cover, the blurb and the
// escaped content, with no <script> dependency.
func TestRenderTopicDetailShell(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Topic: Topic{
			ID:      1,
			Name:    "专题名",
			Pic:     "/pic/topic.jpg",
			Remarks: "精选",
			Blurb:   "专题简介",
			Content: "这是专题的正文。",
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">专题详情</span>`) {
		t.Errorf("back-bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-detail__title">专题名</h1>`) {
		t.Errorf("topic name missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `<img src="/pic/topic.jpg" alt="专题名"`) {
		t.Errorf("topic cover missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__tag">精选</span>`) {
		t.Errorf("remarks badge missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-detail__sub">专题简介</p>`) {
		t.Errorf("blurb sub-line missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-detail__content">这是专题的正文。</div>`) {
		t.Errorf("topic content missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/topic"`) {
		t.Errorf("no-JS back link to /topic missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>专题名 - 看剧站</title>") {
		t.Errorf("document title missing:\n%s", got)
	}
}

// TestRenderTopicDetailMeta asserts the SEO head metas (referrer/theme-color/
// keywords/description/canonical/alternates/robots) are emitted once.
func TestRenderTopicDetailMeta(t *testing.T) {
	got := render(t, Page{
		SiteName:    "看剧站",
		Keywords:    "专题,合集",
		Description: "专题描述",
		Canonical:   "https://example.test/topic/1.html",
		Robots:      "index,follow",
		Alternates:  []Alternate{{Lang: "en", Href: "/en/topic/1.html"}},
		Topic:       Topic{Name: "专题名"},
	})

	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="专题,合集">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="专题描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/topic/1.html">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/topic/1.html">`) {
		t.Errorf("alternate link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
}

// TestRenderTopicDetailEscapes asserts the topic name/blurb/content are
// contextually escaped and content markup is neutralized (v11 `|raw` is
// replaced by contextual escaping).
func TestRenderTopicDetailEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Topic: Topic{
			Name:    `专题 <b>危险</b> & "详情"`,
			Blurb:   "简介 <i>标签</i> & 更多",
			Content: `正文 <img src=x onerror=alert(1)> & 结尾`,
		},
	})

	const escapedName = "专题 &lt;b&gt;危险&lt;/b&gt; &amp; &#34;详情&#34;"
	if !strings.Contains(got, "<h1 class=\"k-detail__title\">"+escapedName+"</h1>") {
		t.Errorf("escaped topic name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("topic name markup not escaped:\n%s", got)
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

// TestRenderTopicDetailEmptyState asserts an empty topic renders the
// placeholder poster and the "专题详情" fallback, with no blurb/content/items.
func TestRenderTopicDetailEmptyState(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, `<h1 class="k-detail__title">专题详情</h1>`) {
		t.Errorf("empty topic must fall back to 专题详情 in <h1>:\n%s", got)
	}
	if !strings.Contains(got, `src="/theme/kanju/images/placeholder/poster-1.svg"`) {
		t.Errorf("placeholder poster missing:\n%s", got)
	}
	if strings.Contains(got, "k-lcard__tag") {
		t.Errorf("remarks tag must be absent when empty:\n%s", got)
	}
	if strings.Contains(got, "k-detail__content") {
		t.Errorf("content block must be absent when empty:\n%s", got)
	}
	if strings.Contains(got, "k-sec") {
		t.Errorf("items section must be absent when Items is empty:\n%s", got)
	}
}

// TestRenderTopicDetailItems asserts the "专题内容" section renders related
// content cards with the mid-based URL fallback (vod→play, art→/art/{id}.html,
// manga→/manga/{id}.html) and escaped text.
func TestRenderTopicDetailItems(t *testing.T) {
	got := render(t, Page{
		Topic: Topic{Name: "专题名"},
		Items: []Item{
			{Mid: 1, ID: 5, Name: "影片 <一>"},
			{Mid: 2, ID: 7, Name: "文章 & 续"},
			{Mid: 12, ID: 9, Name: "漫画"},
			{ID: 11, Name: "默认影片", Href: "/play/11/1/1.html"},
		},
	})

	if !strings.Contains(got, `<h2 class="k-sec__title">专题内容</h2>`) {
		t.Errorf("items section heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-lcard" href="/play/5/1/1.html">`) {
		t.Errorf("vod item url_play fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-lcard" href="/art/7.html">`) {
		t.Errorf("art item url_art fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-lcard" href="/manga/9.html">`) {
		t.Errorf("manga item url_manga fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-lcard" href="/play/11/1/1.html">`) {
		t.Errorf("item explicit href missing:\n%s", got)
	}
	if strings.Contains(got, "<一>") {
		t.Errorf("item name markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, "影片 &lt;一&gt;") {
		t.Errorf("escaped item name missing:\n%s", got)
	}
	if !strings.Contains(got, "文章 &amp; 续") {
		t.Errorf("item name ampersand not escaped:\n%s", got)
	}

	empty := render(t, Page{Topic: Topic{Name: "专题名"}})
	if strings.Contains(empty, "k-sec") || strings.Contains(empty, "专题内容") {
		t.Errorf("items section must be absent when Items is empty:\n%s", empty)
	}
}

// TestRenderTopicDetailErrorState asserts the in-band error state (role=alert)
// suppresses the detail body and escapes the message.
func TestRenderTopicDetailErrorState(t *testing.T) {
	got := render(t, Page{
		Topic: Topic{Name: "专题名"},
		Error: `加载失败 <b>详情</b>`,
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

// TestTopicDetailItemHrefLocks the mid-based URL fallback.
func TestTopicDetailItemHrefLocks(t *testing.T) {
	if got := (Item{Mid: 1, ID: 5}).CardHref(); got != "/play/5/1/1.html" {
		t.Errorf("vod CardHref = %q, want /play/5/1/1.html", got)
	}
	if got := (Item{Mid: 2, ID: 7}).CardHref(); got != "/art/7.html" {
		t.Errorf("art CardHref = %q, want /art/7.html", got)
	}
	if got := (Item{Mid: 12, ID: 9}).CardHref(); got != "/manga/9.html" {
		t.Errorf("manga CardHref = %q, want /manga/9.html", got)
	}
	if got := (Item{Mid: 0, ID: 3}).CardHref(); got != "/play/3/1/1.html" {
		t.Errorf("zero-mid CardHref = %q, want /play/3/1/1.html", got)
	}
	if got := (Item{ID: 5, Href: "/custom"}).CardHref(); got != "/custom" {
		t.Errorf("Href override = %q, want /custom", got)
	}
	if got := (Item{}).CardHref(); got != "#" {
		t.Errorf("empty CardHref = %q, want #", got)
	}
}

// TestTopicDetailPageJSONContract locks the wire shape: snake_case field names
// and a clean round-trip.
func TestTopicDetailPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:    "看剧站",
		Title:       "专题名 - 看剧站",
		Description: "专题描述",
		Keywords:    "专题,合集",
		Canonical:   "https://example.test/topic/1.html",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/topic/1.html"}, {Lang: "en", Href: "/en/topic/1.html"}},
		Topic: Topic{
			ID:       1,
			Name:     "专题名",
			Sub:      "副标题",
			Pic:      "https://example.test/topic.jpg",
			PicThumb: "https://example.test/topic-t.jpg",
			Remarks:  "精选",
			Blurb:    "专题简介",
			Content:  "专题正文",
		},
		Items: []Item{{Mid: 1, ID: 5, Name: "影片", Pic: "/p/5.jpg", Hits: 10, UpdatedAt: "2026-12-22"}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	for _, key := range []string{
		`"site_name"`, `"title"`, `"description"`, `"keywords"`, `"canonical"`,
		`"robots"`, `"lang"`, `"alternates"`, `"topic"`, `"name"`, `"sub"`,
		`"pic"`, `"pic_thumb"`, `"remarks"`, `"blurb"`, `"content"`, `"items"`,
		`"mid"`, `"id"`, `"hits"`, `"updated_at"`,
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

// TestTopicDetailPageJSONZeroShape asserts an empty model still carries the
// always-present topic object (never omitted) so the wire shape is stable.
func TestTopicDetailPageJSONZeroShape(t *testing.T) {
	b, err := json.Marshal(Page{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"topic":{"id":0}}`
	if string(b) != want {
		t.Errorf("zero marshal mismatch:\n got: %s\nwant: %s", b, want)
	}
}

// TestTopicDetailTemplateName locks the lookup name ("detail.html").
func TestTopicDetailTemplateName(t *testing.T) {
	if detailTmpl.Name() != "detail.html" {
		t.Errorf("template base name = %q, want %q", detailTmpl.Name(), "detail.html")
	}
	if detailTmpl.Lookup("detail.html") == nil {
		t.Errorf("Lookup(%q) is nil", "detail.html")
	}
}
