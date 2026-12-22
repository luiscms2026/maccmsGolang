package down

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func renderDowner(t *testing.T, p DownerPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

func renderPwd(t *testing.T, p DownerPwdPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderPwd(&sb, p); err != nil {
		t.Fatalf("RenderPwd: %v", err)
	}
	return sb.String()
}

// TestRenderDownerNoJSFirstScreen asserts the downer page is a standalone
// document whose <title>/<h1> are server-rendered and escaped, and whose first
// screen contains no <script>.
func TestRenderDownerNoJSFirstScreen(t *testing.T) {
	got := renderDowner(t, DownerPage{
		SiteName: `合成 <站> "名" & 详情`,
		Vod:      Vod{ID: 1, Name: `合成 <片> "名" & 详情`, Pic: "/img/1.jpg"},
		Episode:  Episode{NID: 1, Name: "第 1 集", URL: "https://example.test/down.zip"},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const title = `合成 &lt;片&gt; &#34;名&#34; &amp; 详情 - 第 1 集 - 合成 &lt;站&gt; &#34;名&#34; &amp; 详情`
	if !strings.Contains(got, "<title>"+title+"</title>") {
		t.Errorf("escaped document title missing:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-detail__title\">合成 &lt;片&gt; &#34;名&#34; &amp; 详情</h1>") {
		t.Errorf("escaped heading missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<片>") || strings.Contains(got, "<站>") {
		t.Errorf("raw markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
}

// TestRenderDownerSEO asserts canonical/robots/description/hreflang render as
// static server-side markup without JavaScript, and that robots defaults to
// noindex,nofollow when unset.
func TestRenderDownerSEO(t *testing.T) {
	got := renderDowner(t, DownerPage{
		SiteName:    "看剧站",
		Vod:         Vod{ID: 1, Name: "影片"},
		Episode:     Episode{NID: 1, Name: "第 1 集", URL: "https://example.test/a.zip"},
		Description: "合成描述",
		Canonical:   "https://example.test/vod/downer/1/1/1",
		Robots:      "index,follow",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/vod/downer/1/1/1"}, {Lang: "en", Href: "/en/vod/downer/1/1/1"}},
	})

	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/vod/downer/1/1/1"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/vod/downer/1/1/1">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/vod/downer/1/1/1">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}

	// Default robots when unset.
	got = renderDowner(t, DownerPage{SiteName: "看剧站", Vod: Vod{ID: 1, Name: "影片"}})
	if !strings.Contains(got, `<meta name="robots" content="noindex,nofollow">`) {
		t.Errorf("default noindex,nofollow robots missing:\n%s", got)
	}
}

// TestRenderBackHrefNoJS locks the no-JS back control: both the ok state and
// the password wall must emit the server-side /vod back link and must never
// emit an executable javascript: URL (the previous review's P1).
func TestRenderBackHrefNoJS(t *testing.T) {
	ok := renderDowner(t, DownerPage{SiteName: "看剧站", Vod: Vod{ID: 1, Name: "影片"}})
	if !strings.Contains(ok, `<a class="k-page__back" href="/vod"`) {
		t.Errorf("ok-state back link not /vod:\n%s", ok)
	}
	if strings.Contains(ok, "javascript:") {
		t.Errorf("ok-state back link emits javascript: URL:\n%s", ok)
	}

	pwd := renderPwd(t, DownerPwdPage{SiteName: "看剧站", Vod: Vod{ID: 9, Name: "影片"}})
	if !strings.Contains(pwd, `<a class="k-page__back" href="/vod"`) {
		t.Errorf("pwd-state back link not /vod:\n%s", pwd)
	}
	if strings.Contains(pwd, "javascript:") {
		t.Errorf("pwd-state back link emits javascript: URL:\n%s", pwd)
	}
}

// TestDownerDocTitle locks the title fallback chain: explicit Title wins,
// otherwise "{name} - {episode} - {site}", dropping empty parts.
func TestDownerDocTitle(t *testing.T) {
	cases := []struct {
		name string
		p    DownerPage
		want string
	}{
		{"explicit", DownerPage{Title: "自定义标题", Vod: Vod{Name: "片"}, SiteName: "站"}, "自定义标题"},
		{"full", DownerPage{Vod: Vod{Name: "片"}, Episode: Episode{Name: "第 1 集"}, SiteName: "站"}, "片 - 第 1 集 - 站"},
		{"no-episode", DownerPage{Vod: Vod{Name: "片"}, SiteName: "站"}, "片 - 站"},
		{"name-only", DownerPage{Vod: Vod{Name: "片"}}, "片"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocTitle(); got != c.want {
				t.Errorf("DocTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestRenderDownerCurrent asserts the current episode's download address is
// server-rendered into the downloader URL anchor.
func TestRenderDownerCurrent(t *testing.T) {
	got := renderDowner(t, DownerPage{
		SiteName: "看剧站",
		Vod:      Vod{ID: 1, Name: "影片"},
		Source:   Source{SID: 2, Flag: "qiyi"},
		Episode:  Episode{NID: 3, Name: "第 3 集", URL: "https://example.test/d/3.zip"},
	})

	if !strings.Contains(got, `<a id="downer-url" href="https://example.test/d/3.zip"`) {
		t.Errorf("current download address missing:\n%s", got)
	}
	if !strings.Contains(got, `>https://example.test/d/3.zip</a>`) {
		t.Errorf("current download address text missing:\n%s", got)
	}
	if !strings.Contains(got, "影片 第 3 集") {
		t.Errorf("current episode label missing:\n%s", got)
	}
}

// TestRenderDownerEpisodeList asserts the same-line episode navigation links
// render with the active episode highlighted and the show_name fallback.
func TestRenderDownerEpisodeList(t *testing.T) {
	got := renderDowner(t, DownerPage{
		SiteName: "看剧站",
		Vod:      Vod{ID: 7, Name: "影片"},
		Source: Source{
			SID:      2,
			Flag:     "qiyi",
			ShowName: "奇艺线路",
			URLs: []Episode{
				{NID: 1, Name: "第 1 集"},
				{NID: 3, Name: "第 3 集", URL: "https://example.test/d/3.zip"},
			},
		},
		Episode: Episode{NID: 3, Name: "第 3 集", URL: "https://example.test/d/3.zip"},
	})

	if !strings.Contains(got, `href="/vod/downer/7/2/1"`) {
		t.Errorf("episode navigation link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/downer/7/2/3" class="active"`) {
		t.Errorf("active episode link missing:\n%s", got)
	}
	if !strings.Contains(got, "奇艺线路") {
		t.Errorf("show_name line label missing:\n%s", got)
	}

	// ShowName empty → falls back to Flag.
	got = renderDowner(t, DownerPage{
		SiteName: "看剧站",
		Vod:      Vod{ID: 7, Name: "影片"},
		Source:   Source{SID: 2, Flag: "qiyi", URLs: []Episode{{NID: 1, Name: "第 1 集"}}},
		Episode:  Episode{NID: 1, Name: "第 1 集", URL: "https://example.test/d/1.zip"},
	})
	if !strings.Contains(got, "qiyi") {
		t.Errorf("flag fallback line label missing:\n%s", got)
	}
}

// TestRenderDownerEmptyState asserts the empty placeholder renders when the
// current episode has no download address (missing data), still without JS.
func TestRenderDownerEmptyState(t *testing.T) {
	got := renderDowner(t, DownerPage{SiteName: "看剧站", Vod: Vod{ID: 1, Name: "影片"}})
	if !strings.Contains(got, "暂无内容") {
		t.Errorf("empty placeholder missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}

	got = renderDowner(t, DownerPage{SiteName: "看剧站", Vod: Vod{ID: 1, Name: "影片"}, EmptyText: "暂无下载地址"})
	if !strings.Contains(got, "暂无下载地址") {
		t.Errorf("custom empty text missing:\n%s", got)
	}
}

// TestRenderDownerXSSEscaping asserts the video name is escaped and an unsafe
// download URL scheme is neutralized by html/template.
func TestRenderDownerXSSEscaping(t *testing.T) {
	got := renderDowner(t, DownerPage{
		SiteName: "看剧站",
		Vod:      Vod{ID: 1, Name: `<script>alert(1)</script>`, Pic: `/img/"x".jpg`},
		Episode:  Episode{NID: 1, Name: "<b>第 1 集</b>", URL: "javascript:alert(1)"},
	})

	if strings.Contains(got, "<script>alert(1)</script>") {
		t.Errorf("vod name markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("escaped vod name missing:\n%s", got)
	}
	if strings.Contains(got, `href="javascript:`) {
		t.Errorf("unsafe URL scheme emitted verbatim in href:\n%s", got)
	}
	if !strings.Contains(got, `href="#ZgotmplZ"`) {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderDownerLinkEscaping asserts canonical ampersands are escaped.
func TestRenderDownerLinkEscaping(t *testing.T) {
	got := renderDowner(t, DownerPage{
		SiteName:  "看剧站",
		Vod:       Vod{ID: 1, Name: "影片"},
		Episode:   Episode{NID: 1, Name: "第 1 集", URL: "https://example.test/a?x=1&y=2"},
		Canonical: "https://example.test/vod/downer/1/1/1?a=1&b=2",
	})
	if !strings.Contains(got, `href="https://example.test/vod/downer/1/1/1?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/a?x=1&amp;y=2"`) {
		t.Errorf("ampersand in download href not escaped:\n%s", got)
	}
}

// TestRenderDownerMetaLine locks the "year · area" meta derivation and the
// remarks badge.
func TestRenderDownerMetaLine(t *testing.T) {
	got := renderDowner(t, DownerPage{
		SiteName: "看剧站",
		Vod:      Vod{ID: 1, Name: "影片", Year: "2024", Area: "大陆", Remarks: "更新至 12 集"},
		Episode:  Episode{NID: 1, Name: "第 1 集", URL: "https://example.test/a.zip"},
	})
	if !strings.Contains(got, "2024 · 大陆") {
		t.Errorf("year · area meta missing:\n%s", got)
	}
	if !strings.Contains(got, ">更新至 12 集<") {
		t.Errorf("remarks badge missing:\n%s", got)
	}
}

// TestRenderPwd asserts the password wall renders the form action and the
// get-password link / plaintext hint branches.
func TestRenderPwd(t *testing.T) {
	got := renderPwd(t, DownerPwdPage{
		SiteName: "看剧站",
		Vod:      Vod{ID: 9, Name: "影片"},
		Sid:      1, Nid: 2,
		Password: Password{URL: "https://example.test/getpwd", Text: "合成密码"},
	})

	if !strings.Contains(got, `action="/api/vods/9/down-password"`) {
		t.Errorf("password form action missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/getpwd"`) {
		t.Errorf("get-password link missing:\n%s", got)
	}
	if !strings.Contains(got, "密码：合成密码") {
		t.Errorf("plaintext password hint missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>系统提示 - 影片 - 看剧站</title>`) {
		t.Errorf("password wall title missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("password wall first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderPwdSEO asserts the password wall renders canonical/description
// meta when provided and defaults robots to noindex,nofollow.
func TestRenderPwdSEO(t *testing.T) {
	got := renderPwd(t, DownerPwdPage{
		SiteName:    "看剧站",
		Vod:         Vod{ID: 9, Name: "影片"},
		Description: "下载密码提示",
		Canonical:   "https://example.test/vod/downer/9/1/2",
	})
	if !strings.Contains(got, `<meta name="description" content="下载密码提示">`) {
		t.Errorf("password wall description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/vod/downer/9/1/2"`) {
		t.Errorf("password wall canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex,nofollow">`) {
		t.Errorf("password wall default robots missing:\n%s", got)
	}
}

// TestRenderPwdXSS asserts the plaintext password hint is escaped.
func TestRenderPwdXSS(t *testing.T) {
	got := renderPwd(t, DownerPwdPage{
		SiteName: "看剧站",
		Vod:      Vod{ID: 9, Name: "影片"},
		Password: Password{Text: `<script>alert(1)</script>`},
	})
	if strings.Contains(got, "<script>alert(1)</script>") {
		t.Errorf("password hint markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("escaped password hint missing:\n%s", got)
	}
}

// errWriter always fails, to prove render errors propagate instead of being
// swallowed (error-state regression guard).
type errWriter struct{}

func (errWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

// TestRenderErrorPropagation asserts both entrypoints surface the underlying
// template execution error instead of swallowing it.
func TestRenderErrorPropagation(t *testing.T) {
	if err := Render(errWriter{}, DownerPage{Vod: Vod{ID: 1, Name: "影片"}}); err == nil {
		t.Fatal("Render: expected error from failing writer, got nil")
	}
	if err := RenderPwd(errWriter{}, DownerPwdPage{Vod: Vod{ID: 9, Name: "影片"}}); err == nil {
		t.Fatal("RenderPwd: expected error from failing writer, got nil")
	}
}

// TestDownerPageJSONContract locks the wire shape the internal page API must
// produce and that a legal response round-trips through the model unchanged.
func TestDownerPageJSONContract(t *testing.T) {
	const wire = `{
	  "title":"影片下载",
	  "description":"示例描述",
	  "canonical":"https://example.test/vod/downer/7/2/3",
	  "robots":"noindex,nofollow",
	  "lang":"zh-Hans",
	  "site_name":"看剧站",
	  "alternates":[{"lang":"zh-Hans","href":"/vod/downer/7/2/3"}],
	  "vod":{"id":7,"name":"影片","pic":"/img/7.jpg","year":"2024","area":"大陆"},
	  "source":{"sid":2,"flag":"qiyi","show_name":"奇艺线路","urls":[{"nid":1,"name":"第 1 集"},{"nid":3,"name":"第 3 集","url":"https://example.test/d/3.zip"}]},
	  "episode":{"nid":3,"name":"第 3 集","url":"https://example.test/d/3.zip"},
	  "empty_text":"暂无下载地址"
	}`

	var p DownerPage
	if err := json.Unmarshal([]byte(wire), &p); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if p.SiteName != "看剧站" || p.Lang != "zh-Hans" {
		t.Errorf("top-level fields not decoded: %+v", p)
	}
	if p.Vod.ID != 7 || p.Vod.Area != "大陆" {
		t.Errorf("vod not decoded: %+v", p.Vod)
	}
	if p.Source.SID != 2 || p.Source.ShowName != "奇艺线路" || len(p.Source.URLs) != 2 {
		t.Errorf("source not decoded: %+v", p.Source)
	}
	if p.Episode.NID != 3 || p.Episode.URL != "https://example.test/d/3.zip" {
		t.Errorf("episode not decoded: %+v", p.Episode)
	}
	if len(p.Alternates) != 1 || p.Alternates[0].Lang != "zh-Hans" {
		t.Errorf("alternates not decoded: %+v", p.Alternates)
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back DownerPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal round-trip: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestDownerPageTemplateNames locks the lookup names: ParseFS names each
// template by its base name ("downer.html" / "downer_pwd.html"), which are the
// exact values the internal page API must return in page.Model.Template once
// the render embed glob includes templates/kanju/down/*.html.
func TestDownerPageTemplateNames(t *testing.T) {
	if downerTmpl.Name() != "downer.html" {
		t.Errorf("downer template base name = %q, want %q", downerTmpl.Name(), "downer.html")
	}
	if downerTmpl.Lookup("downer.html") == nil {
		t.Errorf("Lookup(%q) is nil", "downer.html")
	}
	if downerPwdTmpl.Name() != "downer_pwd.html" {
		t.Errorf("downer_pwd template base name = %q, want %q", downerPwdTmpl.Name(), "downer_pwd.html")
	}
	if downerPwdTmpl.Lookup("downer_pwd.html") == nil {
		t.Errorf("Lookup(%q) is nil", "downer_pwd.html")
	}
}
