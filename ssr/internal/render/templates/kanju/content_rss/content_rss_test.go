package content_rss

import (
	"encoding/json"
	"encoding/xml"
	"reflect"
	"strings"
	"testing"
)

// rssDoc is the subset of the RSS 2.0 document used to assert well-formedness
// and the un-escaped channel values (v11 i650Xml/p696Xml round-trip).
type rssDoc struct {
	XMLName xml.Name `xml:"rss"`
	Version string   `xml:"version,attr"`
	Channel struct {
		Title       string `xml:"title"`
		Link        string `xml:"link"`
		Description string `xml:"description"`
		Language    string `xml:"language"`
		Generator   string `xml:"generator"`
		Webmaster   string `xml:"webmaster"`
	} `xml:"channel"`
}

func render(t *testing.T, p RssPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

func parseRSS(t *testing.T, s string) rssDoc {
	t.Helper()
	var d rssDoc
	if err := xml.Unmarshal([]byte(s), &d); err != nil {
		t.Fatalf("output is not well-formed XML: %v\n%s", err, s)
	}
	return d
}

// TestRenderRssChannel asserts the document is a standalone RSS 2.0 feed whose
// six channel fields are server-rendered and whose first screen has no
// <script> (the feed never depends on JavaScript).
func TestRenderRssChannel(t *testing.T) {
	got := render(t, RssPage{
		Module: "vod",
		Lang:   "zh-Hans",
		RSS: Channel{
			Title:       "合成影片",
			Link:        "https://example.test/vod/42.html",
			Description: "一段合成简介",
			Language:    "zh-Hans",
			Generator:   "https://example.test",
			Webmaster:   "webmaster@example.test",
		},
	})

	if !strings.HasPrefix(got, "<?xml version=\"1.0\" encoding=\"UTF-8\" ?>") {
		t.Errorf("XML declaration missing or altered:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("feed must not contain JavaScript:\n%s", got)
	}

	doc := parseRSS(t, got)
	if doc.Version != "2.0" {
		t.Errorf("rss version = %q, want %q", doc.Version, "2.0")
	}
	c := doc.Channel
	if c.Title != "合成影片" || c.Link != "https://example.test/vod/42.html" ||
		c.Description != "一段合成简介" || c.Language != "zh-Hans" ||
		c.Generator != "https://example.test" || c.Webmaster != "webmaster@example.test" {
		t.Errorf("channel fields round-trip mismatch: %+v", c)
	}
}

// TestRenderXMLEscaping locks the XSS/XML-injection counter-example: a title
// containing `<`, `]]>`, `&`, `"` and `'` must render as well-formed XML whose
// parsed title equals the original (v11 ContentRssIssue650HttpTest E2), with no
// raw `<` leaking into the document.
func TestRenderXMLEscaping(t *testing.T) {
	const name = `i650<]]>&"'\''合成`
	got := render(t, RssPage{RSS: Channel{Title: name, Link: "https://e.test/v/1.html"}})

	if strings.Contains(got, "<i650") || strings.Contains(got, "<]]>") {
		t.Errorf("raw markup leaked into the feed:\n%s", got)
	}
	if !strings.Contains(got, "&lt;") || !strings.Contains(got, "&amp;") {
		t.Errorf("title not XML-escaped:\n%s", got)
	}

	doc := parseRSS(t, got)
	if doc.Channel.Title != name {
		t.Errorf("escaped title did not round-trip: got %q, want %q", doc.Channel.Title, name)
	}
}

// TestRenderControlCharsStripped locks the v11 XML 1.0 control-character
// counter-example (ContentRssIssue650HttpTest "控制字符"): U+0001 and U+000B
// are not legal in XML text and must be dropped, leaving the rest intact.
func TestRenderControlCharsStripped(t *testing.T) {
	got := render(t, RssPage{RSS: Channel{
		Title: "i650\x01控制\x0B合成",
		Link:  "https://e.test/v/1.html",
	}})

	if strings.Contains(got, "\x01") || strings.Contains(got, "\x0B") {
		t.Errorf("XML-invalid control characters leaked:\n%q", got)
	}

	doc := parseRSS(t, got)
	if doc.Channel.Title != "i650控制合成" {
		t.Errorf("control chars not stripped: got %q, want %q", doc.Channel.Title, "i650控制合成")
	}
}

// TestRenderEmptyState locks the missing-data empty-state counter-example: a
// zero-value page must still render a well-formed feed with empty title and
// description (and a zh-Hans language fallback), never panicking or emitting
// JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, RssPage{})

	doc := parseRSS(t, got)
	if doc.Channel.Title != "" || doc.Channel.Description != "" {
		t.Errorf("empty page must render empty title/description, got %+v", doc.Channel)
	}
	if doc.Channel.Language != "zh-Hans" {
		t.Errorf("empty page language = %q, want %q", doc.Channel.Language, "zh-Hans")
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty feed must not contain JavaScript:\n%s", got)
	}
}

// TestRenderMissingDataEmptyState locks the "content exists but carries no
// synopsis" empty state: title/link present, description empty, and the
// missing synopsis renders as an empty <description> element rather than an
// error page.
func TestRenderMissingDataEmptyState(t *testing.T) {
	got := render(t, RssPage{RSS: Channel{
		Title: "只有标题",
		Link:  "https://e.test/v/1.html",
	}})

	doc := parseRSS(t, got)
	if doc.Channel.Title != "只有标题" || doc.Channel.Description != "" {
		t.Errorf("missing-description empty state wrong: %+v", doc.Channel)
	}
	if strings.Contains(got, "暂无内容") {
		t.Errorf("RSS feed must not render an HTML empty placeholder:\n%s", got)
	}
}

// TestLanguageFallback locks the language resolution: explicit channel
// language wins, then the page Lang, then the fixed zh-Hans default.
func TestLanguageFallback(t *testing.T) {
	cases := []struct {
		name string
		page RssPage
		want string
	}{
		{"channel-wins", RssPage{RSS: Channel{Language: "en"}}, "en"},
		{"lang-fallback", RssPage{Lang: "ja"}, "ja"},
		{"default", RssPage{}, "zh-Hans"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.page.Language(); got != c.want {
				t.Errorf("Language() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestLanguageXMLCleaned locks the <language> element escaping: the resolved
// language must be passed through xmlText like every other channel field, so a
// language tag carrying XML 1.0-invalid control characters cannot make the
// feed ill-formed (P2 review fix; v11 only passes whitelisted tags, so this is
// defence-in-depth).
func TestLanguageXMLCleaned(t *testing.T) {
	got := render(t, RssPage{RSS: Channel{
		Title:    "片",
		Link:     "https://e.test/v/1.html",
		Language: "zh\x01\x0B-Hans",
	}})

	if strings.Contains(got, "\x01") || strings.Contains(got, "\x0B") {
		t.Errorf("XML-invalid control characters leaked into <language>:\n%q", got)
	}

	doc := parseRSS(t, got)
	if doc.Channel.Language != "zh-Hans" {
		t.Errorf("language not XML-cleaned: got %q, want %q", doc.Channel.Language, "zh-Hans")
	}
}

// TestMissing locks the renderer-side not-found signal: Missing is true only
// when both the title and link are absent (the v11 "content not found" 404
// condition the handler must honour before rendering).
func TestMissing(t *testing.T) {
	cases := []struct {
		name string
		page RssPage
		want bool
	}{
		{"no-title-no-link", RssPage{}, true},
		{"title-only", RssPage{RSS: Channel{Title: "片"}}, false},
		{"link-only", RssPage{RSS: Channel{Link: "/v/1"}}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.page.Missing(); got != c.want {
				t.Errorf("Missing() = %v, want %v", got, c.want)
			}
		})
	}
}

// TestXMLText locks the XML 1.0 code-point allow-list: tab/LF/CR and printable
// (including astral) runes survive; control characters and surrogates do not.
func TestXMLText(t *testing.T) {
	got := xmlText("\x09\x0A\x0D保留\x01\x0B\x0C\uFFFE\uFFFF\U0001F600")
	want := "\x09\x0A\x0D保留\U0001F600"
	if got != want {
		t.Errorf("xmlText = %q, want %q", got, want)
	}
	if xmlText("") != "" {
		t.Errorf("xmlText(\"\") = %q, want empty", xmlText(""))
	}
}

// TestRssPageJSONContract locks the wire shape the internal page API must
// produce: the `rss` six-field block plus `module`/`lang`, and a legal response
// round-trips through the model unchanged.
func TestRssPageJSONContract(t *testing.T) {
	const wire = `{
	  "module":"vod",
	  "lang":"zh-Hans",
	  "rss":{
	    "title":"合成影片",
	    "link":"https://example.test/vod/42.html",
	    "description":"一段简介",
	    "language":"zh-Hans",
	    "generator":"https://example.test",
	    "webmaster":"webmaster@example.test"
	  }
	}`

	var p RssPage
	if err := json.Unmarshal([]byte(wire), &p); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if p.Module != "vod" || p.Lang != "zh-Hans" {
		t.Errorf("top-level fields not decoded: %+v", p)
	}
	if p.RSS.Title != "合成影片" || p.RSS.Link != "https://example.test/vod/42.html" {
		t.Errorf("rss channel not decoded: %+v", p.RSS)
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back RssPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal round-trip: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestRssTemplateName locks the lookup name: ParseFS names the template by its
// base name ("rss.html"), which is the exact value the internal page API must
// return in page.Model.Template once the render embed glob includes
// templates/kanju/content_rss/*.html.
func TestRssTemplateName(t *testing.T) {
	if rssTmpl.Name() != "rss.html" {
		t.Errorf("template base name = %q, want %q", rssTmpl.Name(), "rss.html")
	}
	if rssTmpl.Lookup("rss.html") == nil {
		t.Errorf("Lookup(%q) is nil", "rss.html")
	}
}
