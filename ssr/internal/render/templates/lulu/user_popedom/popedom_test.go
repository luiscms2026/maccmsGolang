package user_popedom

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

func TestRenderPopedomNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", PageTitle: "权限"})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, "权限") {
		t.Errorf("heading missing:\n%s", got)
	}
}

func TestRenderPopedomEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, "这里会显示你的") {
		t.Errorf("empty-state placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}
