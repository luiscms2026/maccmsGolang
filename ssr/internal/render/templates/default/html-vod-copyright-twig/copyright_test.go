package vodcopyright

import (
	"encoding/json"
	"errors"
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

// failWriter returns an error on the first write.
type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("write boom") }

func assertNoScript(t *testing.T, name, html string) {
	t.Helper()
	if strings.Contains(strings.ToLower(html), "<script") {
		t.Errorf("%s first screen must not depend on JavaScript:\n%s", name, html)
	}
}

// TestRenderNoJSFirstScreen locks the default theme copyright-notice first
// screen: a standalone document whose title, noindex,nofollow robots meta,
// canonical, notice heading/dear/body and (when present) redirect line are
// server-rendered and escaped, with no <script>.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Vod:      Vod{ID: 42, Name: "海贼王"},
		Copyright: Copyright{
			Notice:      "应版权方要求，该片已下线，敬请谅解。",
			JumpURL:     "https://example.test/notice",
			WaitSeconds: 3,
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	assertNoScript(t, "copyright", got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="viewport" content="width=device-width, initial-scale=1.0">`) {
		t.Errorf("default theme viewport meta missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>系统提示 - 海贼王 - 默认站</title>") {
		t.Errorf("document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex,nofollow">`) {
		t.Errorf("noindex,nofollow robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `id="copyright_page"`) {
		t.Errorf("copyright_page panel id missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="msg_jump_tit"><span data-lang="string_xitonts">系统提示...</span></div>`) {
		t.Errorf("notice heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="title"><span data-lang="string_qinaidyh">亲爱的用户：</span></div>`) {
		t.Errorf("dear-user line missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="text">【海贼王】应版权方要求，该片已下线，敬请谅解。</div>`) {
		t.Errorf("notice body missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="jump">`) {
		t.Errorf("redirect line missing for a valid jump_url:\n%s", got)
	}
	if !strings.Contains(got, `<a data-lang="string_jump" id="copyright-jump" href="https://example.test/notice" data-wait="3" rel="noopener nofollow">跳转</a>`) {
		t.Errorf("redirect link missing or mis-aligned:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="string_dengdai">等待时间：</span> <b id="copyright-wait">3</b>`) {
		t.Errorf("wait label + countdown missing:\n%s", got)
	}
}

// TestRenderCanonical locks the canonical link: the pre-resolved value wins,
// else the v11 literal "/vod/{id}" fallback.
func TestRenderCanonical(t *testing.T) {
	resolved := render(t, Page{
		SiteName:  "默认站",
		Canonical: "https://example.test/vod/42",
		Vod:       Vod{ID: 42, Name: "海贼王"},
	})
	if !strings.Contains(resolved, `<link rel="canonical" href="https://example.test/vod/42">`) {
		t.Errorf("pre-resolved canonical missing:\n%s", resolved)
	}

	fallback := render(t, Page{SiteName: "默认站", Vod: Vod{ID: 42, Name: "海贼王"}})
	if !strings.Contains(fallback, `<link rel="canonical" href="/vod/42">`) {
		t.Errorf("v11 literal canonical fallback missing:\n%s", fallback)
	}
}

// TestRenderNoJump locks the v11 `{% if copyright.jump_url %}` gate: with no
// jump target the redirect line (and its ids) is omitted entirely.
func TestRenderNoJump(t *testing.T) {
	got := render(t, Page{
		SiteName:  "默认站",
		Vod:       Vod{ID: 42, Name: "海贼王"},
		Copyright: Copyright{Notice: "应版权方要求，该片已下线。"},
	})

	if !strings.Contains(got, `<div class="text">【海贼王】应版权方要求，该片已下线。</div>`) {
		t.Errorf("notice body missing:\n%s", got)
	}
	if strings.Contains(got, "copyright-jump") || strings.Contains(got, `class="jump"`) {
		t.Errorf("redirect line must be omitted when jump_url is empty:\n%s", got)
	}
	assertNoScript(t, "copyright-no-jump", got)
}

// TestRenderWaitFallback locks the wait_seconds fallback to 3 (v11
// CopyrightNoticeService hard-codes 3).
func TestRenderWaitFallback(t *testing.T) {
	got := render(t, Page{
		SiteName:  "默认站",
		Vod:       Vod{ID: 1, Name: "海贼王"},
		Copyright: Copyright{JumpURL: "/vod/1.html"},
	})
	if !strings.Contains(got, `data-wait="3"`) {
		t.Errorf("data-wait must fall back to 3:\n%s", got)
	}
	if !strings.Contains(got, `<b id="copyright-wait">3</b>`) {
		t.Errorf("countdown must fall back to 3:\n%s", got)
	}

	custom := render(t, Page{
		SiteName:  "默认站",
		Vod:       Vod{ID: 1, Name: "海贼王"},
		Copyright: Copyright{JumpURL: "/vod/1.html", WaitSeconds: 8},
	})
	if !strings.Contains(custom, `data-wait="8"`) || !strings.Contains(custom, `<b id="copyright-wait">8</b>`) {
		t.Errorf("explicit wait_seconds not honored:\n%s", custom)
	}
}

// TestRenderEscapesText locks the contextual escaping of the vod name (title +
// notice body) and the notice text: embedded markup is escaped in both text and
// attribute contexts.
func TestRenderEscapesText(t *testing.T) {
	got := render(t, Page{
		SiteName: `站<名> & "后缀"`,
		Vod:      Vod{ID: 1, Name: `<片名> & "标题"`},
		Copyright: Copyright{
			Notice:  `<notice> & "提示"`,
			JumpURL: "https://example.test/j?q=1&x=2",
		},
	})

	if !strings.Contains(got, "<title>系统提示 - &lt;片名&gt; &amp; &#34;标题&#34; - 站&lt;名&gt; &amp; &#34;后缀&#34;</title>") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="text">【&lt;片名&gt; &amp; &#34;标题&#34;】&lt;notice&gt; &amp; &#34;提示&#34;</div>`) {
		t.Errorf("escaped notice body missing:\n%s", got)
	}
	// The query string's & is escaped to &amp; in the href attribute.
	if !strings.Contains(got, `href="https://example.test/j?q=1&amp;x=2"`) {
		t.Errorf("href attribute not attribute-escaped:\n%s", got)
	}
}

// TestSafeJumpURL locks the v11 safeJumpUrl normalization: http(s) absolute URLs
// and in-site paths are kept; javascript:/data:/protocol-relative/whitespace
// URLs are emptied (so the redirect line is omitted), matching
// CopyrightNoticeService::safeJumpUrl.
func TestSafeJumpURL(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"https://example.test/notice", "https://example.test/notice"},
		{"http://example.test/a", "http://example.test/a"},
		{"HTTPS://EXAMPLE.TEST/A", "HTTPS://EXAMPLE.TEST/A"},
		{"/vod/1.html", "/vod/1.html"},
		{"/", ""},
		{"https://", ""},
		{"", ""},
		{"javascript:alert(1)", ""},
		{"data:text/html,x", ""},
		{"vbscript:x", ""},
		{"//example.com/x", ""},
		{"/a b", ""},
		{"https://x/y z", ""},
		{"http://", ""},
	} {
		if got := safeJumpURL(tc.in); got != tc.want {
			t.Errorf("safeJumpURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestRenderRejectsUnsafeJump locks the template-level gate: an unsafe jump_url
// (javascript:, protocol-relative) is emptied so no redirect line is rendered,
// matching v11 rather than relying on html/template's #ZgotmplZ neutralization.
func TestRenderRejectsUnsafeJump(t *testing.T) {
	for _, bad := range []string{"javascript:alert(1)", "data:text/html,x", "//evil.example/x"} {
		got := render(t, Page{
			SiteName:  "默认站",
			Vod:       Vod{ID: 1, Name: "海贼王"},
			Copyright: Copyright{Notice: "下线", JumpURL: bad},
		})
		if strings.Contains(got, "copyright-jump") {
			t.Errorf("unsafe jump_url %q must not render the redirect line:\n%s", bad, got)
		}
		if strings.Contains(got, "alert(1)") || strings.Contains(got, "evil.example") {
			t.Errorf("unsafe jump_url %q leaked:\n%s", bad, got)
		}
	}
}

// TestRenderLangRouted locks the data-lang-routed attribute and the default-lang
// fallback chain.
func TestRenderLangRouted(t *testing.T) {
	routed := render(t, Page{SiteName: "默认站", Lang: "en", Vod: Vod{ID: 1, Name: "x"}})
	if !strings.Contains(routed, `<html lang="en" data-lang-routed="1">`) {
		t.Errorf("lang-routed attribute missing:\n%s", routed)
	}

	fallback := render(t, Page{SiteName: "默认站", DefaultLang: "zh-Hant", Vod: Vod{ID: 1, Name: "x"}})
	if !strings.Contains(fallback, `<html lang="zh-Hant">`) {
		t.Errorf("default_lang fallback missing:\n%s", fallback)
	}
	if strings.Contains(fallback, "data-lang-routed") {
		t.Errorf("default language must not be lang-routed:\n%s", fallback)
	}
}

// TestRenderErrorPropagation asserts Render surfaces template write errors.
func TestRenderErrorPropagation(t *testing.T) {
	err := Render(failWriter{}, Page{SiteName: "默认站", Vod: Vod{ID: 1, Name: "x"}})
	if err == nil {
		t.Fatal("Render must propagate the writer error, got nil")
	}
	if !strings.Contains(err.Error(), "write boom") {
		t.Errorf("unexpected render error: %v", err)
	}
}

// TestHelpers locks the small model helpers (TitleOr, LangOr, HasLangRouted,
// SafeJumpURL, HasJump, WaitValue, CanonicalOr).
func TestHelpers(t *testing.T) {
	// TitleOr is the unconditional v11 concatenation.
	if got := (Page{Vod: Vod{Name: "海贼王"}}).TitleOr(); got != "系统提示 - 海贼王 - " {
		t.Errorf("TitleOr without site = %q", got)
	}
	if got := (Page{SiteName: "站"}).TitleOr(); got != "系统提示 -  - 站" {
		t.Errorf("TitleOr without name = %q", got)
	}
	if got := (Page{}).LangOr(); got != "zh-Hans" {
		t.Errorf("LangOr default = %q", got)
	}
	if !(Page{Lang: "en"}).HasLangRouted() || (Page{}).HasLangRouted() {
		t.Errorf("HasLangRouted misreports")
	}
	if got := (Page{Canonical: "https://x/vod/1"}).CanonicalOr(); got != "https://x/vod/1" {
		t.Errorf("CanonicalOr pre-resolved = %q", got)
	}
	if got := (Page{Vod: Vod{ID: 7}}).CanonicalOr(); got != "/vod/7" {
		t.Errorf("CanonicalOr fallback = %q", got)
	}
	if got := (Page{Copyright: Copyright{WaitSeconds: 0}}).WaitValue(); got != 3 {
		t.Errorf("WaitValue fallback = %d", got)
	}
	if got := (Page{Copyright: Copyright{WaitSeconds: 9}}).WaitValue(); got != 9 {
		t.Errorf("WaitValue explicit = %d", got)
	}
	if !(Page{Copyright: Copyright{JumpURL: "/vod/1"}}).HasJump() {
		t.Errorf("HasJump must be true for a safe path")
	}
	if (Page{Copyright: Copyright{JumpURL: "javascript:alert(1)"}}).HasJump() {
		t.Errorf("HasJump must be false for an unsafe URL")
	}
	if (Page{}).HasJump() {
		t.Errorf("HasJump must be false with no jump_url")
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the default theme copyright page.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:    "默认站",
		Lang:        "zh-Hans",
		DefaultLang: "zh-Hans",
		Canonical:   "/vod/42",
		Vod:         Vod{ID: 42, Name: "海贼王"},
		Copyright: Copyright{
			Notice:      "应版权方要求，该片已下线。",
			JumpURL:     "/vod/1.html",
			WaitSeconds: 3,
		},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"默认站","lang":"zh-Hans","default_lang":"zh-Hans","canonical":"/vod/42","vod":{"id":42,"name":"海贼王"},"copyright":{"notice":"应版权方要求，该片已下线。","jump_url":"/vod/1.html","wait_seconds":3}}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back Page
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
	b, err := json.Marshal(Page{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(b) != `{"vod":{"id":0,"name":""},"copyright":{}}` {
		t.Errorf("zero marshal contract mismatch:\n got: %s", string(b))
	}
}
