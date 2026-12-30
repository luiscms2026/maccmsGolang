package series_index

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

// TestRenderSeriesIndexNoJSFirstScreen locks the series list shell: standalone
// HTML, cards, no <script>.
func TestRenderSeriesIndexNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		Brand:     "噜噜",
		Canonical: "https://example.test/series",
		Lang:      "zh-Hans",
		Total:     2,
		Items: []Card{
			{Title: "三体", Pic: "/p/1.jpg", Badge: "科幻", Href: "/series/1"},
			{Title: "流浪地球", Href: "/series/2"},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<link rel="canonical" href="https://example.test/series">`,
		`href="/series/1"`,
		`三体`,
		`流浪地球`,
		`科幻`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in series index HTML:\n%s", want, got)
		}
	}
}

// TestRenderSeriesIndexEscapes asserts card fields are escaped.
func TestRenderSeriesIndexEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Card{
			{Title: `三体 <b>危险</b>`, Href: "javascript:alert(1)", Badge: `科幻 <i>x</i>`},
		},
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("card title markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
}

// TestRenderSeriesIndexEmptyState locks the empty-list placeholder.
func TestRenderSeriesIndexEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, "暂无") {
		t.Errorf("empty-state placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}
