package user_unbind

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

// TestRenderUnbindNoJSFirstScreen locks the unbind shell: standalone HTML,
// 解除绑定 heading, no <script>.
func TestRenderUnbindNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "解除绑定",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`解除绑定`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in unbind HTML:\n%s", want, got)
		}
	}
}

// TestRenderUnbindEscapes asserts the page title is escaped.
func TestRenderUnbindEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: `解除绑定 <b>危险</b>`,
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("page title markup was not escaped:\n%s", got)
	}
}

// TestRenderUnbindEmptyState locks the empty fallback.
func TestRenderUnbindEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, "解除绑定") {
		t.Errorf("default heading missing:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}
