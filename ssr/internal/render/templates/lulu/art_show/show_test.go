package art_show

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

// TestRenderArtShowNoJSFirstScreen locks the art/show list shell: standalone
// HTML, cards, no <script>.
func TestRenderArtShowNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "文章",
		Canonical: "https://example.test/art/show",
		Lang:      "zh-Hans",
		Items: []Card{
			{ID: 1, Name: "三体", URL: "/art/1.html", Pic: "/p/1.jpg"},
			{ID: 2, Name: "流浪地球", URL: "/art/2.html"},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<link rel="canonical" href="https://example.test/art/show">`,
		`href="/art/1.html"`,
		`三体`,
		`流浪地球`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in art show HTML:\n%s", want, got)
		}
	}
}

// TestRenderArtShowEscapes asserts card fields are escaped.
func TestRenderArtShowEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Card{
			{ID: 1, Name: `三体 <b>危险</b>`, URL: "javascript:alert(1)"},
		},
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("card name markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
}

// TestRenderArtShowEmptyState locks the empty-list placeholder.
func TestRenderArtShowEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, "暂无") {
		t.Errorf("empty-state placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}
