package user_pay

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

// TestRenderPayNoJSFirstScreen locks the pay page shell: standalone HTML,
// order summary, no <script>.
func TestRenderPayNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Order:    Order{ID: 1, Code: "T202601010001", Price: "30.00"},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`确认支付`,
		`T202601010001`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in pay HTML:\n%s", want, got)
		}
	}
}

// TestRenderPayEscapes asserts the order fields are escaped.
func TestRenderPayEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Order:    Order{ID: 1, Code: `T<b>2026</b>`, Price: "30.00"},
	})

	if strings.Contains(got, "<b>2026</b>") {
		t.Errorf("order field markup was not escaped:\n%s", got)
	}
}

// TestRenderPayPayDisabled locks the pay-disabled state: when pay_enabled is
// false the methods list empties and the "暂无可用的支付方式" empty state
// renders (v11 `_methods|length ? '1' : '0'` → disabled submit).
func TestRenderPayPayDisabled(t *testing.T) {
	off := false
	got := render(t, Page{SiteName: "噜噜视频", Order: Order{ID: 1}, PayEnabled: &off})

	if !strings.Contains(got, "暂无可用的支付方式") {
		t.Errorf("pay-disabled empty-methods state missing:\n%s", got)
	}
}
