package player_pwd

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

// TestRenderPlayerPwdNoJSFirstScreen locks the password-gate shell: standalone
// HTML, 视频 heading, empty state, no <script>, no password form.
func TestRenderPlayerPwdNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		Canonical: "https://example.test/vod/player/1/1/1",
		Lang:      "zh-Hans",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("gate first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<title>视频 - 噜噜视频</title>`,
		`<link rel="canonical" href="https://example.test/vod/player/1/1/1">`,
		`视频`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in player pwd HTML:\n%s", want, got)
		}
	}
	for _, bad := range []string{`type="password"`, `<input`, `<form`} {
		if strings.Contains(got, bad) {
			t.Errorf("lulu player gate must not render a password input (%q):\n%s", bad, got)
		}
	}
}

// TestRenderPlayerPwdDefaults locks the zh-Hans defaults.
func TestRenderPlayerPwdDefaults(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, `<title>视频</title>`) {
		t.Errorf("default title fallback missing:\n%s", got)
	}
}

// TestRenderPlayerPwdErrorState locks the role=alert error branch.
func TestRenderPlayerPwdErrorState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Error: "门闸渲染失败，请稍后重试"})

	if !strings.Contains(got, "role=\"alert\"") {
		t.Errorf("error state missing:\n%s", got)
	}
	if !strings.Contains(got, "门闸渲染失败，请稍后重试") {
		t.Errorf("error message missing:\n%s", got)
	}
}
