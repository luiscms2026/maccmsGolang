package user_ulog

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

// TestRenderUlogNoJSFirstScreen locks the browsing-history shell: standalone
// HTML, cards, no <script>.
func TestRenderUlogNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "浏览记录",
		Items: []Card{
			{ID: 1, Name: "三体", URL: "/vod/1.html", Pic: "/p/1.jpg", Remarks: "更新至10集"},
			{ID: 2, Name: "流浪地球", URL: "/vod/2.html"},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`浏览记录`,
		`href="/vod/1.html"`,
		`三体`,
		`流浪地球`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in ulog HTML:\n%s", want, got)
		}
	}
}

// TestRenderUlogEscapes asserts card fields are escaped.
func TestRenderUlogEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Card{
			{ID: 1, Name: `三体 <b>危险</b>`, URL: "javascript:alert(1)", Remarks: `更新 <i>x</i>`},
		},
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("card name markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
}

// TestRenderUlogEmptyState locks the empty-list placeholder.
func TestRenderUlogEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, "还没有浏览记录") {
		t.Errorf("empty-state placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}
