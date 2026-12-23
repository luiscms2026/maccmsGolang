package public_404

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

// TestRender404NoJSFirstScreen locks the 404 shell: standalone HTML, 页面不存在
// heading, no <script>.
func TestRender404NoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Title:    "页面不存在",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`页面不存在`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in 404 HTML:\n%s", want, got)
		}
	}
}

// TestRender404Escapes asserts the title is escaped.
func TestRender404Escapes(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Title:    `页面 <b>不存在</b>`,
	})

	if strings.Contains(got, "<b>不存在</b>") {
		t.Errorf("title markup was not escaped:\n%s", got)
	}
}
