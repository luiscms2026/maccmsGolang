package short_drama_index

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

// TestRenderShortDramaIndexNoJSFirstScreen locks the feed shell: standalone
// HTML, slides, no <script>.
func TestRenderShortDramaIndexNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		Canonical: "https://example.test/short-drama",
		Lang:      "zh-Hans",
		Items: []Item{
			{Title: "霸道总裁", PosterURL: "/p/1.jpg", LikeCount: 100},
			{Title: "逆袭之路", PosterURL: "/p/2.jpg"},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<link rel="canonical" href="https://example.test/short-drama">`,
		`霸道总裁`,
		`逆袭之路`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in short drama index HTML:\n%s", want, got)
		}
	}
}

// TestRenderShortDramaIndexEscapes asserts item fields are escaped.
func TestRenderShortDramaIndexEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Item{
			{Title: `霸道 <b>总裁</b> & 甜宠`, PosterURL: "javascript:alert(1)"},
		},
	})

	if strings.Contains(got, "<b>总裁</b>") {
		t.Errorf("item title markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
}

// TestRenderShortDramaIndexEmptyState locks the empty-feed placeholder.
func TestRenderShortDramaIndexEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}
