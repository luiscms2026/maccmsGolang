package voddowner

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

func assertNoScript(t *testing.T, name, html string) {
	t.Helper()
	if strings.Contains(strings.ToLower(html), "<script") {
		t.Errorf("%s first screen must not depend on JavaScript:\n%s", name, html)
	}
}

func assertNoExternalBeacon(t *testing.T, name, html string) {
	t.Helper()
	if strings.Contains(strings.ToLower(html), "<iframe") {
		t.Errorf("%s must not emit an iframe:\n%s", name, html)
	}
	if strings.Contains(html, "data-2919") || strings.Contains(html, "cdn.") {
		t.Errorf("%s must not emit the third-party analytics URL:\n%s", name, html)
	}
}

// TestRenderNoJSFirstScreen locks the default theme 独立下载器页 first screen:
// a standalone, iframe-embeddable, noindex document whose <title>, canonical
// meta, current download address and same-line episode list are server-rendered
// and escaped, with no <script>.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		Lang:      "zh-Hans",
		Canonical: "/vod/downer/1/3/2",
		SiteName:  "示例站",
		Vod:       Vod{ID: 1, Name: "测试影片"},
		Source: Source{
			SID: 3,
			URLs: []Episode{
				{NID: 1, Name: "第1集"},
				{NID: 2, Name: "第2集"},
			},
		},
		Episode: Episode{NID: 2, Name: "第2集", URL: "magnet:?xt=urn:btih:abc"},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	assertNoScript(t, "downer", got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex,nofollow">`) {
		t.Errorf("noindex,nofollow robots meta missing (v11 hard-codes it):\n%s", got)
	}
	if !strings.Contains(got, `<title>测试影片 - 第2集 - 示例站</title>`) {
		t.Errorf("v11 downer title shape missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="/vod/downer/1/3/2">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="downer-current">`) {
		t.Errorf("downer-current shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong>测试影片 第2集</strong>`) {
		t.Errorf("current episode strong label missing:\n%s", got)
	}
	if !strings.Contains(got, `<a id="downer-url" href="magnet:?xt=urn:btih:abc" rel="nofollow noopener" target="_blank">magnet:?xt=urn:btih:abc</a>`) {
		t.Errorf("download-address link missing (id=downer-url, rel=nofollow noopener, target=_blank):\n%s", got)
	}

	// The v11 same-line episode list is reproduced verbatim: each item links to
	// /vod/downer/{id}/{sid}/{nid} and the current episode carries .active.
	if !strings.Contains(got, `<ul class="downer-list">`) {
		t.Errorf("downer-list shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<li><a href="/vod/downer/1/3/1">第1集</a></li>`) {
		t.Errorf("first episode navigation link missing:\n%s", got)
	}
	if !strings.Contains(got, `<li><a href="/vod/downer/1/3/2" class="active">第2集</a></li>`) {
		t.Errorf("active current-episode navigation link missing:\n%s", got)
	}
}

// TestRenderNoExternalBeacon locks the 差异单列 divergence: the v11
// global_iframe.twig third-party analytics iframe is intentionally not
// reproduced, so the first screen emits no iframe and no external URL.
func TestRenderNoExternalBeacon(t *testing.T) {
	got := render(t, Page{})
	assertNoExternalBeacon(t, "downer", got)
}

// TestRenderEmptyState locks the server-rendered empty state: a zero-valued
// Page still renders the structural shell (downer-current strong + downer-url
// link with empty href), defaults <html lang> to zh-Hans, emits the v11 title
// shape with empty separators (" -  - "), omits the episode list and does not
// depend on JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("empty page must default html lang to zh-Hans:\n%s", got)
	}
	if !strings.Contains(got, `<title> -  - </title>`) {
		t.Errorf("empty page must emit the v11 title shape with empty separators:\n%s", got)
	}
	if !strings.Contains(got, `<strong> </strong>`) {
		t.Errorf("empty page must render the downer-current strong shell:\n%s", got)
	}
	if !strings.Contains(got, `<a id="downer-url" href="" rel="nofollow noopener" target="_blank"></a>`) {
		t.Errorf("empty page must render the empty download-address link (缺数据空态):\n%s", got)
	}
	if strings.Contains(got, `<ul class="downer-list">`) {
		t.Errorf("empty page must not render the episode list:\n%s", got)
	}
	assertNoScript(t, "empty downer", got)
}

// TestRenderEscaping locks the contextual escaping: user-controlled model
// fields (vod.name / episode.name / site.name / episode.url) must never leak
// raw markup into the document.
func TestRenderEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName: `<b>站</b>`,
		Vod:      Vod{ID: 1, Name: `<script>alert(1)</script>`},
		Source: Source{
			SID: 1,
			URLs: []Episode{
				{NID: 1, Name: `<i>第1集</i>`},
			},
		},
		Episode: Episode{NID: 1, Name: `<i>第1集</i>`, URL: `https://x/down.zip`},
	})

	// The title and strong label carry vod.name / episode.name, escaped.
	if !strings.Contains(got, "&lt;script&gt;alert(1)&lt;/script&gt; - &lt;i&gt;第1集&lt;/i&gt; - &lt;b&gt;站&lt;/b&gt;") {
		t.Errorf("vod.name / episode.name / site.name not escaped in title:\n%s", got)
	}
	if !strings.Contains(got, `<strong>&lt;script&gt;alert(1)&lt;/script&gt; &lt;i&gt;第1集&lt;/i&gt;</strong>`) {
		t.Errorf("vod.name / episode.name not escaped in strong label:\n%s", got)
	}
	if !strings.Contains(got, `<li><a href="/vod/downer/1/1/1" class="active">&lt;i&gt;第1集&lt;/i&gt;</a></li>`) {
		t.Errorf("episode list item name not escaped:\n%s", got)
	}

	// Raw markup must never leak through.
	if strings.Contains(got, "<script>alert(1)") || strings.Contains(got, "<i>第1集") || strings.Contains(got, "<b>站") {
		t.Errorf("raw markup was not escaped:\n%s", got)
	}
}

// TestRenderURLEscaping locks the download-address URL behaviour: a safe URL
// passes through with contextual escaping (ampersand escaped in the attribute),
// and an unsafe javascript: scheme is neutralized to #ZgotmplZ (never emitted
// executable).
func TestRenderURLEscaping(t *testing.T) {
	got := render(t, Page{
		Vod:     Vod{ID: 1},
		Source:  Source{SID: 1},
		Episode: Episode{NID: 1, Name: "第1集", URL: "https://example.com/d?x=1&y=2"},
	})
	if !strings.Contains(got, `href="https://example.com/d?x=1&amp;y=2"`) {
		t.Errorf("ampersand in download-address href not escaped:\n%s", got)
	}

	got = render(t, Page{
		Vod:     Vod{ID: 1},
		Source:  Source{SID: 1},
		Episode: Episode{NID: 1, Name: "第1集", URL: "javascript:alert(1)"},
	})
	if !strings.Contains(got, `href="#"`) {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	if strings.Contains(got, `href="javascript:`) {
		t.Errorf("unsafe URL scheme leaked into href:\n%s", got)
	}
}

// TestRenderDownloadSchemeAllowlist locks the download-scheme allowlist at the
// render level: the non-standard schemes v11 actually delivers (magnet/ed2k/
// thunder) are not defanged to #ZgotmplZ (html/template's default), while
// script-capable schemes (javascript:/data:/vbscript:) are neutralized to "#".
func TestRenderDownloadSchemeAllowlist(t *testing.T) {
	for _, prefix := range []string{"magnet:", "ed2k://", "thunder://", "https://", "http://", "ftp://"} {
		u := prefix + "example.test/res"
		got := render(t, Page{
			Vod:     Vod{ID: 1},
			Source:  Source{SID: 1},
			Episode: Episode{NID: 1, Name: "第1集", URL: u},
		})
		if !strings.Contains(got, `href="`+prefix) {
			t.Errorf("allowed download scheme %q was defanged:\n%s", prefix, got)
		}
		if strings.Contains(got, "#ZgotmplZ") {
			t.Errorf("allowed download scheme %q was neutralized to #ZgotmplZ:\n%s", prefix, got)
		}
	}

	// A relative path (no scheme) is admitted as-is.
	got := render(t, Page{
		Vod:     Vod{ID: 1},
		Source:  Source{SID: 1},
		Episode: Episode{NID: 1, Name: "第1集", URL: "/relative/down.zip"},
	})
	if !strings.Contains(got, `href="/relative/down.zip"`) {
		t.Errorf("relative download path not rendered:\n%s", got)
	}

	for _, u := range []string{"javascript:alert(1)", "data:text/html,<b>x</b>", "vbscript:msgbox(1)"} {
		got := render(t, Page{
			Vod:     Vod{ID: 1},
			Source:  Source{SID: 1},
			Episode: Episode{NID: 1, Name: "第1集", URL: u},
		})
		if !strings.Contains(got, `href="#"`) {
			t.Errorf("script-capable scheme %q was not neutralized:\n%s", u, got)
		}
		if strings.Contains(got, `href="`+u+`"`) {
			t.Errorf("script-capable scheme %q leaked into href:\n%s", u, got)
		}
	}
}

// TestDownloadHref locks the download-scheme allowlist at the method level:
// the admitted schemes and relative paths pass through unchanged, while empty
// and script-capable schemes fall back to "" and "#" respectively.
func TestDownloadHref(t *testing.T) {
	cases := []struct{ in, want string }{
		{"magnet:?xt=urn:btih:abc&dn=影片", "magnet:?xt=urn:btih:abc&dn=影片"},
		{"ed2k://|file|a.zip|1024|abc|", "ed2k://|file|a.zip|1024|abc|"},
		{"thunder://QUFodHRwOi8v", "thunder://QUFodHRwOi8v"},
		{"https://example.com/a.zip", "https://example.com/a.zip"},
		{"http://example.com/a.zip", "http://example.com/a.zip"},
		{"ftp://example.com/a.zip", "ftp://example.com/a.zip"},
		{"MAGNET:?xt=urn:btih:abc", "MAGNET:?xt=urn:btih:abc"},
		{"/relative/down.zip", "/relative/down.zip"},
		{"", ""},
		{"javascript:alert(1)", "#"},
		{"data:text/html,<b>x</b>", "#"},
		{"vbscript:msgbox(1)", "#"},
		{"about:blank", "#"},
	}
	for _, c := range cases {
		if got := string(Episode{URL: c.in}.DownloadHref()); got != c.want {
			t.Errorf("DownloadHref(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestFallbackMethods lock the render-side fallback helpers.
func TestFallbackMethods(t *testing.T) {
	z := Page{}
	if got := z.LangValue(); got != "zh-Hans" {
		t.Errorf("LangValue() = %q, want zh-Hans", got)
	}
	if got := z.DocTitle(); got != " -  - " {
		t.Errorf("DocTitle() = %q, want \" -  - \" (v11 empty-separator shape)", got)
	}

	p := Page{
		Lang:     "en",
		Title:    "T",
		SiteName: "站点",
		Vod:      Vod{ID: 1, Name: "片名"},
		Episode:  Episode{NID: 2, Name: "第2集"},
	}
	if p.LangValue() != "en" {
		t.Errorf("LangValue() = %q, want en", p.LangValue())
	}
	if p.DocTitle() != "T" {
		t.Errorf("DocTitle() with explicit Title = %q, want T", p.DocTitle())
	}
	if got := (Page{SiteName: "站点", Vod: Vod{Name: "片名"}, Episode: Episode{Name: "第2集"}}).DocTitle(); got != "片名 - 第2集 - 站点" {
		t.Errorf("DocTitle() fallback = %q, want 片名 - 第2集 - 站点", got)
	}

	// EpisodeHref builds the v11 fixed route /vod/downer/{id}/{sid}/{nid}.
	if got := p.EpisodeHref(Episode{NID: 5}); got != "/vod/downer/1/0/5" {
		t.Errorf("EpisodeHref() = %q, want /vod/downer/1/0/5", got)
	}
	if got := (Page{Vod: Vod{ID: 9}, Source: Source{SID: 7}}).EpisodeHref(Episode{NID: 3}); got != "/vod/downer/9/7/3" {
		t.Errorf("EpisodeHref() = %q, want /vod/downer/9/7/3", got)
	}
}

// TestTemplateNames locks the lookup name: ParseFS names the template by its
// base name ("downer.html"), the value the shared renderer must dispatch to
// once the embed glob includes templates/default/html-vod-downer-twig/*.
func TestTemplateNames(t *testing.T) {
	if downerTmpl.Lookup("downer.html") == nil {
		t.Errorf("Lookup(downer.html) is nil")
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for the downer page must populate, and that it
// round trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		Lang:      "zh-Hans",
		Canonical: "/vod/downer/1/3/2",
		SiteName:  "示例站",
		Vod:       Vod{ID: 1, Name: "测试影片"},
		Source: Source{
			SID: 3,
			URLs: []Episode{
				{NID: 1, Name: "第1集", URL: "magnet:?a"},
				{NID: 2, Name: "第2集", URL: "magnet:?b"},
			},
		},
		Episode: Episode{NID: 2, Name: "第2集", URL: "magnet:?xt=urn:btih:abc"},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestWireJSONKeys locks the wire keys: they must match the v11 downData()
// shape (vod.id/vod.name, source.sid/source.urls, episode.nid/episode.name/
// episode.url, site.name, page.canonical) so the integrator can map the page
// API payload directly.
func TestWireJSONKeys(t *testing.T) {
	b, err := json.Marshal(Episode{NID: 2, Name: "n", URL: "u"})
	if err != nil {
		t.Fatalf("marshal Episode: %v", err)
	}
	if string(b) != `{"nid":2,"name":"n","url":"u"}` {
		t.Errorf("Episode JSON keys diverge from v11 episode shape:\n got: %s", b)
	}

	b, err = json.Marshal(Source{SID: 3, URLs: []Episode{{NID: 1, Name: "n"}}})
	if err != nil {
		t.Fatalf("marshal Source: %v", err)
	}
	if string(b) != `{"sid":3,"urls":[{"nid":1,"name":"n"}]}` {
		t.Errorf("Source JSON keys diverge from v11 source shape:\n got: %s", b)
	}

	b, err = json.Marshal(Vod{ID: 1, Name: "n"})
	if err != nil {
		t.Fatalf("marshal Vod: %v", err)
	}
	if string(b) != `{"id":1,"name":"n"}` {
		t.Errorf("Vod JSON keys diverge from v11 vod shape:\n got: %s", b)
	}
}
