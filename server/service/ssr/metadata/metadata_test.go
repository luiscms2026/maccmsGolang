package metadata

import (
	"strings"
	"testing"
)

// TestSiteBase mirrors v11 tests/Unit/Util/SocialMetaTest.php's "siteBase：
// 只取协议、主机与非默认端口" cases verbatim.
func TestSiteBase(t *testing.T) {
	cases := []struct {
		name string
		url  string
		want string
	}{
		{"https default port", "https://a.test:443/", "https://a.test"},
		{"http default port", "http://a.test:80", "http://a.test"},
		{"https non-default port", "https://a.test:8443/", "https://a.test:8443"},
		{"http with 443", "http://a.test:443", "http://a.test:443"},
		{"with subdir", "https://a.test/cms/", "https://a.test"},
		{"unconfigured", "", ""},
		{"no scheme", "a.test", ""},
		{"non-http scheme", "ftp://a.test", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := SiteBase(c.url); got != c.want {
				t.Fatalf("SiteBase(%q) = %q, want %q", c.url, got, c.want)
			}
		})
	}
}

// TestSiteBasePortEdgeCases pins the parse_url port semantics the mapping
// relies on: leading zeros are stripped, an empty port after ':' is dropped,
// and an out-of-range port invalidates the whole URL.
func TestSiteBasePortEdgeCases(t *testing.T) {
	cases := []struct {
		url  string
		want string
	}{
		{"http://a.test:00080/x", "http://a.test"},                 // leading zeros -> 80 -> default
		{"https://a.test:0443/x", "https://a.test"},                // leading zeros -> 443 -> default
		{"https://a.test:0/x", "https://a.test:0"},                 // zero is a valid, non-default port
		{"https://a.test:/x", "https://a.test"},                    // empty port after ':' dropped
		{"https://a.test:65536/x", ""},                             // port out of range -> unparseable
		{"https://user:pass@a.test:8443/x", "https://a.test:8443"}, // userinfo stripped
	}
	for _, c := range cases {
		if got := SiteBase(c.url); got != c.want {
			t.Fatalf("SiteBase(%q) = %q, want %q", c.url, got, c.want)
		}
	}
}

// TestAbsolute mirrors v11 SocialMetaTest.php's "absolute" cases verbatim.
func TestAbsolute(t *testing.T) {
	cases := []struct {
		url, base, want string
	}{
		{"/upload/a.jpg", "https://a.test:8443", "https://a.test:8443/upload/a.jpg"},
		{"upload/a.jpg", "https://a.test", "https://a.test/upload/a.jpg"},
		{"https://cdn.test/a.jpg", "", "https://cdn.test/a.jpg"},
		{"//cdn.test/a.jpg", "https://a.test", "https://cdn.test/a.jpg"},
		{"/upload/a.jpg", "", ""},
		{"", "https://a.test", ""},
	}
	for _, c := range cases {
		if got := Absolute(c.url, c.base); got != c.want {
			t.Fatalf("Absolute(%q, %q) = %q, want %q", c.url, c.base, got, c.want)
		}
	}
}

// TestPlain mirrors v11 SocialMetaTest.php's "plain" cases: tag stripping,
// entity decoding, whitespace collapsing and multibyte truncation.
func TestPlain(t *testing.T) {
	if got := Plain("<p>甲\n\n乙&amp;丙</p>"); got != "甲 乙&丙" {
		t.Fatalf("Plain(<p>甲\\n\\n乙&amp;丙</p>) = %q, want %q", got, "甲 乙&丙")
	}
	if got := Plain(strings.Repeat("字", 200)); len([]rune(got)) != 150 {
		t.Fatalf("Plain(200x字) has %d runes, want 150", len([]rune(got)))
	}
}

// TestPlainUnicodeWhitespace verifies the /u whitespace collapse treats
// non-ASCII spaces (NBSP, ideographic space) like ASCII spaces, exactly as
// preg_replace('/\s+/u', ' ', ...) does.
func TestPlainUnicodeWhitespace(t *testing.T) {
	if got := Plain("甲\u00a0乙\u3000丙"); got != "甲 乙 丙" {
		t.Fatalf("Plain(nbsp/ideographic) = %q, want %q", got, "甲 乙 丙")
	}
}

// TestPlainStripsHTMLComments pins v11 strip_tags() comment removal, which the
// original tag-span scanner missed: `<!-- ... -->` (including a `>` inside the
// comment and an unterminated comment) must not leak comment text into the
// description.
func TestPlainStripsHTMLComments(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"a <!-- x > y -->b", "a b"},
		{"a<!--b-->c", "ac"},
		{"<!-- comment -->", ""},
		{"a <!----> b", "a b"},
		{"a <!-- x <!-- y --> b", "a b"},
		{"a <!-- unclosed", "a"},
	}
	for _, c := range cases {
		if got := Plain(c.in); got != c.want {
			t.Fatalf("Plain(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestPlainInvalidUTF8ReturnsEmpty pins v11's preg_replace('/\s+/u', ...)
// behaviour: the /u modifier returns null on invalid UTF-8, and plain() casts
// that to the empty string (rather than substituting U+FFFD). A title that
// collapses to empty then yields no output from Render.
func TestPlainInvalidUTF8ReturnsEmpty(t *testing.T) {
	for _, in := range []string{"\xff", "a\xffb", "&amp;\xff"} {
		if got := Plain(in); got != "" {
			t.Fatalf("Plain(%q) = %q, want empty", in, got)
		}
	}
	if got := Render(KindVod, "\xff", "d", "", ""); got != "" {
		t.Fatalf("Render(vod, invalid-utf8 title) = %q, want empty", got)
	}
}

// TestRenderUnknownKindOrEmptyTitle mirrors v11 SocialMetaTest.php's render
// guard: an unknown page type or a title that collapses to empty yields no
// output at all.
func TestRenderUnknownKindOrEmptyTitle(t *testing.T) {
	if got := Render("label", "标题", "", "", ""); got != "" {
		t.Fatalf("Render(label) = %q, want empty", got)
	}
	if got := Render(KindVod, "<b></b>", "描述", "", ""); got != "" {
		t.Fatalf("Render(vod, empty title) = %q, want empty", got)
	}
}

// TestRenderVodFields mirrors v11 SocialMetaIssue1257HttpTest.php's "影片详情"
// field mapping at the pure-function level: video.other + VideoObject, with
// name/thumbnailUrl/url in the JSON-LD and og:/twitter: tags.
func TestRenderVodFields(t *testing.T) {
	out := Render(KindVod, "i1257 影片", "<p>影片正文</p>", "https://og1257.example:8443/vod/1", "https://og1257.example:8443/upload/vod/i1257.jpg")

	wantMetas := map[string]string{
		"og:type":        "video.other",
		"og:title":       "i1257 影片",
		"og:description": "影片正文",
		"og:image":       "https://og1257.example:8443/upload/vod/i1257.jpg",
		"og:url":         "https://og1257.example:8443/vod/1",
		"twitter:card":   "summary_large_image",
		"twitter:title":  "i1257 影片",
		"twitter:image":  "https://og1257.example:8443/upload/vod/i1257.jpg",
	}
	for key, want := range wantMetas {
		if !strings.Contains(out, metaLine("property", key, want)) && !strings.Contains(out, metaLine("name", key, want)) {
			t.Fatalf("Render(vod) missing %s=%q; output:\n%s", key, want, out)
		}
	}

	if !strings.Contains(out, `"@type":"VideoObject"`) {
		t.Fatalf("Render(vod) missing VideoObject; output:\n%s", out)
	}
	if !strings.Contains(out, `"name":"i1257 影片"`) {
		t.Fatalf("Render(vod) missing name; output:\n%s", out)
	}
	if !strings.Contains(out, `"thumbnailUrl":"https://og1257.example:8443/upload/vod/i1257.jpg"`) {
		t.Fatalf("Render(vod) missing thumbnailUrl; output:\n%s", out)
	}
	if !strings.Contains(out, `"url":"https://og1257.example:8443/vod/1"`) {
		t.Fatalf("Render(vod) missing url; output:\n%s", out)
	}
}

// TestRenderNoImageOmitsImageFields mirrors v11's "没有封面时不输出
// og:image / twitter:image / thumbnailUrl".
func TestRenderNoImageOmitsImageFields(t *testing.T) {
	out := Render(KindVod, "标题", "描述", "https://a.test/vod/1", "")
	for _, absent := range []string{`og:image`, `twitter:image`, `thumbnailUrl`} {
		if strings.Contains(out, absent) {
			t.Fatalf("Render(vod, no image) unexpectedly contains %q; output:\n%s", absent, out)
		}
	}
	if !strings.Contains(out, `og:title`) {
		t.Fatalf("Render(vod, no image) missing og:title; output:\n%s", out)
	}
}

// TestRenderNoURLOmitsAddressFields mirrors v11's "site.url 未配置时不输出
// og:url" contract: an empty URL drops og:url and the JSON-LD url field.
func TestRenderNoURLOmitsAddressFields(t *testing.T) {
	out := Render(KindVod, "标题", "描述", "", "https://a.test/i.jpg")
	if strings.Contains(out, `og:url`) || strings.Contains(out, `"url"`) {
		t.Fatalf("Render(vod, no url) unexpectedly contains an address; output:\n%s", out)
	}
	if !strings.Contains(out, `og:title`) {
		t.Fatalf("Render(vod, no url) missing og:title; output:\n%s", out)
	}
}

// TestRenderInvalidUTF8URLOrImageOmitsJSONLD pins PHP's `if ($json !==
// false)` guard: json_encode refuses invalid UTF-8 in any value, so an
// invalid byte in the verbatim url/image drops the whole JSON-LD block while
// the og:/twitter: meta tags stay (htmlspecialchars ENT_SUBSTITUTE replaces
// the invalid byte with U+FFFD).
func TestRenderInvalidUTF8URLOrImageOmitsJSONLD(t *testing.T) {
	for _, c := range []struct {
		name string
		url  string
		img  string
	}{
		{"invalid image", "https://a.test/vod/1", "https://a.test/i\xff.jpg"},
		{"invalid url", "https://a.test/vod/\xff", "https://a.test/i.jpg"},
	} {
		t.Run(c.name, func(t *testing.T) {
			out := Render(KindVod, "标题", "描述", c.url, c.img)
			if strings.Contains(out, `application/ld+json`) {
				t.Fatalf("Render(vod, %s) unexpectedly emitted JSON-LD for invalid UTF-8; output:\n%q", c.name, out)
			}
			if !strings.Contains(out, metaLine("property", "og:title", "标题")) {
				t.Fatalf("Render(vod, %s) missing og:title; output:\n%q", c.name, out)
			}
		})
	}
}

// TestRenderArticleCollectionPerson mirrors v11's "文章 Article、专题
// CollectionPage、演员 Person" field mapping.
func TestRenderArticleCollectionPerson(t *testing.T) {
	art := Render(KindArt, "i1257 文章", "描述", "https://a.test/art/1", "https://a.test/upload/art/a.jpg")
	for _, want := range []string{
		metaLine("property", "og:type", "article"),
		`"@type":"Article"`,
		`"headline":"i1257 文章"`,
		`"image":["https://a.test/upload/art/a.jpg"]`,
		`"mainEntityOfPage":{"@type":"WebPage","@id":"https://a.test/art/1"}`,
	} {
		if !strings.Contains(art, want) {
			t.Fatalf("Render(art) missing %q; output:\n%s", want, art)
		}
	}

	topic := Render(KindTopic, "i1257 专题", "描述", "https://a.test/topic/1", "")
	for _, want := range []string{
		metaLine("property", "og:type", "article"),
		`"@type":"CollectionPage"`,
		`"name":"i1257 专题"`,
	} {
		if !strings.Contains(topic, want) {
			t.Fatalf("Render(topic) missing %q; output:\n%s", want, topic)
		}
	}

	actor := Render(KindActor, "i1257 演员", "简介", "https://a.test/actor/1", "")
	for _, want := range []string{
		metaLine("property", "og:type", "profile"),
		`"@type":"Person"`,
		`"name":"i1257 演员"`,
	} {
		if !strings.Contains(actor, want) {
			t.Fatalf("Render(actor) missing %q; output:\n%s", want, actor)
		}
	}
}

// TestRenderDescriptionFallbackToTitle mirrors v11's "$description = $title"
// fallback when the description collapses to empty.
func TestRenderDescriptionFallbackToTitle(t *testing.T) {
	out := Render(KindVod, "标题", "<b></b>", "", "")
	if !strings.Contains(out, metaLine("property", "og:description", "标题")) {
		t.Fatalf("Render(vod, empty description) missing og:description fallback; output:\n%s", out)
	}
}

// TestRenderAntiScriptInjection mirrors v11's "防注入" cases: a title whose
// entities decode to </script><script> must never produce a literal closing
// tag inside the JSON-LD block, and raw tags are stripped before encoding.
func TestRenderAntiScriptInjection(t *testing.T) {
	// Stored as entities: plain() decodes them to a real </script> sequence,
	// then JSON_HEX_TAG escapes it so the script block cannot be closed early.
	out := Render(KindVod, "i1257&lt;/script&gt;&lt;script&gt;alert(1)&lt;/script&gt;", "", "https://a.test/vod/1", "")
	ld := extractJSONLD(t, out)
	if strings.Contains(ld, "</script><script>") {
		t.Fatalf("JSON-LD block contains literal closing tag: %q", ld)
	}
	if !strings.Contains(ld, `\u003C/script\u003E`) {
		t.Fatalf("JSON-LD block did not escape </script>; got: %q", ld)
	}

	// Stored as raw tags: strip_tags() removes the <script> wrappers, leaving
	// only the inner text (v11's expected "i1257alert(1)").
	out2 := Render(KindVod, "i1257</script><script>alert(1)</script>", "", "https://a.test/vod/1", "")
	if !strings.Contains(out2, `"name":"i1257alert(1)"`) {
		t.Fatalf("Render(vod, raw script tags) = %q, want name i1257alert(1)", out2)
	}
}

// TestRenderEscapesMetaContent verifies the og:/twitter: contents are
// HTML-escaped (quotes included), matching htmlspecialchars ENT_QUOTES.
func TestRenderEscapesMetaContent(t *testing.T) {
	// Entities decode in plain() to a<b>&"c", then the meta content is
	// HTML-escaped again (double_encode semantics). Raw a<b> would be stripped
	// by strip_tags() first, so the test goes through the entity-encoded form.
	out := Render(KindVod, `a&lt;b&gt;&amp;&quot;c&quot;`, "", "", "")
	if !strings.Contains(out, `content="a&lt;b&gt;&amp;&quot;c&quot;"`) {
		t.Fatalf("Render(vod) meta content not escaped; output:\n%s", out)
	}
}

func metaLine(attr, key, content string) string {
	return `<meta ` + attr + `="` + key + `" content="` + content + `"`
}

func extractJSONLD(t *testing.T, html string) string {
	t.Helper()
	const open = `<script type="application/ld+json">`
	const close = `</script>`
	start := strings.Index(html, open)
	if start < 0 {
		t.Fatalf("no JSON-LD block in output:\n%s", html)
	}
	start += len(open)
	end := strings.Index(html[start:], close)
	if end < 0 {
		t.Fatalf("unterminated JSON-LD block in output:\n%s", html)
	}
	return html[start : start+end]
}
