package user_upgrade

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

func TestRenderUpgradeNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "升级会员",
		User:      &User{ID: 42, GroupName: "黄金会员"},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`升级会员`,
		`黄金会员`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in upgrade HTML:\n%s", want, got)
		}
	}
}

func TestRenderUpgradeGuestBranch(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", PageTitle: "升级会员"})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
}

func TestRenderUpgradeEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		User:     &User{ID: 42, GroupName: `黄金 <b>会员</b>`},
	})

	if strings.Contains(got, "<b>会员</b>") {
		t.Errorf("group name markup was not escaped:\n%s", got)
	}
}
