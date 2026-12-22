package user_mall_orders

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

// TestRenderMallOrdersNoJSFirstScreen locks the mall-orders shell: standalone
// HTML, member-center heading, no <script>.
func TestRenderMallOrdersNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "会员中心",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<title>会员中心 - 噜噜视频</title>`,
		`会员中心`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in mall_orders HTML:\n%s", want, got)
		}
	}
}

// TestRenderMallOrdersEmptyState locks the empty-state placeholder.
func TestRenderMallOrdersEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, "这里会显示你的") {
		t.Errorf("empty-state placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderMallOrdersErrorState locks the role=alert error branch.
func TestRenderMallOrdersErrorState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Error: "订单加载失败，请稍后重试"})

	if !strings.Contains(got, "role=\"alert\"") {
		t.Errorf("error state missing:\n%s", got)
	}
	if !strings.Contains(got, "订单加载失败，请稍后重试") {
		t.Errorf("error message missing:\n%s", got)
	}
}
