package user_buy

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

// TestRenderBuyNoJSFirstScreen locks the buy page shell: standalone HTML,
// recharge form, no <script>.
func TestRenderBuyNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		PayEnabled: true,
		IsLogin:    true,
		UserPoints: 1000,
		Min:        10,
		Scale:      10,
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`充值`,
		`1000`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in buy HTML:\n%s", want, got)
		}
	}
}

// TestRenderBuyPayDisabled locks the pay-disabled state.
func TestRenderBuyPayDisabled(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", PayEnabled: false})

	if !strings.Contains(got, "支付功能已关闭") {
		t.Errorf("pay-disabled state missing:\n%s", got)
	}
}

// TestRenderBuyEscapes asserts page fields are escaped.
func TestRenderBuyEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		PayEnabled: true,
		Title:      `充值 <b>危险</b>`,
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("title markup was not escaped:\n%s", got)
	}
}
