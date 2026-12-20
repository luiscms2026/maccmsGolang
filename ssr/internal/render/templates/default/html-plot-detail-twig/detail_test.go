package plotdetail

import (
	"encoding/json"
	"errors"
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

// failWriter returns an error on the first write.
type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("write boom") }

// sampleVod returns a well-formed two-episode vod for the positive cases.
func sampleVod() Vod {
	return Vod{
		ID:   1,
		Name: "海贼王",
		Plots: []Plot{
			{NID: 1, Name: "第1集 路飞登场", Detail: "路飞出海。<b>热血</b>开篇。"},
			{NID: 2, Detail: "第二集\n没有名字的剧情。"},
		},
	}
}

// TestRenderNoJSFirstScreen locks the default theme plot detail first screen:
// a standalone document whose title/keywords/description/canonical and the
// panel heading + plot list are server-rendered and escaped, with no <script>.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, DetailPage{
		SiteName:  "默认站",
		Canonical: "https://example.test/plot/1",
		Lang:      "zh-Hans",
		Vod:       sampleVod(),
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `lang="zh-Hans"`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>海贼王 分集剧情 - 默认站</title>") {
		t.Errorf("document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="海贼王,分集剧情">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="海贼王分集剧情,第1集 路飞登场,路飞出海。热血开篇。">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/plot/1"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="title"><a href="/vod/1.html">海贼王</a> <span data-lang="vod_plot">分集剧情</span></h2>`) {
		t.Errorf("panel heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<ul class="plot-list">`) {
		t.Errorf("plot list missing:\n%s", got)
	}
	if !strings.Contains(got, `<li class="plot-item"><h3>第1集 路飞登场</h3><div class="plot-detail">路飞出海。<b>热血</b>开篇。</div></li>`) {
		t.Errorf("named plot item missing:\n%s", got)
	}
}

// TestRenderHeadingPlayLink locks the v11 theme('playlink').btn switch: when on
// the heading links to /play/{id}/1/1.html, else /vod/{id}.html (the v11
// factory url_rule defaults fill the gap when no URL is pre-resolved).
func TestRenderHeadingPlayLink(t *testing.T) {
	off := render(t, DetailPage{SiteName: "默认站", Vod: Vod{ID: 7, Name: "海贼王"}})
	if !strings.Contains(off, `<a href="/vod/7.html">海贼王</a>`) {
		t.Errorf("playlink off must link to vod detail:\n%s", off)
	}

	on := render(t, DetailPage{SiteName: "默认站", Vod: Vod{ID: 7, Name: "海贼王"}, PlayLinkBtn: true})
	if !strings.Contains(on, `<a href="/play/7/1/1.html">海贼王</a>`) {
		t.Errorf("playlink on must link to play page:\n%s", on)
	}

	// Pre-resolved URLs win over the factory default.
	resolved := render(t, DetailPage{
		SiteName:    "默认站",
		Vod:         Vod{ID: 7, Name: "海贼王", VodURL: "/vod/7", PlayURL: "/play/7/1/1"},
		PlayLinkBtn: true,
	})
	if !strings.Contains(resolved, `<a href="/play/7/1/1">海贼王</a>`) {
		t.Errorf("pre-resolved play URL not honored:\n%s", resolved)
	}
}

// TestRenderEpisodeFallback locks the 第{n}集 fallback span (data-lang +
// data-lang-vars) for a plot without its own name.
func TestRenderEpisodeFallback(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: "默认站",
		Vod:      Vod{ID: 1, Name: "海贼王", Plots: []Plot{{NID: 5}}},
	})

	if !strings.Contains(got, `<span data-lang="string_episode_n" data-lang-vars="{&#34;n&#34;:5}">第5集</span>`) {
		t.Errorf("第{n}集 fallback span missing:\n%s", got)
	}
	if strings.Contains(got, `<h3></h3>`) {
		t.Errorf("empty-name plot must render the fallback, not an empty h3:\n%s", got)
	}
}

// TestRenderEmptyState locks the server-rendered empty placeholder (v11
// ui_1733dfc380) when there are no plots, without item rows.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, DetailPage{SiteName: "默认站", Vod: Vod{ID: 1, Name: "海贼王"}})

	if !strings.Contains(got, `暂无分集剧情~~`) {
		t.Errorf("empty-state placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `class="no-data"`) {
		t.Errorf("empty-state row class missing:\n%s", got)
	}
	if strings.Contains(got, "plot-item") {
		t.Errorf("empty page must not render plot rows:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	// Empty plots still render the description as just "name+分集剧情".
	if !strings.Contains(got, `<meta name="description" content="海贼王分集剧情">`) {
		t.Errorf("empty-plot description meta missing:\n%s", got)
	}
}

// TestRenderEscapesText locks the rich_text plain-text branch and the
// contextual escaping of the name/heading: embedded markup is escaped, newlines
// become <br>, and unsafe schemes are neutralized in href attributes.
func TestRenderEscapesText(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: "默认站",
		Vod: Vod{
			ID:   1,
			Name: `<剧情> & "标题"`,
			Plots: []Plot{
				{NID: 1, Name: "第一集 <b>危险</b>", Detail: "行1\n行2 & x"},
			},
		},
	})

	// Name is escaped contextually (title + heading link text).
	if !strings.Contains(got, "<title>&lt;剧情&gt; &amp; &#34;标题&#34; 分集剧情 - 默认站</title>") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/vod/1.html">&lt;剧情&gt; &amp; &#34;标题&#34;</a>`) {
		t.Errorf("escaped heading link text missing:\n%s", got)
	}
	// Plot name is escaped.
	if !strings.Contains(got, "第一集 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("plot name markup not escaped:\n%s", got)
	}
	// Plain-text detail: newlines → <br>, markup escaped.
	if !strings.Contains(got, "行1<br>\n行2 &amp; x") {
		t.Errorf("plain-text detail not escaped + nl2br:\n%s", got)
	}
}

// TestRenderSanitizesHTML locks the rich_text HTML branch: allowed tags survive,
// script/style/iframe are removed with their content, event handlers and
// non-whitelisted attributes are dropped, and javascript: URLs are neutralized.
func TestRenderSanitizesHTML(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: "默认站",
		Vod: Vod{
			ID:    1,
			Name:  "海贼王",
			Plots: []Plot{{NID: 1, Detail: `<p>正文 <b>加粗</b></p><script>alert(1)</script><iframe src="https://evil"></iframe><a href="javascript:alert(1)" onclick="x()" title="t">链接</a><img src="/pic/1.jpg" onerror="alert(1)" alt="图">`}},
		},
	})

	if !strings.Contains(got, `<p>正文 <b>加粗</b></p>`) {
		t.Errorf("allowed HTML not preserved:\n%s", got)
	}
	if strings.Contains(got, "alert(1)") {
		t.Errorf("script content leaked:\n%s", got)
	}
	if strings.Contains(got, "iframe") || strings.Contains(got, "evil") {
		t.Errorf("iframe content leaked:\n%s", got)
	}
	if strings.Contains(got, "onclick") || strings.Contains(got, "onerror") {
		t.Errorf("event handler attribute leaked:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("javascript: URL leaked:\n%s", got)
	}
	if !strings.Contains(got, `<a title="t">链接</a>`) {
		t.Errorf("allowed title attribute not preserved (href dropped for unsafe scheme):\n%s", got)
	}
	if !strings.Contains(got, `<img src="/pic/1.jpg" alt="图">`) {
		t.Errorf("allowed img attributes not preserved (onerror dropped):\n%s", got)
	}
}

// TestRenderLiteralLessThan locks the P1 "< b >" boundary: '<' followed by
// whitespace is literal text, not a <b> tag (HTMLPurifier parses it as
// "&lt; b &gt;"), and the meta description decodes back to the literal chars.
func TestRenderLiteralLessThan(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: "默认站",
		Vod:      Vod{ID: 1, Name: "海贼王", Plots: []Plot{{NID: 1, Detail: `<p>x</p> a < b > c`}}},
	})
	if !strings.Contains(got, `<p>x</p> a &lt; b &gt; c`) {
		t.Errorf("'< b >' must stay literal text, not become a tag:\n%s", got)
	}
	if strings.Contains(got, `<b> c`) {
		t.Errorf("'< b >' was mis-parsed as a <b> tag:\n%s", got)
	}

	meta := (DetailPage{SiteName: "默认站", Vod: Vod{Name: "海贼王", Plots: []Plot{{NID: 1, Detail: `<p>x</p> a < b > c`}}}}).MetaDescription()
	if meta != "海贼王分集剧情,第1集,x a < b > c" {
		t.Errorf("MetaDescription = %q, want literal '< b >' text", meta)
	}
}

// TestRenderSanitizesCSS locks the style whitelist: url()/expression()/var()/
// non-whitelisted properties are dropped, valid color/keyword values survive.
func TestRenderSanitizesCSS(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: "默认站",
		Vod:      Vod{ID: 1, Name: "海贼王", Plots: []Plot{{NID: 1, Detail: `<div style="color: blue; text-align: center">x</div>`}}},
	})
	if !strings.Contains(got, `<div style="color:#0000FF;text-align:center;">x</div>`) {
		t.Errorf("valid style not normalized/preserved:\n%s", got)
	}

	bad := render(t, DetailPage{
		SiteName: "默认站",
		Vod:      Vod{ID: 1, Name: "海贼王", Plots: []Plot{{NID: 1, Detail: `<div style="color:red; background-color: url(javascript:alert(1))">d</div>`}}},
	})
	if strings.Contains(bad, "url(") || strings.Contains(bad, "javascript:") {
		t.Errorf("dangerous CSS value leaked:\n%s", bad)
	}
	if !strings.Contains(bad, `<div style="color:#FF0000;">d</div>`) {
		t.Errorf("valid color lost while dropping dangerous background-color:\n%s", bad)
	}
}

// TestRenderAlternates locks the hreflang alternate links.
func TestRenderAlternates(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: "默认站",
		Vod:      Vod{ID: 1, Name: "海贼王"},
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/plot/1"},
			{Lang: "en", Href: "/en/plot/1"},
		},
	})

	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/plot/1">`) {
		t.Errorf("default-language alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/plot/1">`) {
		t.Errorf("non-default-language alternate missing:\n%s", got)
	}
}

// TestRenderLangRouted locks the data-lang-routed attribute and the default-lang
// fallback chain.
func TestRenderLangRouted(t *testing.T) {
	routed := render(t, DetailPage{SiteName: "默认站", Lang: "en", Vod: Vod{ID: 1, Name: "x"}})
	if !strings.Contains(routed, `<html lang="en" data-lang-routed="1">`) {
		t.Errorf("lang-routed attribute missing:\n%s", routed)
	}

	fallback := render(t, DetailPage{SiteName: "默认站", DefaultLang: "zh-Hant", Vod: Vod{ID: 1, Name: "x"}})
	if !strings.Contains(fallback, `<html lang="zh-Hant">`) {
		t.Errorf("default_lang fallback missing:\n%s", fallback)
	}
	if strings.Contains(fallback, "data-lang-routed") {
		t.Errorf("default language must not be lang-routed:\n%s", fallback)
	}
}

// TestRenderErrorPropagation asserts Render surfaces template write errors.
func TestRenderErrorPropagation(t *testing.T) {
	err := Render(failWriter{}, DetailPage{SiteName: "默认站", Vod: Vod{ID: 1, Name: "x", Plots: []Plot{{NID: 1, Name: "y"}}}})
	if err == nil {
		t.Fatal("Render must propagate the writer error, got nil")
	}
	if !strings.Contains(err.Error(), "write boom") {
		t.Errorf("unexpected render error: %v", err)
	}
}

// TestMetaDescription locks the description composition: with a named first
// plot, with an unnamed first plot (第{n}集), and with no plots.
func TestMetaDescription(t *testing.T) {
	named := DetailPage{SiteName: "默认站", Vod: Vod{Name: "海贼王", Plots: []Plot{
		{NID: 1, Name: "第一集", Detail: "剧情一"},
	}}}
	if got := named.MetaDescription(); got != "海贼王分集剧情,第一集,剧情一" {
		t.Errorf("MetaDescription(named) = %q", got)
	}

	unnamed := DetailPage{SiteName: "默认站", Vod: Vod{Name: "海贼王", Plots: []Plot{
		{NID: 3, Detail: "剧情三"},
	}}}
	if got := unnamed.MetaDescription(); got != "海贼王分集剧情,第3集,剧情三" {
		t.Errorf("MetaDescription(unnamed) = %q", got)
	}

	empty := DetailPage{SiteName: "默认站", Vod: Vod{Name: "海贼王"}}
	if got := empty.MetaDescription(); got != "海贼王分集剧情" {
		t.Errorf("MetaDescription(empty) = %q", got)
	}
}

// TestMetaDescriptionTruncates locks the meta_text(55) 55-rune truncation of the
// first plot detail.
func TestMetaDescriptionTruncates(t *testing.T) {
	p := DetailPage{SiteName: "默认站", Vod: Vod{Name: "海贼王", Plots: []Plot{
		{NID: 1, Name: "第一集", Detail: strings.Repeat("长", 100)},
	}}}
	got := p.MetaDescription()
	want := "海贼王分集剧情,第一集," + strings.Repeat("长", 55)
	if got != want {
		t.Errorf("MetaDescription truncation mismatch:\n got: %s\nwant: %s", got, want)
	}
}

// TestRichTextPlain locks the v11 rich_text plain-text branch (htmlspecialchars
// + nl2br, double_encode off).
func TestRichTextPlain(t *testing.T) {
	if got := richText("a&b\"c'\nnext"); got != "a&amp;b&quot;c&#039;<br>\nnext" {
		t.Errorf("richText plain = %q", got)
	}
	// \r\n is one <br> and the CRLF is preserved (PHP nl2br(x, false)).
	if got := richText("a\r\nb"); got != "a<br>\r\nb" {
		t.Errorf("richText CRLF = %q", got)
	}
	// Existing character references are preserved, not double-encoded.
	if got := richText("a &amp; b"); got != "a &amp; b" {
		t.Errorf("richText double-encoded entity = %q", got)
	}
}

// TestRichTextHTML locks the v11 rich_text HTML branch (whitelist rebuild).
func TestRichTextHTML(t *testing.T) {
	got := string(richText(`<p>a & b</p><b>x</b><script>bad()</script><foo>keep</foo>`))
	if !strings.Contains(got, `<p>a &amp; b</p>`) {
		t.Errorf("richText HTML text not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<b>x</b>`) {
		t.Errorf("richText HTML allowed tag lost:\n%s", got)
	}
	if strings.Contains(got, "bad()") || strings.Contains(got, "script") {
		t.Errorf("richText HTML script leaked:\n%s", got)
	}
	if !strings.Contains(got, "keep") {
		t.Errorf("richText HTML unknown-tag content dropped (should be kept):\n%s", got)
	}
	if strings.Contains(got, "<foo>") {
		t.Errorf("richText HTML unknown tag kept:\n%s", got)
	}
}

// TestRichTextComment locks the v11 comment handling: an HTML comment routes to
// the purify branch and is dropped entirely (PHP strip_tags removes comments,
// so str !== strip_tags(str) → HtmlSanitizer::purify → "").
func TestRichTextComment(t *testing.T) {
	if got := string(richText("<!-- comment -->")); got != "" {
		t.Errorf("richText(comment) = %q, want empty", got)
	}
}

// TestMetaTextChain locks the v11 meta_text chain: purify → strip_tags → entity
// decode → whitespace collapse → truncation.
func TestMetaTextChain(t *testing.T) {
	got := metaText(`<p>Hello <b>世界</b></p>`+"\n\n"+`  第二行  &amp; 结尾`, 30)
	if got != "Hello 世界 第二行 & 结尾" {
		t.Errorf("metaText chain = %q", got)
	}
}

// TestSanitizeURIControlChars locks the P1 control-character URI normalization:
// \t/\n/\r/space before a scheme-like colon must not smuggle a scheme — the
// reference is percent-encoded to the safe relative "java%20script%3Aalert(1)"
// (v11 HTMLPurifier output).
func TestSanitizeURIControlChars(t *testing.T) {
	for _, in := range []string{
		"java\tscript:alert(1)",
		"java\nscript:alert(1)",
		"java\rscript:alert(1)",
		"java script:alert(1)",
	} {
		out, ok := sanitizeURI(in)
		if !ok {
			t.Errorf("sanitizeURI(%q) dropped, want kept as relative", in)
			continue
		}
		if out != "java%20script%3Aalert(1)" {
			t.Errorf("sanitizeURI(%q) = %q, want %q", in, out, "java%20script%3Aalert(1)")
		}
	}
}

// TestSanitizeURISchemes locks the URI scheme whitelist {http,https,mac} and the
// percent-encoding of relative references, matching HTMLPurifier output.
func TestSanitizeURISchemes(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"/a.png", "/a.png"},
		{"a.html", "a.html"},
		{"../b.jpg", "../b.jpg"},
		{"#top", "#top"},
		{"?q=1", "?q=1"},
		{"http://x", "http://x"},
		{"https://x", "https://x"},
		{"mac://img/1.jpg", "mac://img/1.jpg"},
		{"Http://X/Y", "http://X/Y"},
		{" HTTP://x ", "http://x"},
		{"http:foo", "foo"},
		{"//example.com/x", "//example.com/x"},
		{"x y", "x%20y"},
		{"x%20y", "x%20y"},
		{"?a=1&b=2", "?a=1&b=2"},
		{"", ""},
	} {
		out, ok := sanitizeURI(tc.in)
		if !ok {
			t.Errorf("sanitizeURI(%q) dropped, want %q", tc.in, tc.want)
			continue
		}
		if out != tc.want {
			t.Errorf("sanitizeURI(%q) = %q, want %q", tc.in, out, tc.want)
		}
	}
	for _, bad := range []string{"javascript:alert(1)", "data:text/html", "DATA:text/html", "vbscript:x", "mac:foo", "https:foo"} {
		if out, ok := sanitizeURI(bad); ok {
			t.Errorf("sanitizeURI(%q) = %q, want dropped", bad, out)
		}
	}
}

// TestSanitizeURIAttribute locks the entity-decode + URI validation pipeline:
// a numeric character reference that decodes to a control character is
// normalized to a safe relative address.
func TestSanitizeURIAttribute(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: "默认站",
		Vod:      Vod{ID: 1, Name: "海贼王", Plots: []Plot{{NID: 1, Detail: `<a href="java&#x09;script:alert(1)">x</a>`}}},
	})
	if strings.Contains(got, "javascript:") {
		t.Errorf("entity-hidden scheme leaked:\n%s", got)
	}
	if !strings.Contains(got, `href="java%20script%3Aalert(1)"`) {
		t.Errorf("entity-hidden scheme not normalized to safe relative:\n%s", got)
	}
}

// TestFilterStyle locks the v11 CSS value whitelist/normalization.
func TestFilterStyle(t *testing.T) {
	cases := []struct{ in, want string }{
		{"color: red", "color:#FF0000;"},
		{"color: RED", "color:#FF0000;"},
		{"color: blue; text-align: center", "color:#0000FF;text-align:center;"},
		{"text-decoration: underline", "text-decoration:underline;"},
		{"text-decoration: none underline", "text-decoration:underline;"},
		{"font-weight: bold", "font-weight:bold;"},
		{"font-style: italic", "font-style:italic;"},
		{"font-weight: 700", "font-weight:700;"},
		{"background-color: rgb(255,0,0)", "background-color:rgb(255,0,0);"},
		{"background-color: transparent", "background-color:transparent;"},
		{"color: #aBc", "color:#aBc;"},
		{"text-align: justify", "text-align:justify;"},
		{"text-align: inherit", "text-align:inherit;"},
		{"color: rgb(1, 2, 3)", "color:rgb(1,2,3);"},
		{"color: rgba(1,2,3,0.5)", "color:rgba(1,2,3,0.5);"},
		{"color: hsl(0, 100%, 50%)", "color:hsl(0,100%,50%);"},
		{"background-color: url(javascript:alert(1))", ""},
		{"color: expression(alert(1))", ""},
		{"background-color: expression(alert(1))", ""},
		{"width: 10px", ""},
		{"color: var(--x)", ""},
		{"text-align: start", ""},
		{"font-weight: 950", ""},
		{"font-weight: 123", ""},
		{"color: currentColor", ""},
		{"color:", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := filterStyle(tc.in); got != tc.want {
			t.Errorf("filterStyle(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestNl2brCRLF locks PHP nl2br(x, false): the original newline sequence is
// preserved after the inserted <br>.
func TestNl2brCRLF(t *testing.T) {
	if got := nl2br("a\r\nb"); got != "a<br>\r\nb" {
		t.Errorf("nl2br CRLF = %q", got)
	}
	if got := nl2br("a\nb"); got != "a<br>\nb" {
		t.Errorf("nl2br LF = %q", got)
	}
	if got := nl2br("a\rb"); got != "a<br>\rb" {
		t.Errorf("nl2br CR = %q", got)
	}
}

// TestSanitizeHTMLNormalizesLineEndings locks HTMLPurifier Lexer::normalize in
// the HTML branch: \r\n and \r collapse to \n.
func TestSanitizeHTMLNormalizesLineEndings(t *testing.T) {
	if got := sanitizeHTML("<p>a\r\nb\rc</p>"); got != "<p>a\nb\nc</p>" {
		t.Errorf("sanitizeHTML line endings = %q", got)
	}
}

// TestEscapePlainNoDoubleEncode locks PHP htmlspecialchars double_encode=false:
// existing character references are preserved, bare ampersands are escaped.
func TestEscapePlainNoDoubleEncode(t *testing.T) {
	if got := escapePlain("a &amp; b"); got != "a &amp; b" {
		t.Errorf("escapePlain double-encoded entity = %q", got)
	}
	if got := escapePlain("a & b"); got != "a &amp; b" {
		t.Errorf("escapePlain bare & = %q", got)
	}
	if got := escapePlain(`a <b> & "c" 'd'`); got != "a &lt;b&gt; &amp; &quot;c&quot; &#039;d&#039;" {
		t.Errorf("escapePlain specials = %q", got)
	}
}

// TestSafeURLIsRelative locks the safeURL predicate (scheme detection + relative
// reference), the legacy predicate kept for callers of sanitizeURI's contract.
func TestSafeURLIsRelative(t *testing.T) {
	for _, ok := range []string{"/a.png", "a.html", "../b.jpg", "http://x", "https://x", "mac://x", "#top", "?q=1"} {
		if _, kept := sanitizeURI(ok); !kept {
			t.Errorf("sanitizeURI(%q) dropped, want kept", ok)
		}
	}
	for _, bad := range []string{"javascript:alert(1)", "data:text/html", "vbscript:x"} {
		if _, kept := sanitizeURI(bad); kept {
			t.Errorf("sanitizeURI(%q) kept, want dropped", bad)
		}
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the default theme plot detail page.
func TestPageJSONContract(t *testing.T) {
	p := DetailPage{
		SiteName:    "默认站",
		Canonical:   "https://example.test/plot/1",
		Lang:        "zh-Hans",
		DefaultLang: "zh-Hans",
		PlayLinkBtn: false,
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/plot/1"}},
		Vod: Vod{
			ID:      1,
			Name:    "海贼王",
			VodURL:  "/vod/1.html",
			PlayURL: "/play/1/1/1.html",
			Plots:   []Plot{{NID: 1, Name: "第1集", Detail: "剧情"}},
		},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"默认站","canonical":"https://example.test/plot/1","lang":"zh-Hans","default_lang":"zh-Hans","alternates":[{"lang":"zh-Hans","href":"/plot/1"}],"vod":{"id":1,"name":"海贼王","vod_url":"/vod/1.html","play_url":"/play/1/1/1.html","plots":[{"nid":1,"name":"第1集","detail":"剧情"}]}}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back DetailPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestPageZeroJSONContract locks the minimal wire shape: an empty page omits
// every optional field and still round-trips.
func TestPageZeroJSONContract(t *testing.T) {
	b, err := json.Marshal(DetailPage{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(b) != `{"vod":{"id":0,"name":""}}` {
		t.Errorf("zero marshal contract mismatch:\n got: %s", string(b))
	}
}

// TestHelpers locks the small model helpers (DisplayName, HasName, NIDVars,
// TitleOr, KeywordsOr, LangOr).
func TestHelpers(t *testing.T) {
	if got := (Plot{NID: 3, Name: "命名"}).DisplayName(); got != "命名" {
		t.Errorf("DisplayName(named) = %q", got)
	}
	if got := (Plot{NID: 3}).DisplayName(); got != "第3集" {
		t.Errorf("DisplayName(unnamed) = %q", got)
	}
	if got := (Plot{NID: 9}).NIDVars(); got != `{"n":9}` {
		t.Errorf("NIDVars = %q", got)
	}
	if !(Plot{Name: "x"}).HasName() || (Plot{}).HasName() {
		t.Errorf("HasName misreports")
	}
	// PHP string truthiness: only "" and "0" are falsy (v11
	// `{% if plot.name|default("") %}`).
	if (Plot{Name: "0"}).HasName() {
		t.Errorf("HasName(\"0\") = true, want false (PHP \"0\" is falsy)")
	}
	if !(Plot{Name: "   "}).HasName() {
		t.Errorf("HasName(whitespace) = false, want true (non-empty is truthy)")
	}
	if got := (Plot{NID: 3, Name: "0"}).DisplayName(); got != "第3集" {
		t.Errorf("DisplayName(\"0\") = %q, want 第3集", got)
	}
	// TitleOr is the unconditional v11 concatenation.
	if got := (DetailPage{Vod: Vod{Name: "海贼王"}}).TitleOr(); got != "海贼王 分集剧情 - " {
		t.Errorf("TitleOr without site = %q", got)
	}
	if got := (DetailPage{SiteName: "站"}).TitleOr(); got != " 分集剧情 - 站" {
		t.Errorf("TitleOr without name = %q", got)
	}
	if got := (DetailPage{Vod: Vod{Name: "海贼王"}}).KeywordsOr(); got != "海贼王,分集剧情" {
		t.Errorf("KeywordsOr = %q", got)
	}
	if got := (DetailPage{}).LangOr(); got != "zh-Hans" {
		t.Errorf("LangOr default = %q", got)
	}
	if !(DetailPage{Vod: Vod{Plots: []Plot{{}}}}).HasPlots() {
		t.Errorf("HasPlots must be true with a plot")
	}
	if (DetailPage{}).HasPlots() {
		t.Errorf("HasPlots must be false with no plots")
	}
}
