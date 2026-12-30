package user_checkin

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

// TestRenderCheckinNoJSFirstScreen locks the checkin shell: standalone HTML,
// 签到 heading, no <script>.
func TestRenderCheckinNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "签到",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<title>签到 - 噜噜视频</title>`,
		`签到`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in checkin HTML:\n%s", want, got)
		}
	}
}

// TestRenderCheckinEmptyState locks the empty-state placeholder.
func TestRenderCheckinEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, "这里会显示你的") {
		t.Errorf("empty-state placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderCheckinErrorState locks the role=alert error branch.
func TestRenderCheckinErrorState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Error: "签到加载失败，请稍后重试"})

	if !strings.Contains(got, "role=\"alert\"") {
		t.Errorf("error state missing:\n%s", got)
	}
	if !strings.Contains(got, "签到加载失败，请稍后重试") {
		t.Errorf("error message missing:\n%s", got)
	}
}

// TestCheckinHelpers locks the derived helpers.
func TestCheckinHelpers(t *testing.T) {
	if got := (Page{}).DocumentTitle(); got != "签到" {
		t.Errorf("empty DocumentTitle must default to 签到, got %q", got)
	}
	if got := (Page{SiteName: "噜噜视频"}).DocumentTitle(); got != "签到 - 噜噜视频" {
		t.Errorf("fallback title mismatch, got %q", got)
	}
	if got := (Page{Title: "显式"}).DocumentTitle(); got != "显式" {
		t.Errorf("explicit Title must win, got %q", got)
	}
	if got := (Page{}).EmptyTextOr(); got != "这里会显示你的签到" {
		t.Errorf("empty-text fallback mismatch, got %q", got)
	}
}
