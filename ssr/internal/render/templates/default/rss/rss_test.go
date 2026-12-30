package rssfeed

import (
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

func samplePage() Page {
	return Page{
		Variant:     "index",
		Name:        "示例站",
		Description: "站点描述",
		Base:        "https://example.test",
		PubDate:     "2026-12-21 12:00:00",
		Items: []Item{
			{Kind: "vod", Name: "影片A", Remarks: "已完结", Content: "<p>剧情简介</p>", UpdatedAt: "2026-12-20", URL: "https://example.test/vod/1.html", PlayURL: "https://example.test/play/1/1/1.html", Pic: "https://example.test/pic/1.jpg", TypeName: "动作", Hits: 100},
			{Kind: "art", Name: "文章B", Content: "文章简介", UpdatedAt: "2026-12-19", URL: "https://example.test/art/2.html", Pic: "https://example.test/pic/2.jpg"},
		},
	}
}

// TestRenderIndexFeed locks the RSS 2.0 index variant: the XML declaration, the
// <rss> root with the atom namespace, the channel block and one <item> per entry.
func TestRenderIndexFeed(t *testing.T) {
	got := render(t, samplePage())

	if !strings.HasPrefix(got, `<?xml version="1.0" encoding="UTF-8" ?>`) {
		t.Errorf("XML declaration missing:\n%s", got)
	}
	if !strings.Contains(got, `<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom">`) {
		t.Errorf("rss root with atom namespace missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>示例站</title>") {
		t.Errorf("channel title missing:\n%s", got)
	}
	if !strings.Contains(got, "<language>zh-cn</language>") {
		t.Errorf("channel language missing:\n%s", got)
	}
	if !strings.Contains(got, "<generator>Rss Powered By example.test</generator>") {
		t.Errorf("channel generator missing:\n%s", got)
	}
	if !strings.Contains(got, "<description>站点描述</description>") {
		t.Errorf("channel description missing:\n%s", got)
	}
	if !strings.Contains(got, "<link>https://example.test</link>") {
		t.Errorf("channel link missing:\n%s", got)
	}
	if !strings.Contains(got, "<item>") || !strings.Contains(got, "<title>影片A 已完结</title>") {
		t.Errorf("vod item missing:\n%s", got)
	}
	if !strings.Contains(got, "<guid>https://example.test/vod/1.html</guid>") {
		t.Errorf("item guid missing:\n%s", got)
	}
	if !strings.Contains(got, "<description>剧情简介</description>") {
		t.Errorf("item description (tags stripped) missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>文章B</title>") {
		t.Errorf("art item missing:\n%s", got)
	}
}

// TestRenderGoogleFeed locks the google sitemap variant: urlset with image and
// video namespaces, image:image for every item, and video:video only for vod.
func TestRenderGoogleFeed(t *testing.T) {
	got := render(t, Page{
		Variant: "google",
		Items: []Item{
			{Kind: "vod", Name: "影片A", Content: "剧情", URL: "https://example.test/vod/1.html", PlayURL: "https://example.test/play/1/1/1.html", Pic: "https://example.test/pic/1.jpg", TypeName: "动作", Hits: 100},
			{Kind: "art", Name: "文章B", URL: "https://example.test/art/2.html", Pic: "https://example.test/pic/2.jpg"},
		},
	})

	if !strings.Contains(got, `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9" xmlns:image="http://www.google.com/schemas/sitemap-image/1.1" xmlns:video="http://www.google.com/schemas/sitemap-video/1.1">`) {
		t.Errorf("google urlset namespaces missing:\n%s", got)
	}
	if !strings.Contains(got, "<loc>https://example.test/vod/1.html</loc>") {
		t.Errorf("google loc missing:\n%s", got)
	}
	if !strings.Contains(got, "<image:image><image:loc>https://example.test/pic/1.jpg</image:loc></image:image>") {
		t.Errorf("google image:image missing:\n%s", got)
	}
	if !strings.Contains(got, "<video:video>") || !strings.Contains(got, "<video:title>影片A</video:title>") {
		t.Errorf("google video:video missing:\n%s", got)
	}
	if !strings.Contains(got, "<video:content_loc>https://example.test/play/1/1/1.html</video:content_loc>") {
		t.Errorf("google video:content_loc missing:\n%s", got)
	}
	if !strings.Contains(got, "<video:category>动作</video:category>") || !strings.Contains(got, "<video:view_count>100</video:view_count>") {
		t.Errorf("google video category/view_count missing:\n%s", got)
	}
	// art item must not emit the video:video block.
	if strings.Count(got, "<video:video>") != 1 {
		t.Errorf("video:video must appear only for vod items:\n%s", got)
	}
}

// TestRenderSitemapFeed locks the plain urlset variant (baidu/so/sogou/bing/sm).
func TestRenderSitemapFeed(t *testing.T) {
	got := render(t, Page{
		Variant: "baidu",
		Items:   []Item{{Name: "影片A", URL: "https://example.test/vod/1.html", UpdatedAt: "2026-12-20"}},
	})

	if !strings.Contains(got, "<urlset>") || !strings.Contains(got, "</urlset>") {
		t.Errorf("urlset root missing:\n%s", got)
	}
	if !strings.Contains(got, "<loc>https://example.test/vod/1.html</loc>") {
		t.Errorf("loc missing:\n%s", got)
	}
	if !strings.Contains(got, "<lastmod>2026-12-20</lastmod>") {
		t.Errorf("lastmod missing:\n%s", got)
	}
	if !strings.Contains(got, "<changefreq>always</changefreq>") || !strings.Contains(got, "<priority>1.0</priority>") {
		t.Errorf("changefreq/priority missing:\n%s", got)
	}
	if strings.Contains(got, "xmlns:") {
		t.Errorf("plain urlset must not carry namespaces:\n%s", got)
	}
}

// TestRenderEscaping locks the XML entity escaping and tag stripping.
func TestRenderEscaping(t *testing.T) {
	got := render(t, Page{
		Variant: "index",
		Name:    "A & B < C",
		Items:   []Item{{Kind: "vod", Name: "X & Y", Remarks: "<bad>", Content: "<script>alert(1)</script>", URL: "https://e.test/vod/1.html"}},
	})

	if strings.Contains(got, "<script>") || strings.Contains(got, "<bad>") {
		t.Errorf("markup not stripped/escaped:\n%s", got)
	}
	if !strings.Contains(got, "A &amp; B &lt; C") {
		t.Errorf("channel title not XML-escaped:\n%s", got)
	}
	if !strings.Contains(got, "X &amp; Y") {
		t.Errorf("item title not XML-escaped:\n%s", got)
	}
	if !strings.Contains(got, "alert(1)") {
		t.Errorf("item description must strip script tags but keep text:\n%s", got)
	}
}

// TestGenerator locks the generator host derivation.
func TestGenerator(t *testing.T) {
	if got := (Page{Base: "https://example.test/cms"}).Generator(); got != "Rss Powered By example.test" {
		t.Errorf("Generator = %q", got)
	}
	if got := (Page{Base: ""}).Generator(); got != "Rss Powered By " {
		t.Errorf("empty Generator = %q", got)
	}
}

// TestItemTitle locks the index title composition.
func TestItemTitle(t *testing.T) {
	if got := (Item{Name: "影片", Remarks: "已完结"}).ItemTitle(); got != "影片 已完结" {
		t.Errorf("ItemTitle = %q", got)
	}
	if got := (Item{Name: "影片"}).ItemTitle(); got != "影片" {
		t.Errorf("ItemTitle without remarks = %q", got)
	}
}

// TestXMLControlCharsStripped locks the removal of XML 1.0-invalid code points.
func TestXMLControlCharsStripped(t *testing.T) {
	got := render(t, Page{
		Variant: "index",
		Name:    "标题\x00坏",
	})
	if strings.Contains(got, "\x00") {
		t.Errorf("NUL control char not stripped:\n%q", got)
	}
	if !strings.Contains(got, "标题坏") {
		t.Errorf("valid text not preserved:\n%s", got)
	}
}
