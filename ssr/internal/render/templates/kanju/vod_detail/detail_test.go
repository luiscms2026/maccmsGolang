package vod_detail

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

func render(t *testing.T, p DetailPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderDetailDocumentShell locks the kanju vod detail document shell: a
// standalone HTML document with the active language, the mobile viewport meta
// and the k-vod-detail body class.
func TestRenderDetailDocumentShell(t *testing.T) {
	got := render(t, DetailPage{Lang: "zh-Hant", Vod: Vod{Name: "剧名"}})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hant">`) {
		t.Errorf("document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover">`) {
		t.Errorf("viewport meta missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-vod-detail"`) {
		t.Errorf("k-vod-detail body class missing:\n%s", got)
	}
}

// TestRenderDetailNoJSFirstScreen asserts the first screen (title, video name,
// subtitle) is server-rendered and escaped, with no <script> dependency.
func TestRenderDetailNoJSFirstScreen(t *testing.T) {
	const name = `合成 <影片> "标题" & 详情`
	got := render(t, DetailPage{
		Title: name,
		Vod:   Vod{Name: name, Year: "2026", Area: "大陆"},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;影片&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-watch__title\">"+escaped+"</h1>") {
		t.Errorf("escaped video name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<影片>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-watch__sub">2026 · 大陆</p>`) {
		t.Errorf("subtitle missing:\n%s", got)
	}
}

// TestRenderDetailDocTitleFallback asserts the document title falls back to
// "{name} - {site_name}" when Title is empty (v11 title block).
func TestRenderDetailDocTitleFallback(t *testing.T) {
	got := render(t, DetailPage{SiteName: "看剧站", Vod: Vod{Name: "剧名"}})

	if !strings.Contains(got, "<title>剧名 - 看剧站</title>") {
		t.Errorf("title fallback missing:\n%s", got)
	}
}

// TestRenderDetailMeta asserts the SEO metadata (description, canonical,
// robots) is emitted exactly once and escaped.
func TestRenderDetailMeta(t *testing.T) {
	got := render(t, DetailPage{
		Title:       "剧名",
		Description: "合成描述",
		Keywords:    "剧情,悬疑",
		Canonical:   "https://example.test/vod/1.html",
		Robots:      "index,follow",
		Alternates:  []Alternate{{Lang: "en", Href: "/en/vod/1.html"}},
		Vod:         Vod{Name: "剧名"},
	})

	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="剧情,悬疑">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/vod/1.html">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/vod/1.html">`) {
		t.Errorf("alternate link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
}

// TestRenderDetailEpisodes asserts the episode grid renders each episode as a
// play link, marks the first episode aria-current, and applies the --more
// modifier from the 7th entry (v11 loop.index > 5).
func TestRenderDetailEpisodes(t *testing.T) {
	var eps []Episode
	for n := int64(1); n <= 8; n++ {
		eps = append(eps, Episode{NID: n, URL: "/play/1-1-" + strings.TrimSpace(string(rune('0'+n))) + ".html"})
	}
	got := render(t, DetailPage{Title: "剧名", Vod: Vod{Name: "剧名"}, Episodes: eps})

	if !strings.Contains(got, `<a href="/play/1-1-1.html" class="k-eps__item" aria-current="page">1</a>`) {
		t.Errorf("first episode link/aria-current missing:\n%s", got)
	}
	if !strings.Contains(got, `>2</a>`) {
		t.Errorf("second episode nid missing:\n%s", got)
	}
	// 7th episode (index 6) must carry the --more modifier.
	if !strings.Contains(got, `class="k-eps__item k-eps__item--more"`) {
		t.Errorf("--more episode modifier missing:\n%s", got)
	}
	if !strings.Contains(got, `>8</a>`) {
		t.Errorf("eighth episode nid missing:\n%s", got)
	}
	// The grid renders only the first 15; with 8 episodes the 8th must be last.
	if strings.Contains(got, `>9</a>`) {
		t.Errorf("unexpected episode rendered:\n%s", got)
	}
	if !strings.Contains(got, "当前：共 8 集") {
		t.Errorf("episode total missing:\n%s", got)
	}
}

// TestRenderDetailEpisodeCap locks the v11 `slice(0, 15)` grid: only the first
// 15 episodes render while the "共 N 集" count keeps the full total.
func TestRenderDetailEpisodeCap(t *testing.T) {
	var eps []Episode
	for n := int64(1); n <= 20; n++ {
		eps = append(eps, Episode{NID: n, URL: "/play/1-1-" + strconv.FormatInt(n, 10) + ".html"})
	}
	got := render(t, DetailPage{Title: "剧名", Vod: Vod{Name: "剧名"}, Episodes: eps})

	if !strings.Contains(got, ">15</a>") {
		t.Errorf("15th episode missing:\n%s", got)
	}
	if strings.Contains(got, ">16</a>") {
		t.Errorf("16th episode must not render in the collapsed grid:\n%s", got)
	}
	if !strings.Contains(got, "当前：共 20 集") {
		t.Errorf("full episode total missing:\n%s", got)
	}
}

// TestRenderDetailBlurbEscapes asserts director/actor/synopsis are escaped and
// the comma-separated actor list is normalized to " / ".
func TestRenderDetailBlurbEscapes(t *testing.T) {
	got := render(t, DetailPage{
		Vod: Vod{
			Name:     "剧名",
			Director: "导演 <A> & B",
			Actor:    "演员A,演员B",
			Content:  "剧情 <b>简介</b> & 更多",
			Tags:     []string{"悬疑", "剧情"},
		},
	})

	if strings.Contains(got, "<b>简介</b>") {
		t.Errorf("embedded synopsis markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "导演：导演 &lt;A&gt; &amp; B") {
		t.Errorf("escaped director missing:\n%s", got)
	}
	if !strings.Contains(got, "主演：演员A / 演员B") {
		t.Errorf("actor list not normalized to \" / \":\n%s", got)
	}
	if !strings.Contains(got, "简介：剧情 &lt;b&gt;简介&lt;/b&gt; &amp; 更多") {
		t.Errorf("escaped synopsis missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-info__tag">悬疑</span>`) {
		t.Errorf("tag not rendered:\n%s", got)
	}
}

// TestRenderDetailDiscoverLinks asserts the "继续发现" links (similar/actor/
// director/genre) are rendered with resolved URLs, and the placeholders
// (相关导演 / /vod genre fallback) appear when they are absent.
func TestRenderDetailDiscoverLinks(t *testing.T) {
	got := render(t, DetailPage{
		Vod: Vod{Name: "剧名"},
		Discover: Discover{
			SimilarURL: "/ai-chat?wd=剧名",
			Actors:     []page.Item{{Title: "演员A", URL: "/actor/1.html"}},
			Director:   page.Item{Title: "导演A", URL: "/search?director=导演A"},
			GenreURL:   "/type/drama.html",
		},
	})

	// html/template percent-encodes the raw query value (v11 url_encode parity).
	if !strings.Contains(got, `<a href="/ai-chat?wd=%e5%89%a7%e5%90%8d" data-k-ai-discover="similar">找类似这部</a>`) {
		t.Errorf("similar discover link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/actor/1.html">演员A作品</a>`) {
		t.Errorf("actor discover link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/search?director=%e5%af%bc%e6%bc%94A">导演A作品</a>`) {
		t.Errorf("director discover link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/type/drama.html">同类题材</a>`) {
		t.Errorf("genre discover link missing:\n%s", got)
	}

	empty := render(t, DetailPage{Vod: Vod{Name: "剧名"}})
	if !strings.Contains(empty, `<span class="k-discover__plain">相关导演</span>`) {
		t.Errorf("director placeholder missing when absent:\n%s", empty)
	}
	if !strings.Contains(empty, `<a href="/vod">同类题材</a>`) {
		t.Errorf("genre /vod fallback missing:\n%s", empty)
	}
	if strings.Contains(empty, "找类似这部") {
		t.Errorf("similar link must be absent when disabled:\n%s", empty)
	}
}

// TestRenderDetailEmptyState asserts the server-rendered placeholders appear
// with no episodes and no synopsis, still without JavaScript.
func TestRenderDetailEmptyState(t *testing.T) {
	got := render(t, DetailPage{Vod: Vod{Name: "剧名"}})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-empty">暂无内容</p>`) {
		t.Errorf("empty episode placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, "暂无简介") {
		t.Errorf("empty synopsis placeholder missing:\n%s", got)
	}
}

// TestRenderDetailErrorState asserts the 错误态 (missing-video error state):
// when the video name is absent the document title and watch header fall back
// to "视频详情", and the blurb/info headings to "详情" (v11 detail.twig
// `_v.name|default('视频详情')` + vod_aside_info.twig `watch_detail`), still
// server-rendered without JavaScript and with the empty-content placeholders.
func TestRenderDetailErrorState(t *testing.T) {
	got := render(t, DetailPage{SiteName: "看剧站"})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("error first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, "<title>视频详情 - 看剧站</title>") {
		t.Errorf("error document title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-watch__title">视频详情</h1>`) {
		t.Errorf("error watch header fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="k-blurb__title">详情</h2>`) {
		t.Errorf("error blurb title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="k-info__name">详情</h2>`) {
		t.Errorf("error info name fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-empty">暂无内容</p>`) {
		t.Errorf("empty episode placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, "暂无简介") {
		t.Errorf("empty synopsis placeholder missing:\n%s", got)
	}
}

// TestRenderDetailErrorStateNoSiteName locks the bare 错误态 title when the
// site name is also absent ("视频详情" alone, no dangling separator).
func TestRenderDetailErrorStateNoSiteName(t *testing.T) {
	got := render(t, DetailPage{})

	if !strings.Contains(got, "<title>视频详情</title>") {
		t.Errorf("bare error document title fallback missing:\n%s", got)
	}
	if strings.Contains(got, "<title> - ") || strings.Contains(got, "<title>- ") {
		t.Errorf("dangling separator in error title:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-watch__title">视频详情</h1>`) {
		t.Errorf("bare error watch header fallback missing:\n%s", got)
	}
}

// TestRenderDetailLinkEscaping asserts URLs are context-escaped and unsafe
// schemes are neutralized by html/template (never emitted as executable
// javascript:).
func TestRenderDetailLinkEscaping(t *testing.T) {
	got := render(t, DetailPage{
		Canonical: "https://example.test/?a=1&b=2",
		Vod:       Vod{Name: "剧名"},
		Episodes: []Episode{
			{NID: 1, URL: "/play/1?x=1&y=2"},
			{NID: 2, URL: "javascript:alert(1)"},
		},
	})

	if !strings.Contains(got, `href="https://example.test/?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in episode href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestDetailPageJSONContract locks the wire shape the internal page API must
// produce for the kanju vod detail page: snake_case field names and a clean
// round-trip.
func TestDetailPageJSONContract(t *testing.T) {
	p := DetailPage{
		Title:       "剧名 - 看剧站",
		Description: "简介",
		Canonical:   "https://example.test/vod/1.html",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		SiteName:    "看剧站",
		Vod: Vod{
			ID:       1,
			Name:     "剧名",
			Year:     "2026",
			Area:     "大陆",
			Director: "导演A",
			Actor:    "演员A,演员B",
			Content:  "剧情简介",
			Hits:     "100",
			Pic:      "https://example.test/p.jpg",
			Lang:     "国语",
			Tags:     []string{"悬疑", "剧情"},
		},
		Type:     Type{En: "drama", TypeName: "剧情"},
		Episodes: []Episode{{NID: 1, URL: "/play/1-1-1.html"}, {NID: 2, URL: "/play/1-1-2.html"}},
		Discover: Discover{
			SimilarURL: "/ai-chat?wd=剧名",
			Actors:     []page.Item{{Title: "演员A", URL: "/actor/1.html"}},
			Director:   page.Item{Title: "导演A", URL: "/search?director=导演A"},
			GenreURL:   "/type/drama.html",
		},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	for _, key := range []string{
		`"title"`, `"description"`, `"canonical"`, `"robots"`, `"lang"`, `"site_name"`,
		`"vod"`, `"name"`, `"year"`, `"area"`, `"director"`, `"actor"`, `"content"`,
		`"hits"`, `"pic"`, `"tags"`, `"type"`, `"type_name"`, `"episodes"`, `"nid"`,
		`"discover"`, `"similar_url"`, `"actors"`, `"genre_url"`,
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

// TestDetailPageJSONZeroShape asserts an empty model still carries the always-
// present vod/type/discover objects (never omitted) so the wire shape is stable.
func TestDetailPageJSONZeroShape(t *testing.T) {
	b, err := json.Marshal(DetailPage{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	// Director is a value struct (page.Item), so a zero Discover still carries
	// the (empty) director object; strings and slices with omitempty are dropped.
	want := `{"vod":{"name":""},"type":{},"discover":{"director":{"title":""}}}`
	if string(b) != want {
		t.Errorf("zero marshal mismatch:\n got: %s\nwant: %s", b, want)
	}
}

// TestDetailPageTemplateName locks the lookup name: ParseFS names the template
// by its base name ("detail.html"), the exact value the internal page API must
// return in page.Model.Template once the render embed glob includes
// templates/kanju/vod_detail/*.html.
func TestDetailPageTemplateName(t *testing.T) {
	if detailTmpl.Name() != "detail.html" {
		t.Errorf("template base name = %q, want %q", detailTmpl.Name(), "detail.html")
	}
	if detailTmpl.Lookup("detail.html") == nil {
		t.Errorf("Lookup(%q) is nil", "detail.html")
	}
}
