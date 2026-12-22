package user_reward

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

// TestRenderRewardNoJSFirstScreen locks the reward shell: standalone HTML,
// 奖励 heading, no <script>.
func TestRenderRewardNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "奖励",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<title>奖励 - 噜噜视频</title>`,
		`奖励`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in reward HTML:\n%s", want, got)
		}
	}
}

// TestRenderRewardEmptyState locks the empty-list placeholder.
func TestRenderRewardEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, "这里会显示你的") {
		t.Errorf("empty-state placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderRewardEscapes asserts fields are escaped.
func TestRenderRewardEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: `奖励 <b>危险</b>`,
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("page title markup was not escaped:\n%s", got)
	}
}
