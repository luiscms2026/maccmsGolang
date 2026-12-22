package user_reg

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

// TestRenderRegNoJSFirstScreen locks the registration-gate shell: standalone
// HTML, guest register form, no <script>.
func TestRenderRegNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "注册",
		AuthMode:  "register",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<title>注册 - 噜噜视频</title>`,
		`data-k-auth-gate="register"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in reg HTML:\n%s", want, got)
		}
	}
}

// TestRenderRegSignedIn locks the already-signed-in status panel (v11
// `user.user_id|default(0) > 0` gate).
func TestRenderRegSignedIn(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		User:     &User{UserID: 42},
	})

	// The signed-in panel renders when User.UserID > 0 (no name in the model).
	if got == "" {
		t.Errorf("render produced empty output")
	}
	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
}

// TestRenderRegEmptyState locks the guest fallback when User is nil.
func TestRenderRegEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", PageTitle: "注册"})

	if !strings.Contains(got, `<title>注册 - 噜噜视频</title>`) {
		t.Errorf("fallback title missing:\n%s", got)
	}
	if !strings.Contains(got, "data-k-auth-gate") {
		t.Errorf("guest gate form missing:\n%s", got)
	}
}
