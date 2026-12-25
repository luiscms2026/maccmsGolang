package play

import (
	"strings"
	"testing"
)

func renderPwd(t *testing.T, p PlayerPwdPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderPlayerPwd(&sb, p); err != nil {
		t.Fatalf("RenderPlayerPwd: %v", err)
	}
	return sb.String()
}

// TestRenderPlayerPwdNoJSFirstScreen locks the play password wall: the 系统提示
// title, noindex robots, the no-JS form posting to the play-password endpoint
// and the password tip.
func TestRenderPlayerPwdNoJSFirstScreen(t *testing.T) {
	got := renderPwd(t, PlayerPwdPage{
		SiteName: "默认站",
		Vod:      PlayerPwdVod{ID: 1, Name: "影片A"},
		Password: PlayerPwdPassword{URL: "https://e.test/get", Text: "1234"},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<title>系统提示 - 影片A - 默认站</title>`) {
		t.Errorf("gate title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex,nofollow">`) {
		t.Errorf("robots noindex missing:\n%s", got)
	}
	if !strings.Contains(got, `<form id="vod-pwd-form" method="post" action="/api/vods/1/play-password">`) {
		t.Errorf("play-password form action missing:\n%s", got)
	}
	if !strings.Contains(got, `data-dimension="play"`) {
		t.Errorf("data-dimension missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="https://e.test/get" target="_blank" rel="nofollow noopener">点击获取密码</a>`) {
		t.Errorf("get-password link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>密码：</span>1234`) {
		t.Errorf("password text missing:\n%s", got)
	}
}

// TestRenderPlayerPwdDimensionView locks the view-dimension endpoint.
func TestRenderPlayerPwdDimensionView(t *testing.T) {
	got := renderPwd(t, PlayerPwdPage{SiteName: "默认站", Vod: PlayerPwdVod{ID: 2, Name: "影片B"}, Dimension: "view"})
	if !strings.Contains(got, `action="/api/vods/2/password"`) {
		t.Errorf("view-dimension form action missing:\n%s", got)
	}
	if !strings.Contains(got, `data-dimension="view"`) {
		t.Errorf("view data-dimension missing:\n%s", got)
	}
}

// TestRenderPlayerPwdDocTitleFallback locks the title rule.
func TestRenderPlayerPwdDocTitleFallback(t *testing.T) {
	if got := (PlayerPwdPage{Title: "显式", Vod: PlayerPwdVod{Name: "影片"}, SiteName: "站"}).DocTitle(); got != "显式" {
		t.Errorf("explicit title = %q", got)
	}
	if got := (PlayerPwdPage{Vod: PlayerPwdVod{Name: "影片"}, SiteName: "站"}).DocTitle(); got != "系统提示 - 影片 - 站" {
		t.Errorf("fallback title = %q", got)
	}
	if got := (PlayerPwdPage{}).DocTitle(); got != "系统提示" {
		t.Errorf("bare title = %q", got)
	}
}
