package user_order_info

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

// TestRenderOrderInfoNoJSFirstScreen locks the order-info shell: standalone
// HTML, order fields, no <script>.
func TestRenderOrderInfoNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Order:    Order{Code: "T202601010001", Price: 30.00},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`订单详情`,
		`T202601010001`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in order_info HTML:\n%s", want, got)
		}
	}
}

// TestRenderOrderInfoEscapes asserts the order fields are escaped.
func TestRenderOrderInfoEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Order:    Order{Code: `T<b>2026</b>`, Price: 30.00},
	})

	if strings.Contains(got, "<b>2026</b>") {
		t.Errorf("order field markup was not escaped:\n%s", got)
	}
}
