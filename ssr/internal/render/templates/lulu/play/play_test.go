package play

import (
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

// TestRenderPlayNoJSFirstScreen locks the play shell: standalone HTML, the
// player mount, the 线路 episodes, no <script>.
func TestRenderPlayNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		Title:     "三体 - 噜噜视频",
		Canonical: "https://example.test/play/1/1/1",
		Robots:    "index,follow",
		Lang:      "zh-Hans",
		Vod:       Vod{ID: 1, Name: "三体", Pic: "https://example.test/p/1.jpg"},
		TypeName:  "科幻",
		SID:       1,
		NID:       1,
		Episodes: []Episode{
			{NID: 1, Name: "第1集", Href: "/play/1/1/1.html"},
			{NID: 2, Name: "第2集", Href: "/play/1/1/2.html"},
		},
		Related: []RelatedCard{{ID: 2, Name: "流浪地球", Href: "/play/2/1/1.html", Pic: "/p/2.jpg"}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<title>三体 - 噜噜视频</title>`,
		`<link rel="canonical" href="https://example.test/play/1/1/1">`,
		`三体`,
		`第1集`,
		`第2集`,
		`接着看`,
		`流浪地球`,
		`data-k-play`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in play HTML:\n%s", want, got)
		}
	}
}

// TestRenderPlayLockedGate locks the unlock gate for a locked points gate.
func TestRenderPlayLockedGate(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Vod:      Vod{ID: 1, Name: "三体"},
		SID:      1,
		NID:      1,
		Gate:     Gate{State: "locked", Reason: "points", Points: 100},
	})

	if !strings.Contains(got, "lulu-gate") {
		t.Errorf("locked play must render the gate:\n%s", got)
	}
	if !strings.Contains(got, "积分") || !strings.Contains(got, "解锁") {
		t.Errorf("points gate must show 积分/解锁:\n%s", got)
	}
}

// TestRenderPlayEscapes asserts the vod name and episode names are escaped.
func TestRenderPlayEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Vod:      Vod{ID: 1, Name: `三体 <剧> "名" & 详情`},
		SID:      1,
		NID:      1,
		Episodes: []Episode{
			{NID: 1, Name: `第1集 <危险>`, Href: "/play/1/1/1.html"},
			{NID: 2, Name: "第2集", Href: "/play/1/1/2.html"},
		},
	})

	if !strings.Contains(got, "三体 &lt;剧&gt; &#34;名&#34; &amp; 详情") {
		t.Errorf("escaped vod name missing:\n%s", got)
	}
	if !strings.Contains(got, "第1集 &lt;危险&gt;") {
		t.Errorf("escaped episode name missing:\n%s", got)
	}
}

// TestRenderPlayErrorState locks the role=alert error branch.
func TestRenderPlayErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Vod:      Vod{ID: 1, Name: "三体"},
		Error:    "播放失败，请稍后重试",
	})

	if !strings.Contains(got, `role="alert"`) {
		t.Errorf("error state missing:\n%s", got)
	}
	if !strings.Contains(got, "播放失败，请稍后重试") {
		t.Errorf("error message missing:\n%s", got)
	}
}
