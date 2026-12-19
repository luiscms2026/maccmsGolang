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
	if err := RenderDowner(&sb, p); err != nil {
		t.Fatalf("RenderDowner: %v", err)
	}
	return sb.String()
}

func renderDownerPwd(t *testing.T, p DownerPwdPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderDownerPwd(&sb, p); err != nil {
		t.Fatalf("RenderDownerPwd: %v", err)
	}
	return sb.String()
}

// TestRenderDownerNoJSFirstScreen asserts the downer page is a standalone
// document whose <title>/<strong> are server-rendered and escaped, with no
// <script> dependency at all.
func TestRenderDownerNoJSFirstScreen(t *testing.T) {
	got := renderDowner(t, DownerPage{
		SiteName: `合成 <站> "名" & 详情`,
		Vod:      DownerVod{ID: 1, Name: `合成 <片> "名" & 详情`},
		Episode:  DownerEpisode{NID: 1, Name: "第 1 集", URL: "https://example.test/down.zip"},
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
	if !strings.Contains(got, "<strong>合成 &lt;片&gt; &#34;名&#34; &amp; 详情 第 1 集</strong>") {
		t.Errorf("escaped current-episode label missing:\n%s", got)
	}
	if strings.Contains(got, "<片>") || strings.Contains(got, "<站>") {
		t.Errorf("raw markup was not escaped:\n%s", got)
	}
}

// TestRenderDownerSEO asserts canonical/robots/description render as static
// server-side markup without JavaScript, and that robots defaults to
// noindex,nofollow when unset.
func TestRenderDownerSEO(t *testing.T) {
	got := renderDowner(t, DownerPage{
		SiteName:    "默认站",
		Vod:         DownerVod{ID: 1, Name: "影片"},
		Episode:     DownerEpisode{NID: 1, Name: "第 1 集", URL: "https://example.test/a.zip"},
		Description: "合成描述",
		Canonical:   "https://example.test/vod/downer/1/1/1",
		Robots:      "index,follow",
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

	got = renderDowner(t, DownerPage{SiteName: "默认站", Vod: DownerVod{ID: 1, Name: "影片"}})
	if !strings.Contains(got, `<meta name="robots" content="noindex,nofollow">`) {
		t.Errorf("default noindex,nofollow robots missing:\n%s", got)
	}
	// v11 downer.twig has no meta description; when unset no description tag
	// may appear.
	if strings.Contains(got, `<meta name="description"`) {
		t.Errorf("downer page must not emit a description meta when unset:\n%s", got)
	}
}

// TestDownerDocTitle locks the title fallback: explicit Title wins, otherwise
// "{name} - {episode} - {site}" with the v11 downer.twig always-emitted ` - `
// separators (empty episode still yields the separators, faithful to
// `{{ vod.name }} - {{ episode.name|default(”) }} - {{ site.name }}`).
func TestDownerDocTitle(t *testing.T) {
	cases := []struct {
		name string
		p    DownerPage
		want string
	}{
		{"explicit", DownerPage{Title: "自定义标题", Vod: DownerVod{Name: "片"}, SiteName: "站"}, "自定义标题"},
		{"full", DownerPage{Vod: DownerVod{Name: "片"}, Episode: DownerEpisode{Name: "第 1 集"}, SiteName: "站"}, "片 - 第 1 集 - 站"},
		{"no-episode", DownerPage{Vod: DownerVod{Name: "片"}, SiteName: "站"}, "片 -  - 站"},
		{"name-only", DownerPage{Vod: DownerVod{Name: "片"}}, "片 -  - "},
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
		SiteName: "默认站",
		Vod:      DownerVod{ID: 1, Name: "影片"},
		Source:   DownerSource{SID: 2},
		Episode:  DownerEpisode{NID: 3, Name: "第 3 集", URL: "https://example.test/d/3.zip"},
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
// render with the active episode highlighted.
func TestRenderDownerEpisodeList(t *testing.T) {
	got := renderDowner(t, DownerPage{
		SiteName: "默认站",
		Vod:      DownerVod{ID: 7, Name: "影片"},
		Source: DownerSource{
			SID: 2,
			URLs: []DownerEpisode{
				{NID: 1, Name: "第 1 集"},
				{NID: 3, Name: "第 3 集", URL: "https://example.test/d/3.zip"},
			},
		},
		Episode: DownerEpisode{NID: 3, Name: "第 3 集", URL: "https://example.test/d/3.zip"},
	})

	if !strings.Contains(got, `href="/vod/downer/7/2/1"`) {
		t.Errorf("episode navigation link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/downer/7/2/3" class="active"`) {
		t.Errorf("active episode link missing:\n%s", got)
	}
	if !strings.Contains(got, `<ul class="downer-list">`) {
		t.Errorf("downer episode list missing:\n%s", got)
	}
}

// TestRenderDownerEmptyState asserts the empty placeholder renders when the
// current episode has no download address (missing data), still without JS, and
// that no episode list renders when the line has no urls.
func TestRenderDownerEmptyState(t *testing.T) {
	got := renderDowner(t, DownerPage{SiteName: "默认站", Vod: DownerVod{ID: 1, Name: "影片"}})
	if !strings.Contains(got, "暂无下载地址") {
		t.Errorf("empty placeholder missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, `<ul class="downer-list">`) {
		t.Errorf("empty line must not render an episode list:\n%s", got)
	}

	got = renderDowner(t, DownerPage{SiteName: "默认站", Vod: DownerVod{ID: 1, Name: "影片"}, EmptyText: "地址为空"})
	if !strings.Contains(got, "地址为空") {
		t.Errorf("custom empty text missing:\n%s", got)
	}
}

// TestRenderDownerXSSEscaping asserts the video name is escaped and an unsafe
// download URL scheme is neutralized by html/template.
func TestRenderDownerXSSEscaping(t *testing.T) {
	got := renderDowner(t, DownerPage{
		SiteName: "默认站",
		Vod:      DownerVod{ID: 1, Name: `<script>alert(1)</script>`},
		Episode:  DownerEpisode{NID: 1, Name: "<b>第 1 集</b>", URL: "javascript:alert(1)"},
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

// TestRenderDownerLinkEscaping asserts canonical/download ampersands are
// escaped.
func TestRenderDownerLinkEscaping(t *testing.T) {
	got := renderDowner(t, DownerPage{
		SiteName:  "默认站",
		Vod:       DownerVod{ID: 1, Name: "影片"},
		Episode:   DownerEpisode{NID: 1, Name: "第 1 集", URL: "https://example.test/a?x=1&y=2"},
		Canonical: "https://example.test/vod/downer/1/1/1?a=1&b=2",
	})
	if !strings.Contains(got, `href="https://example.test/vod/downer/1/1/1?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/a?x=1&amp;y=2"`) {
		t.Errorf("ampersand in download href not escaped:\n%s", got)
	}
}

// TestRenderDownerPwd asserts the password wall renders the form action and
// the get-password link / plaintext hint branches, with no JavaScript.
func TestRenderDownerPwd(t *testing.T) {
	got := renderDownerPwd(t, DownerPwdPage{
		SiteName: "默认站",
		Vod:      DownerVod{ID: 9, Name: "影片"},
		Sid:      1, Nid: 2,
		Password: DownerPassword{URL: "https://example.test/getpwd", Text: "合成密码"},
	})

	if !strings.Contains(got, `action="/api/vods/9/down-password"`) {
		t.Errorf("password form action missing:\n%s", got)
	}
	if !strings.Contains(got, `method="post"`) {
		t.Errorf("password form must submit via POST for no-JS first screen:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/getpwd"`) {
		t.Errorf("get-password link missing:\n%s", got)
	}
	if !strings.Contains(got, "密码：</span>合成密码") {
		t.Errorf("plaintext password hint missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>系统提示 - 影片 - 默认站</title>`) {
		t.Errorf("password wall title missing:\n%s", got)
	}
	if !strings.Contains(got, "亲爱的，访问此数据需要密码哦") {
		t.Errorf("password wall hint missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("password wall first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderDownerPwdSEO asserts the password wall renders canonical/description
// meta when provided and defaults robots to noindex,nofollow.
func TestRenderDownerPwdSEO(t *testing.T) {
	got := renderDownerPwd(t, DownerPwdPage{
		SiteName:    "默认站",
		Vod:         DownerVod{ID: 9, Name: "影片"},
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

// TestRenderDownerPwdXSS asserts the plaintext password hint is escaped.
func TestRenderDownerPwdXSS(t *testing.T) {
	got := renderDownerPwd(t, DownerPwdPage{
		SiteName: "默认站",
		Vod:      DownerVod{ID: 9, Name: "影片"},
		Password: DownerPassword{Text: `<script>alert(1)</script>`},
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
	if err := RenderDowner(errWriter{}, DownerPage{Vod: DownerVod{ID: 1, Name: "影片"}}); err == nil {
		t.Fatal("RenderDowner: expected error from failing writer, got nil")
	}
	if err := RenderDownerPwd(errWriter{}, DownerPwdPage{Vod: DownerVod{ID: 9, Name: "影片"}}); err == nil {
		t.Fatal("RenderDownerPwd: expected error from failing writer, got nil")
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
	  "site_name":"默认站",
	  "vod":{"id":7,"name":"影片"},
	  "source":{"sid":2,"urls":[{"nid":1,"name":"第 1 集"},{"nid":3,"name":"第 3 集","url":"https://example.test/d/3.zip"}]},
	  "episode":{"nid":3,"name":"第 3 集","url":"https://example.test/d/3.zip"},
	  "empty_text":"地址为空"
	}`

	var p DownerPage
	if err := json.Unmarshal([]byte(wire), &p); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if p.SiteName != "默认站" || p.Lang != "zh-Hans" {
		t.Errorf("top-level fields not decoded: %+v", p)
	}
	if p.Vod.ID != 7 {
		t.Errorf("vod not decoded: %+v", p.Vod)
	}
	if p.Source.SID != 2 || len(p.Source.URLs) != 2 {
		t.Errorf("source not decoded: %+v", p.Source)
	}
	if p.Episode.NID != 3 || p.Episode.URL != "https://example.test/d/3.zip" {
		t.Errorf("episode not decoded: %+v", p.Episode)
	}
	if p.EmptyText != "地址为空" {
		t.Errorf("empty_text not decoded: %+v", p)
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

// TestDownerPwdPageJSONContract locks the password-wall wire shape.
func TestDownerPwdPageJSONContract(t *testing.T) {
	const wire = `{
	  "title":"系统提示 - 影片 - 默认站",
	  "canonical":"https://example.test/vod/downer/9/1/2",
	  "robots":"noindex,nofollow",
	  "lang":"zh-Hans",
	  "site_name":"默认站",
	  "vod":{"id":9,"name":"影片"},
	  "sid":1,
	  "nid":2,
	  "password":{"url":"https://example.test/getpwd","text":"合成密码"}
	}`

	var p DownerPwdPage
	if err := json.Unmarshal([]byte(wire), &p); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if p.Vod.ID != 9 || p.Sid != 1 || p.Nid != 2 {
		t.Errorf("pwd page not decoded: %+v", p)
	}
	if p.Password.URL != "https://example.test/getpwd" || p.Password.Text != "合成密码" {
		t.Errorf("password not decoded: %+v", p.Password)
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back DownerPwdPage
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
// the render embed glob includes templates/default/down/*.html.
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
