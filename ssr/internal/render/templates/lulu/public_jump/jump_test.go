package public_jump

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

// TestRenderJumpNoJSFirstScreen locks the jump/gate shell: standalone HTML,
// no <script>.
func TestRenderJumpNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Lang:     "zh-Hans",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderJumpEscapes asserts page fields are escaped.
func TestRenderJumpEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Title:    `跳转 <b>危险</b>`,
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("title markup was not escaped:\n%s", got)
	}
}
