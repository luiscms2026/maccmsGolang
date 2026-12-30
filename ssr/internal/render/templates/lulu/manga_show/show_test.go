package manga_show

import (
	"strings"
	"testing"
)

func render(t *testing.T, p ShowPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderMangaShowNoJSFirstScreen locks the manga/show list shell: standalone
// HTML, cards, no <script>.
func TestRenderMangaShowNoJSFirstScreen(t *testing.T) {
	got := render(t, ShowPage{
		SiteName:  "噜噜视频",
		PageTitle: "漫画",
		Canonical: "https://example.test/manga/show",
		Lang:      "zh-Hans",
		Items: []Card{
			{ID: 1, Name: "海贼王", URL: "/manga/1.html", Pic: "/p/1.jpg"},
			{ID: 2, Name: "火影忍者", URL: "/manga/2.html"},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<link rel="canonical" href="https://example.test/manga/show">`,
		`href="/manga/1.html"`,
		`海贼王`,
		`火影忍者`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in manga show HTML:\n%s", want, got)
		}
	}
}

// TestRenderMangaShowEscapes asserts card fields are escaped.
func TestRenderMangaShowEscapes(t *testing.T) {
	got := render(t, ShowPage{
		SiteName: "噜噜视频",
		Items: []Card{
			{ID: 1, Name: `海贼王 <b>危险</b>`, URL: "javascript:alert(1)"},
		},
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("card name markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
}

// TestRenderMangaShowEmptyState locks the empty-list placeholder.
func TestRenderMangaShowEmptyState(t *testing.T) {
	got := render(t, ShowPage{SiteName: "噜噜视频"})

	if !strings.Contains(got, "暂无") {
		t.Errorf("empty-state placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}
