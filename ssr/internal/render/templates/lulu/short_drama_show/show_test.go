package short_drama_show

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

// TestRenderShortDramaShowNoJSFirstScreen locks the immersive show shell:
// standalone HTML, slides, no <script>.
func TestRenderShortDramaShowNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		Canonical:  "https://example.test/short-drama/1",
		Lang:       "zh-Hans",
		ShortID:    "1",
		ShortIndex: 0,
		Items: []Item{
			{ID: 1, Title: "霸道总裁", Ep: "第1集", Heat: 1000, Pic: "/p/1.jpg"},
			{ID: 2, Title: "逆袭之路", Ep: "第2集", Pic: "/p/2.jpg"},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<link rel="canonical" href="https://example.test/short-drama/1">`,
		`霸道总裁`,
		`逆袭之路`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in short drama show HTML:\n%s", want, got)
		}
	}
}

// TestRenderShortDramaShowEscapes asserts item fields are escaped.
func TestRenderShortDramaShowEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		ShortID:  "1",
		Items: []Item{
			{ID: 1, Title: `霸道 <b>总裁</b> & 甜宠`, Ep: `第1集 <i>更新</i>`},
		},
	})

	if strings.Contains(got, "<b>总裁</b>") {
		t.Errorf("item title markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "<i>更新</i>") {
		t.Errorf("episode line markup was not escaped:\n%s", got)
	}
}

// TestRenderShortDramaShowEmptyState locks the degenerate-model fallback.
func TestRenderShortDramaShowEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}
