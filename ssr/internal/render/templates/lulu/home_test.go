package lulu

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p HomePage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderHomeNoJSFirstScreen asserts the lulu homepage first screen is a
// standalone HTML document whose title, SEO metadata and section rails are
// served server-side, without any <script> dependency.
func TestRenderHomeNoJSFirstScreen(t *testing.T) {
	got := render(t, HomePage{
		SiteName:    "噜噜视频",
		Title:       `合成 <首页> "标题" & 详情`,
		Description: "合成描述",
		Canonical:   "https://example.test/",
		Robots:      "index,follow",
		Channels:    []NavItem{{Name: "电影", Href: "/type/1"}},
		Sections: []Section{
			{Title: "正在热播", MoreHref: "/label/rank", Items: []Item{{Title: "第一集", URL: "/vod/1.html"}}},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;首页&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, "噜噜视频") {
		t.Errorf("site name missing from brand:\n%s", got)
	}
	if !strings.Contains(got, "<h2 class=\"lulu-sec__title\">正在热播</h2>") {
		t.Errorf("section title missing:\n%s", got)
	}
}

// TestRenderHomeEscapesContent asserts section items are escaped and unsafe URL
// schemes are neutralized by html/template's contextual URL filtering.
func TestRenderHomeEscapesContent(t *testing.T) {
	got := render(t, HomePage{
		SiteName: "噜噜视频",
		Sections: []Section{
			{Title: "短剧", Items: []Item{
				{Title: "第一集 <b>危险</b>", URL: "/vod/1.html"},
				{Title: "第二集 & 续集", URL: "/vod/2?x=1&y=2"},
				{Title: "危险协议", URL: "javascript:alert(1)"},
			}},
		},
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一集 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped item title missing:\n%s", got)
	}
	if !strings.Contains(got, "第二集 &amp; 续集") {
		t.Errorf("ampersand in item title not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/2?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme was emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestLiveNavSwitch locks the 直播 navigation switch semantics (issue #2322):
// the entry appears in both the header channel nav and the bottom tabbar when
// enabled (explicitly or by default), and disappears entirely when disabled.
// /live and /live/:id routability is out of scope here — only the entry's
// visibility is rendered.
func TestLiveNavSwitch(t *testing.T) {
	const liveHref = `href="/live"`

	checkEnabled := func(t *testing.T, got string) {
		t.Helper()
		if n := strings.Count(got, liveHref); n != 2 {
			t.Errorf("enabled LiveEnabled must show 2 live entries (header+tabbar), got %d:\n%s", n, got)
		}
		if !strings.Contains(got, `data-k-nav="live"`) {
			t.Errorf("enabled LiveEnabled must render the live tabbar hook:\n%s", got)
		}
		if !strings.Contains(got, "k-tabbar--live") {
			t.Errorf("enabled LiveEnabled must mark the tabbar k-tabbar--live:\n%s", got)
		}
	}

	t.Run("default-nil-shows", func(t *testing.T) {
		got := render(t, HomePage{SiteName: "噜噜视频"})
		checkEnabled(t, got)
	})

	t.Run("explicit-true-shows", func(t *testing.T) {
		got := render(t, HomePage{SiteName: "噜噜视频", LiveEnabled: LiveOn()})
		checkEnabled(t, got)
	})

	t.Run("explicit-false-hides", func(t *testing.T) {
		got := render(t, HomePage{SiteName: "噜噜视频", LiveEnabled: LiveOff()})
		if strings.Contains(got, liveHref) {
			t.Errorf("LiveEnabled=false must hide every live entry:\n%s", got)
		}
		if strings.Contains(got, "直播") {
			t.Errorf("LiveEnabled=false must not render the 直播 label:\n%s", got)
		}
		if strings.Contains(got, `data-k-nav="live"`) {
			t.Errorf("LiveEnabled=false must not render the live tabbar hook:\n%s", got)
		}
		if strings.Contains(got, "k-tabbar--live") {
			t.Errorf("LiveEnabled=false must not mark the tabbar k-tabbar--live:\n%s", got)
		}
	})
}

// TestRenderHomeEmptySectionFallback asserts an itemless rail renders the
// server-side placeholder instead of an empty list.
func TestRenderHomeEmptySectionFallback(t *testing.T) {
	got := render(t, HomePage{
		SiteName: "噜噜视频",
		Sections: []Section{
			{Title: "今日更新"},
			{Title: "剧集", MoreHref: "/series", Items: []Item{{Title: "第一集", URL: "/vod/1.html"}}},
		},
	})

	if !strings.Contains(got, "暂无内容") {
		t.Errorf("empty-section placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `class="lulu-sec__more" href="/series"`) {
		t.Errorf("more link missing:\n%s", got)
	}
}

// TestHomePageJSONContract locks the wire shape the internal page API must
// produce for the lulu homepage: exact field names, declaration order and the
// resolved live_enabled boolean.
func TestHomePageJSONContract(t *testing.T) {
	live := true
	p := HomePage{
		SiteName:    "噜噜视频",
		Title:       "首页",
		Description: "示例描述",
		Canonical:   "https://example.test/",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		LiveEnabled: &live,
		Channels:    []NavItem{{Name: "电影", Href: "/type/1"}},
		Sections: []Section{
			{Title: "正在热播", MoreHref: "/label/rank", Items: []Item{{Title: "第一集", URL: "/vod/1.html"}}},
		},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"噜噜视频","title":"首页","description":"示例描述","canonical":"https://example.test/","robots":"index,follow","lang":"zh-Hans","live_enabled":true,"channels":[{"name":"电影","href":"/type/1"}],"sections":[{"title":"正在热播","more_href":"/label/rank","items":[{"title":"第一集","url":"/vod/1.html"}]}]}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back HomePage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestHomePageJSONLiveDefaultOmitted locks the default: an unset live switch is
// omitted from the wire, decodes to nil, and still resolves to "shown" via
// LiveShown — the faithful translation of v11's live_enabled default of true.
func TestHomePageJSONLiveDefaultOmitted(t *testing.T) {
	p := HomePage{SiteName: "噜噜视频"}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "live_enabled") {
		t.Errorf("nil LiveEnabled must be omitted, got: %s", b)
	}

	var back HomePage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.LiveEnabled != nil {
		t.Errorf("unmarshaled live_enabled should be nil, got %v", back.LiveEnabled)
	}
	if !back.LiveShown() {
		t.Errorf("default (nil) LiveEnabled must show the live entry")
	}
}
