package verify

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

// TestRenderVerifyNoJSFirstScreen locks the verify-wall shell: standalone HTML,
// 提示 heading, empty state, no <script>, no captcha form.
func TestRenderVerifyNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		Canonical: "https://example.test/verify",
		Lang:      "zh-Hans",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<title>提示 - 噜噜视频</title>`,
		`<link rel="canonical" href="https://example.test/verify">`,
		`提示`,
		`暂无内容`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in verify HTML:\n%s", want, got)
		}
	}
	// v11 lulu verify wall is a placeholder, not a captcha form.
	for _, bad := range []string{`type="text"`, `<input`, `<img`} {
		if strings.Contains(got, bad) {
			t.Errorf("lulu verify wall must not render a captcha input (%q):\n%s", bad, got)
		}
	}
}

// TestRenderVerifyDefaults locks the zh-Hans defaults.
func TestRenderVerifyDefaults(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, `<title>提示</title>`) {
		t.Errorf("default title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__title">提示</h1>`) {
		t.Errorf("default heading fallback missing:\n%s", got)
	}
}

// TestRenderVerifyErrorState locks the role=alert error branch.
func TestRenderVerifyErrorState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Error: "验证失败，请稍后重试"})

	if !strings.Contains(got, "role=\"alert\"") {
		t.Errorf("error state missing:\n%s", got)
	}
	if !strings.Contains(got, "验证失败，请稍后重试") {
		t.Errorf("error message missing:\n%s", got)
	}
}
