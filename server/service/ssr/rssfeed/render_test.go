package rssfeed

import (
	"context"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
)

// TestBaiduVariantIsPlainUrlset asserts the non-google, non-index variants
// emit loc/lastmod/changefreq/priority and no image/video namespace.
func TestBaiduVariantIsPlainUrlset(t *testing.T) {
	svc := testSvc(t, Config{
		Domains: trustedDomains(),
		Feeder:  &fakeFeeder{rows: map[urlrule.Kind][]FeedRow{urlrule.KindVod: {vodRow()}}},
	})
	xml, err := svc.Feed(context.Background(), "baidu", "", nil, "main.example")
	if err != nil {
		t.Fatalf("Feed(baidu) error = %v", err)
	}
	if !strings.HasPrefix(xml, `<?xml version="1.0" encoding="UTF-8"?>`+"\n<urlset>") {
		t.Fatalf("baidu root not a bare urlset: %q", xml[:min(120, len(xml))])
	}
	if !strings.Contains(xml, `<loc>https://main.example/vod/42.html</loc>`) {
		t.Fatalf("baidu missing absolute loc (base + url_rule): %q", xml)
	}
	if !strings.Contains(xml, `<lastmod>2024-01-02 03:04:05</lastmod>`) {
		t.Fatalf("baidu missing lastmod")
	}
	if !strings.Contains(xml, `<changefreq>always</changefreq>`) {
		t.Fatalf("baidu missing changefreq")
	}
	if !strings.Contains(xml, `<priority>1.0</priority>`) {
		t.Fatalf("baidu missing priority")
	}
	if strings.Contains(xml, "xmlns:image") || strings.Contains(xml, "xmlns:video") {
		t.Fatalf("baidu must not declare image/video namespaces")
	}
}

// TestIndexEscapesAndStrips asserts text escaping and strip_tags on the
// content column (v11 element + strip_tags($row['content'])).
func TestIndexEscapesAndStrips(t *testing.T) {
	row := vodRow()
	row.Name = "A & B <C>"
	row.Remarks = "it's"
	row.Content = `<p>正文 & <b>强调</b> 2 < 3</p>`
	svc := testSvc(t, Config{
		Domains: trustedDomains(),
		Feeder:  &fakeFeeder{rows: map[urlrule.Kind][]FeedRow{urlrule.KindVod: {row}}},
	})
	xml, err := svc.Feed(context.Background(), "index", "", nil, "main.example")
	if err != nil {
		t.Fatalf("Feed(index) error = %v", err)
	}
	if !strings.Contains(xml, `<title>A &amp; B &lt;C&gt; it's</title>`) {
		t.Fatalf("title not escaped: %q", xml)
	}
	if !strings.Contains(xml, `<description>正文 &amp; 强调 2 &lt; 3</description>`) {
		t.Fatalf("description not strip_tags + escaped: %q", xml)
	}
}

// TestScrubXMLTextUnit pins the mb_scrub + XML 1.0 char filter.
func TestScrubXMLTextUnit(t *testing.T) {
	cases := map[string]string{
		"plain":                 "plain",
		"tab\x09lf\x0Ad\x0D":    "tab\x09lf\x0Ad\x0D", // valid control chars survive
		"ctl\x01\x08\x0b\x0c":   "ctl",                // C0 controls (except tab/lf/cr) dropped
		"emoji\xf0\x9f\x98\x80": "emoji😀",             // non-BMP kept
		"bad\x80":               "bad\uFFFD",          // invalid UTF-8 scrubbed to U+FFFD
	}
	for in, want := range cases {
		if got := scrubXMLText(in); got != want {
			t.Errorf("scrubXMLText(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestStripTagsUnit pins the strip_tags port.
func TestStripTagsUnit(t *testing.T) {
	cases := map[string]string{
		"a<b>c</b>":            "ac",
		"2 < 3":                "2 < 3",
		"a<b":                  "a", // lone trailing '<' stripped
		"<!-- c -->x":          "x",
		"<a href=\"x>y\">t":    "t", // '>' inside quotes ignored
		"<p>one</p><p>two</p>": "onetwo",
	}
	for in, want := range cases {
		if got := stripTags(in); got != want {
			t.Errorf("stripTags(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestHostOf asserts the generator host extraction.
func TestHostOf(t *testing.T) {
	if got := hostOf("https://main.example"); got != "main.example" {
		t.Fatalf("hostOf = %q, want main.example", got)
	}
	if got := hostOf("https://main.example:8443/sub"); got != "main.example" {
		t.Fatalf("hostOf(port) = %q, want main.example", got)
	}
	if got := hostOf("not-a-url"); got != "" {
		t.Fatalf("hostOf(bad) = %q, want empty", got)
	}
}
