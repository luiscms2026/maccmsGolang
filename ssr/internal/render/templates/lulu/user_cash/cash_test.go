package user_cash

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

// TestRenderCashNoJSFirstScreen locks the cash shell: standalone HTML,
// 提现 heading, no <script>.
func TestRenderCashNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "提现",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<title>提现 - 噜噜视频</title>`,
		`提现`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in cash HTML:\n%s", want, got)
		}
	}
}

// TestRenderCashEmptyState locks the empty-state placeholder.
func TestRenderCashEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, "这里会显示你的") {
		t.Errorf("empty-state placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderCashEscapes asserts the page title is escaped.
func TestRenderCashEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: `提现 <b>危险</b>`,
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("page title markup was not escaped:\n%s", got)
	}
}
