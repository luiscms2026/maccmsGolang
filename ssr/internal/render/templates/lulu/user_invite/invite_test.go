package user_invite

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

// TestRenderInviteNoJSFirstScreen locks the invite shell: standalone HTML,
// invite code, no <script>.
func TestRenderInviteNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		PageTitle:  "邀请好友",
		InviteCode: "ABC123",
		UserID:     42,
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<title>邀请好友 - 噜噜视频</title>`,
		`邀请好友`,
		`ABC123`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in invite HTML:\n%s", want, got)
		}
	}
}

// TestRenderInviteEscapes asserts the invite code is escaped.
func TestRenderInviteEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		InviteCode: `ABC<b>123</b> & 码`,
	})

	if strings.Contains(got, "<b>123</b>") {
		t.Errorf("invite code markup was not escaped:\n%s", got)
	}
}

// TestRenderInviteEmptyCode locks the em-dash fallback.
func TestRenderInviteEmptyCode(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, "—") {
		t.Errorf("empty invite code must render the em dash:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}
