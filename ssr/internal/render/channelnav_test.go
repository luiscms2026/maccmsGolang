package render

import (
	"html/template"
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

// TestRenderChannelNav renders a miss page carrying the server-produced
// channel_strip HTML and asserts it lands in the first-screen markup verbatim
// (marked safe, not re-escaped), inside the channel-nav wrapper.
func TestRenderChannelNav(t *testing.T) {
	nav := template.HTML(`<nav class="bili-channel" data-channel-nav><a href="/vod/last">最近更新</a></nav>`)
	var sb strings.Builder
	if err := Render(&sb, page.Model{Template: "page.html", Title: "首页", Data: page.Data{ChannelNav: nav}}); err != nil {
		t.Fatalf("Render: %v", err)
	}
	got := sb.String()
	if !strings.Contains(got, `<div class="channel-nav">`) {
		t.Errorf("channel-nav wrapper missing:\n%s", got)
	}
	if !strings.Contains(got, `data-channel-nav`) {
		t.Errorf("channel nav markup missing:\n%s", got)
	}
	// It is trusted chrome, not text content: the <nav> must not be escaped.
	if strings.Contains(got, "&lt;nav") {
		t.Errorf("channel nav was re-escaped:\n%s", got)
	}
}

// TestRenderNoChannelNav renders a page without the channel nav and asserts no
// channel-nav wrapper is emitted (the F00 no-wiring state stays unchanged).
func TestRenderNoChannelNav(t *testing.T) {
	var sb strings.Builder
	if err := Render(&sb, page.Model{Template: "page.html", Title: "首页"}); err != nil {
		t.Fatalf("Render: %v", err)
	}
	if strings.Contains(sb.String(), "channel-nav") {
		t.Errorf("channel-nav wrapper must be absent without ChannelNav:\n%s", sb.String())
	}
}
