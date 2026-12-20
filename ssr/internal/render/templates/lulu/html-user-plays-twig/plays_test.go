package userplays

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func renderPage(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderList asserts the populated /user/plays first screen renders the
// compact member shell, the HISTORY page header, the clear tool and one 继续观看
// <a> per record, with the document title, lang and stylesheet, no JavaScript
// and no canonical link (G08).
func TestRenderList(t *testing.T) {
	got := renderPage(t, Page{
		SiteName: "噜噜视频",
		List: []Row{
			{Data: Data{Link: "/play/42-1-1.html", Name: "示例影片"}, UlogTime: 1797741296},
			{Data: Data{Link: "/art/7/3", Name: "示例小说"}},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "canonical") {
		t.Errorf("member page emitted a canonical reference:\n%s", got)
	}

	if !strings.Contains(got, `<title>播放历史 - 噜噜视频</title>`) {
		t.Errorf("resolved document title missing:\n%s", got)
	}
	if !strings.Contains(got, `lang="zh-Hans"`) {
		t.Errorf("document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="stylesheet" href="/theme/lulu/asset/css/lulu-mine.css?v=1794762903">`) {
		t.Errorf("page_css stylesheet missing:\n%s", got)
	}

	for _, want := range []string{
		`class="mine-shell-header" data-mine-compact-bar`,
		`href="/user/index"`, "返回上一层",
		`class="site-header__compact-title">观看记录</strong>`,
		`data-k-theme-toggle`, "切换主题",
		"HISTORY", "<h1>观看记录</h1>", "当前设备账号的服务端视频播放记录",
		`data-k-hist-clear="4"`, "清空",
		`aria-label="账号观看记录"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("shell marker %q missing:\n%s", want, got)
		}
	}

	if !strings.Contains(got, `<a href="/play/42-1-1.html">`) {
		t.Errorf("first row link missing:\n%s", got)
	}
	if !strings.Contains(got, "示例影片") || !strings.Contains(got, "示例小说") {
		t.Errorf("row titles missing:\n%s", got)
	}
	if !strings.Contains(got, "2026-12-20 12:34") {
		t.Errorf("row timestamp not formatted:\n%s", got)
	}
	if !strings.Contains(got, "—") {
		t.Errorf("zero timestamp must render em dash:\n%s", got)
	}
	if !strings.Contains(got, "继续观看") {
		t.Errorf("continue action missing:\n%s", got)
	}
}

// TestRenderEmpty asserts the guest/empty state renders 暂无观看记录 and the
// sync hint, and does not render the clear tool or the list.
func TestRenderEmpty(t *testing.T) {
	got := renderPage(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `<title>播放历史 - 噜噜视频</title>`) {
		t.Errorf("document title missing:\n%s", got)
	}
	if !strings.Contains(got, "暂无观看记录") {
		t.Errorf("empty-state title missing:\n%s", got)
	}
	if !strings.Contains(got, "播放视频后，记录会自动同步到当前账号。") {
		t.Errorf("empty-state description missing:\n%s", got)
	}
	if strings.Contains(got, `data-k-hist-clear="4"`) {
		t.Errorf("empty state must not render the clear tool:\n%s", got)
	}
	if strings.Contains(got, `<ul class="video-history-page__list"`) {
		t.Errorf("empty state must not render the list:\n%s", got)
	}
	if strings.Contains(got, "继续观看") {
		t.Errorf("empty state must not render a continue action:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderEscaping asserts member-controlled strings are contextually escaped
// and unsafe URL schemes are neutralized by html/template.
func TestRenderEscaping(t *testing.T) {
	got := renderPage(t, Page{
		Title: `合成 <title> "标题" & 详情`,
		List: []Row{
			{Data: Data{Link: "javascript:alert(1)", Name: `<script>alert(2)</script>`}, UlogTime: 1797741296},
		},
	})

	if strings.Contains(got, "<script") {
		t.Errorf("user content injected a script tag:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	if !strings.Contains(got, `&lt;script&gt;alert(2)&lt;/script&gt;`) {
		t.Errorf("row name not escaped:\n%s", got)
	}
	// The escaped explicit title appears in <title>.
	if !strings.Contains(got, "合成 &lt;title&gt; &#34;标题&#34; &amp; 详情") {
		t.Errorf("escaped title missing:\n%s", got)
	}
}

// TestRenderSiteNameEscaping asserts the fallback title (member_plays - site)
// escapes the site name in the <title> context.
func TestRenderSiteNameEscaping(t *testing.T) {
	got := renderPage(t, Page{SiteName: `噜噜 <b>视频</b> & "伙伴"`})

	if strings.Contains(got, "<b>视频</b>") {
		t.Errorf("site name markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "播放历史 - 噜噜 &lt;b&gt;视频&lt;/b&gt; &amp; &#34;伙伴&#34;") {
		t.Errorf("escaped site name missing in fallback title:\n%s", got)
	}
}

// TestRenderFallbacks asserts the empty link/name fall back to "#" and 未知影片.
func TestRenderFallbacks(t *testing.T) {
	got := renderPage(t, Page{List: []Row{{}}})

	if !strings.Contains(got, `<a href="#">`) {
		t.Errorf("empty link must fall back to #:\n%s", got)
	}
	if !strings.Contains(got, "未知影片") {
		t.Errorf("empty name must fall back to 未知影片:\n%s", got)
	}
}

// TestTimeLabel locks the v11 timestamp formatting (Asia/Shanghai, no DST) and
// the em-dash fallback for non-positive timestamps.
func TestTimeLabel(t *testing.T) {
	cases := []struct {
		name string
		ts   int64
		want string
	}{
		{"zero", 0, "—"},
		{"negative", -1, "—"},
		{"positive", 1797741296, "2026-12-20 12:34"},
	}
	for _, tc := range cases {
		if got := (Row{UlogTime: tc.ts}).TimeLabel(); got != tc.want {
			t.Errorf("%s: TimeLabel = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestDocTitleFallback locks the document-title composition: an explicit Title
// wins, otherwise "{member_plays} - {SiteName}".
func TestDocTitleFallback(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"default", Page{SiteName: "噜噜视频"}, "播放历史 - 噜噜视频"},
		{"explicit", Page{SiteName: "噜噜视频", Title: "显式标题"}, "显式标题"},
		{"no-site", Page{}, "播放历史"},
	}
	for _, tc := range cases {
		if got := tc.p.DocTitle(); got != tc.want {
			t.Errorf("%s: DocTitle = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestLangAttrFallback locks the html lang default.
func TestLangAttrFallback(t *testing.T) {
	if got := (Page{}).LangAttr(); got != "zh-Hans" {
		t.Errorf("empty LangAttr = %q, want zh-Hans", got)
	}
	if got := (Page{Lang: "en"}).LangAttr(); got != "en" {
		t.Errorf("explicit LangAttr = %q, want en", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce:
// exact field names, declaration order and omitempty behaviour.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName: "噜噜视频",
		Title:    "播放历史",
		Lang:     "zh-Hans",
		List: []Row{
			{Data: Data{Link: "/play/42-1-1.html", Name: "示例影片"}, UlogTime: 1797741296},
			{},
		},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"噜噜视频","title":"播放历史","lang":"zh-Hans","list":[{"data":{"link":"/play/42-1-1.html","name":"示例影片"},"ulog_time":1797741296},{"data":{}}]}`
	if string(b) != want {
		t.Errorf("Page marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestPageJSONMinimalContract locks the guest/empty wire shape: no list field.
func TestPageJSONMinimalContract(t *testing.T) {
	p := Page{SiteName: "噜噜视频"}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"噜噜视频"}`
	if string(b) != want {
		t.Errorf("minimal Page marshal mismatch:\n got: %s\nwant: %s", b, want)
	}
}

// TestNoCanonicalAcrossStates asserts the member page is structurally unable to
// emit a canonical link in both the populated and empty states (G08).
func TestNoCanonicalAcrossStates(t *testing.T) {
	renders := map[string]string{
		"list":  renderPage(t, Page{SiteName: "噜噜视频", List: []Row{{Data: Data{Name: "a", Link: "/x"}}}}),
		"empty": renderPage(t, Page{SiteName: "噜噜视频"}),
	}
	for name, got := range renders {
		if strings.Contains(got, "canonical") {
			t.Errorf("%s page emitted a canonical reference:\n%s", name, got)
		}
		if strings.Contains(strings.ToLower(got), "<script") {
			t.Errorf("%s page must not depend on JavaScript:\n%s", name, got)
		}
	}
}
