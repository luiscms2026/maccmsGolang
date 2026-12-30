package user_notify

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

// TestRenderNotifyNoJSFirstScreen locks the notification shell: standalone
// HTML, timeline items, no <script>.
func TestRenderNotifyNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "站内通知",
		Items: []NotifyItem{
			{Title: "新剧上线", Content: "三体 已更新", CreatedAt: "2026-01-01"},
			{Name: "系统消息", Body: "欢迎回来", Time: "2026-01-02"},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<title>站内通知 - 噜噜视频</title>`,
		`新剧上线`,
		`三体 已更新`,
		`系统消息`,
		`欢迎回来`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in notify HTML:\n%s", want, got)
		}
	}
}

// TestRenderNotifyEmptyState locks the empty-list placeholder.
func TestRenderNotifyEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `<title>站内通知 - 噜噜视频</title>`) {
		t.Errorf("fallback title missing:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderNotifyEscapes asserts the item title/content are escaped.
func TestRenderNotifyEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []NotifyItem{
			{Title: `标题 <b>危险</b>`, Content: "内容 <i>斜体</i> & 符号"},
		},
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "内容 &lt;i&gt;斜体&lt;/i&gt; &amp; 符号") {
		t.Errorf("escaped content missing:\n%s", got)
	}
}

// TestNotifyItemFallbacks locks the title/content fallback helpers.
func TestNotifyItemFallbacks(t *testing.T) {
	if got := (Page{SiteName: "噜噜视频"}).DocTitle(); got != "站内通知 - 噜噜视频" {
		t.Errorf("DocTitle fallback mismatch, got %q", got)
	}
	if got := (Page{PageTitle: "自定义"}).Heading(); got != "自定义" {
		t.Errorf("Heading must prefer PageTitle, got %q", got)
	}
}
