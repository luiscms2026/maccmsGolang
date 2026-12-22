package user_bind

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

// TestRenderBindNoJSFirstScreen locks the bind shell: standalone HTML, bind
// form, no <script>.
func TestRenderBindNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Ac:       "email",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`绑定`,
		`email`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in bind HTML:\n%s", want, got)
		}
	}
}

// TestRenderBindReadonly locks the already-bound branch.
func TestRenderBindReadonly(t *testing.T) {
	got := render(t, Page{
		SiteName:     "噜噜视频",
		Ac:           "email",
		BindReadonly: true,
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderBindEscapes asserts the channel field is escaped.
func TestRenderBindEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Ac:       `email <b>危险</b>`,
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("channel markup was not escaped:\n%s", got)
	}
}
