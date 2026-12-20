package topic_detail

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p DetailPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderDocumentShell locks the kanju topic detail document shell: a
// standalone HTML document with the active language, the mobile viewport meta
// and the k-page root.
func TestRenderDocumentShell(t *testing.T) {
	got := render(t, DetailPage{Lang: "zh-Hant", Topic: Topic{Name: "专题名"}})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hant">`) {
		t.Errorf("document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover">`) {
		t.Errorf("viewport meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page">`) {
		t.Errorf("k-page root missing:\n%s", got)
	}
}

// TestRenderNoJSFirstScreen asserts the first screen (back bar, topic name,
// blurb) is server-rendered and escaped, with no <script> dependency.
func TestRenderNoJSFirstScreen(t *testing.T) {
	const name = `合成 <专题> "名称" & 详情`
	got := render(t, DetailPage{Topic: Topic{Name: name, Blurb: "合集简介"}})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;专题&gt; &#34;名称&#34; &amp; 详情"
	if !strings.Contains(got, "<h1 class=\"k-detail__title\">"+escaped+"</h1>") {
		t.Errorf("escaped topic name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<专题>") {
		t.Errorf("raw topic name markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-detail__sub">合集简介</p>`) {
		t.Errorf("blurb sub-line missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">专题详情</span>`) {
		t.Errorf("back-bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/topic"`) {
		t.Errorf("server-side back link to /topic missing:\n%s", got)
	}
}

// TestRenderDocTitleFallback asserts the document title is "{name} -
// {site_name}" (v11 title block), and falls back to "专题详情 - {site_name}"
// when the topic name is empty.
func TestRenderDocTitleFallback(t *testing.T) {
	got := render(t, DetailPage{SiteName: "看剧站", Topic: Topic{Name: "专题名"}})
	if !strings.Contains(got, "<title>专题名 - 看剧站</title>") {
		t.Errorf("title fallback missing:\n%s", got)
	}

	empty := render(t, DetailPage{SiteName: "看剧站"})
	if !strings.Contains(empty, "<title>专题详情 - 看剧站</title>") {
		t.Errorf("empty-name title fallback missing:\n%s", empty)
	}
}

// TestRenderMeta asserts the SEO metadata (description, keywords, canonical,
// robots) is emitted exactly once and escaped.
func TestRenderMeta(t *testing.T) {
	got := render(t, DetailPage{
		Description: "合成描述",
		Keywords:    "合成,关键词",
		Canonical:   "https://example.test/topic/1.html",
		Robots:      "index,follow",
		Topic:       Topic{Name: "专题名"},
	})

	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="合成,关键词">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/topic/1.html">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
}

// TestRenderRemarksAndNoTags asserts the remarks tag renders but the class-tags
// paragraph never renders for the topic detail (v11 _generic/detail.twig reads
// `_it.classes`/`_it.class`, which the topic detail body never carries — its
// tags live under `tags`, so the paragraph is empty and omitted faithfully).
func TestRenderRemarksAndNoTags(t *testing.T) {
	got := render(t, DetailPage{Topic: Topic{Name: "专题名", Remarks: "热播"}})

	if !strings.Contains(got, `<span class="k-lcard__tag">热播</span>`) {
		t.Errorf("remarks tag missing:\n%s", got)
	}
	if strings.Contains(got, "k-detail__tags") {
		t.Errorf("class-tags paragraph must be absent for topic detail:\n%s", got)
	}
}

// TestRenderBlurbSubFallbackAndContentEscaped asserts the blurb falls back to
// sub, and blurb/content markup is escaped (v11 `|raw` on content is replaced
// by contextual escaping).
func TestRenderBlurbSubFallbackAndContentEscaped(t *testing.T) {
	got := render(t, DetailPage{
		Topic: Topic{
			Name:    "专题名",
			Blurb:   "简介 <b>标签</b> & 更多",
			Content: "正文 <img src=x onerror=alert(1)> & 内容",
		},
	})

	if strings.Contains(got, "<b>标签</b>") {
		t.Errorf("embedded blurb markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-detail__sub">简介 &lt;b&gt;标签&lt;/b&gt; &amp; 更多</p>`) {
		t.Errorf("escaped blurb missing:\n%s", got)
	}
	if strings.Contains(got, "<img src=x") {
		t.Errorf("embedded content markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "正文 &lt;img src=x onerror=alert(1)&gt; &amp; 内容") {
		t.Errorf("escaped content missing:\n%s", got)
	}

	// blurb|default(sub): when blurb is empty the sub renders in its place.
	sub := render(t, DetailPage{Topic: Topic{Name: "专题名", Sub: "副标题"}})
	if !strings.Contains(sub, `<p class="k-detail__sub">副标题</p>`) {
		t.Errorf("blurb->sub fallback missing:\n%s", sub)
	}
}

// TestRenderEmptyState asserts the server-rendered placeholders appear with no
// cover, no optional fields and no items, still without JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, DetailPage{Topic: Topic{Name: "专题名"}})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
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

// TestRenderItems asserts the "专题内容" section renders only when Items is
// non-empty, with per-mid resolved URLs and escaped text.
func TestRenderItems(t *testing.T) {
	got := render(t, DetailPage{
		Topic: Topic{Name: "专题名"},
		Items: []Item{
			{Mid: 1, ID: 10, Name: "影片 <一>", Pic: "/img/v.jpg"},
			{Mid: 2, ID: 20, Name: "文章二"},
			{Mid: 12, ID: 30, Name: "漫画三"},
			{ID: 40, Name: "默认影片"},
			{ID: 0, Name: "无id"},
			{Mid: 1, ID: 50, Name: "API 覆盖", URL: "/play/50-1-1.html"},
		},
	})

	if !strings.Contains(got, `<h2 class="k-sec__title">专题内容</h2>`) {
		t.Errorf("items section heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-lcard" href="/play/10/1/1.html">`) {
		t.Errorf("vod item url_play fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-lcard" href="/art/20.html">`) {
		t.Errorf("art item url_art fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-lcard" href="/manga/30.html">`) {
		t.Errorf("manga item url_manga fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-lcard" href="/play/40/1/1.html">`) {
		t.Errorf("default-mid item url_play fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-lcard" href="#">`) {
		t.Errorf("zero-id item '#' fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-lcard" href="/play/50-1-1.html">`) {
		t.Errorf("item explicit URL override missing:\n%s", got)
	}
	if strings.Contains(got, "<一>") {
		t.Errorf("item name markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, "影片 &lt;一&gt;") {
		t.Errorf("escaped item name missing:\n%s", got)
	}
	if !strings.Contains(got, `<img class="k-lcard__img" src="/img/v.jpg" alt="影片 &lt;一&gt;" loading="lazy" decoding="async">`) {
		t.Errorf("item poster img missing:\n%s", got)
	}

	empty := render(t, DetailPage{Topic: Topic{Name: "专题名"}})
	if strings.Contains(empty, "k-sec") || strings.Contains(empty, "专题内容") {
		t.Errorf("items section must be absent when Items is empty:\n%s", empty)
	}
}

// TestRenderItemPlaceholderPoster asserts an item without a poster renders the
// built-in placeholder asset.
func TestRenderItemPlaceholderPoster(t *testing.T) {
	got := render(t, DetailPage{
		Topic: Topic{Name: "专题名"},
		Items: []Item{{Mid: 1, ID: 10, Name: "无海报"}},
	})

	if !strings.Contains(got, `src="/theme/kanju/images/placeholder/poster-1.svg" alt="无海报"`) {
		t.Errorf("item placeholder poster missing:\n%s", got)
	}
}

// TestRenderLinkEscaping asserts URLs are context-escaped and unsafe schemes
// are neutralized by html/template (never emitted as executable javascript:).
func TestRenderLinkEscaping(t *testing.T) {
	got := render(t, DetailPage{
		Canonical: "https://example.test/?a=1&b=2",
		Topic:     Topic{Name: "专题名", Pic: "/img/a.png?x=1&y=2"},
		Items: []Item{
			{Mid: 1, ID: 1, Name: "作品", URL: "/play/1?x=1&y=2"},
			{Mid: 1, ID: 2, Name: "危险", URL: "javascript:alert(1)"},
		},
	})

	if !strings.Contains(got, `href="https://example.test/?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `src="/img/a.png?x=1&amp;y=2"`) {
		t.Errorf("ampersand in image src not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestItemCardHref locks the mid → url mapping exactly like the v11
// detail_extra block (_mid == 2 → url_art, == 12 → url_manga, else url_play).
func TestItemCardHref(t *testing.T) {
	cases := []struct {
		name string
		it   Item
		want string
	}{
		{"vod", Item{Mid: 1, ID: 7}, "/play/7/1/1.html"},
		{"art", Item{Mid: 2, ID: 7}, "/art/7.html"},
		{"manga", Item{Mid: 12, ID: 7}, "/manga/7.html"},
		{"default-mid", Item{ID: 7}, "/play/7/1/1.html"},
		{"url-override", Item{Mid: 2, ID: 7, URL: "/x.html"}, "/x.html"},
		{"zero-id", Item{Mid: 1}, "#"},
	}
	for _, c := range cases {
		if got := c.it.CardHref(); got != c.want {
			t.Errorf("%s CardHref() = %q, want %q", c.name, got, c.want)
		}
	}
}

// TestDetailPageJSONContract locks the wire shape the internal page API must
// produce for the kanju topic detail page: snake_case field names and a clean
// round-trip.
func TestDetailPageJSONContract(t *testing.T) {
	p := DetailPage{
		Description: "简介",
		Keywords:    "关键词",
		Canonical:   "https://example.test/topic/1.html",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		SiteName:    "看剧站",
		Topic: Topic{
			ID:       1,
			Name:     "专题名",
			Sub:      "副标题",
			Pic:      "https://example.test/p.jpg",
			PicThumb: "https://example.test/pt.jpg",
			Remarks:  "热播",
			Blurb:    "简介",
			Content:  "正文",
		},
		Items: []Item{
			{Mid: 1, ID: 2, Name: "影片", En: "movie", Pic: "https://example.test/v.jpg", Hits: 100, UpdatedAt: "2026-12-20", URL: "/play/2/1/1.html"},
		},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	for _, key := range []string{
		`"description"`, `"keywords"`, `"canonical"`, `"robots"`, `"lang"`,
		`"site_name"`, `"topic"`, `"name"`, `"sub"`, `"pic"`, `"pic_thumb"`,
		`"remarks"`, `"blurb"`, `"content"`, `"items"`, `"mid"`, `"id"`, `"en"`,
		`"hits"`, `"updated_at"`, `"url"`,
	} {
		if !strings.Contains(s, key) {
			t.Errorf("wire key %s missing from JSON:\n%s", key, s)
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

// TestDetailPageJSONZeroShape asserts an empty model still carries the
// always-present topic object (never omitted) so the wire shape is stable.
func TestDetailPageJSONZeroShape(t *testing.T) {
	b, err := json.Marshal(DetailPage{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	// Topic is a value struct (never omitted), so a zero DetailPage still
	// carries the (empty) topic object; strings and slices with omitempty are
	// dropped.
	want := `{"topic":{"name":""}}`
	if string(b) != want {
		t.Errorf("zero marshal mismatch:\n got: %s\nwant: %s", b, want)
	}
}

// TestDetailPageTemplateName locks the lookup name: ParseFS names the template
// by its base name ("detail.html"), the exact value the internal page API must
// return in page.Model.Template once the render embed glob includes
// templates/kanju/html-topic-detail-twig/*.html.
func TestDetailPageTemplateName(t *testing.T) {
	if detailTmpl.Name() != "detail.html" {
		t.Errorf("template base name = %q, want %q", detailTmpl.Name(), "detail.html")
	}
	if detailTmpl.Lookup("detail.html") == nil {
		t.Errorf("Lookup(%q) is nil", "detail.html")
	}
}
