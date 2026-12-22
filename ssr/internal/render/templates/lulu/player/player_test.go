package player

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

// TestRenderPlayerNoJSFirstScreen locks the standalone player shell: standalone
// HTML, player mount, social meta, no <script>.
func TestRenderPlayerNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		Canonical: "https://example.test/vod/player/1/1/1",
		Lang:      "zh-Hans",
		Vod:       Vod{ID: 1, Name: "三体", Pic: "https://example.test/p/1.jpg"},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<link rel="canonical" href="https://example.test/vod/player/1/1/1">`,
		`<meta property="og:type" content="video.other">`,
		`<meta property="og:title" content="三体">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in player HTML:\n%s", want, got)
		}
	}
}

// TestRenderPlayerNoSocialMeta locks the absence of social cards without a vod.
func TestRenderPlayerNoSocialMeta(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if strings.Contains(got, "og:") || strings.Contains(got, "twitter:") {
		t.Errorf("player without a vod must not emit social meta:\n%s", got)
	}
}

// TestRenderPlayerEscapes asserts the vod name is escaped in social meta.
func TestRenderPlayerEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Vod:      Vod{ID: 1, Name: `三体 <剧> "名" & 详情`},
	})

	if strings.Contains(got, "<剧>") {
		t.Errorf("raw markup in vod name was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "三体 &lt;剧&gt;") {
		t.Errorf("escaped vod name missing from og:title:\n%s", got)
	}
}
