package user_orders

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

// TestRenderOrdersNoJSFirstScreen locks the orders shell: standalone HTML,
// rows, no <script>.
func TestRenderOrdersNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []OrderItem{
			{Code: "T202601010001", Price: 30.00, Status: 1},
		},
		Total: 1,
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`充值记录`,
		`T202601010001`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in orders HTML:\n%s", want, got)
		}
	}
}

// TestRenderOrdersEscapes asserts order fields are escaped.
func TestRenderOrdersEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []OrderItem{
			{Code: `T<b>2026</b>`, Price: 30.00},
		},
	})

	if strings.Contains(got, "<b>2026</b>") {
		t.Errorf("order field markup was not escaped:\n%s", got)
	}
}

// TestRenderOrdersEmptyState locks the empty-list placeholder.
func TestRenderOrdersEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, "充值记录") {
		t.Errorf("heading missing:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}
