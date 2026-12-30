package gbook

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

// TestRenderGbookNoJSFirstScreen locks the guestbook shell: standalone HTML,
// compose form, list and meta, no <script>.
func TestRenderGbookNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		Title:      "留言板 - 噜噜视频",
		Canonical:  "https://example.test/gbook",
		Lang:       "zh-Hans",
		GbookTitle: "留言板",
		Items: []Item{
			{ID: 1, UserID: 2, UserName: "张三", Content: "第一条留言", CreatedAt: "2026-01-01", Reply: "收到"},
			{ID: 2, UserID: 0, UserName: "游客甲", Content: "第二条留言", CreatedAt: "2026-01-02"},
		},
		Total: 2,
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<title>留言板 - 噜噜视频</title>`,
		`<link rel="canonical" href="https://example.test/gbook">`,
		`留言板`,
		`张三`,
		`第一条留言`,
		`收到`,
		`第二条留言`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in gbook HTML:\n%s", want, got)
		}
	}
}

// TestRenderGbookConfig locks the verify/login config rendering.
func TestRenderGbookConfig(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Config:   Config{Verify: true, Login: true, ContentMaxLen: 200},
	})

	if !strings.Contains(got, `data-need-login="1"`) {
		t.Errorf("login-required marker missing:\n%s", got)
	}
	if !strings.Contains(got, `data-verify="1"`) {
		t.Errorf("verify marker missing:\n%s", got)
	}
	if !strings.Contains(got, `maxlength="200"`) {
		t.Errorf("content max-length missing:\n%s", got)
	}
}

// TestRenderGbookTrustedContent locks the gbook escaping contract: guest
// content/reply/name are read-model values already sanitized by the service
// and rendered raw (v11 `|raw`); the renderer does not double-escape them.
func TestRenderGbookTrustedContent(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Item{
			{ID: 1, UserID: 0, UserName: `游客 <b>甲</b>`, Content: "留言 <b>危险</b> & 符号", CreatedAt: "2026-01-01"},
		},
	})

	// v11 renders guest content/name via |raw: trusted, pre-sanitized HTML.
	if !strings.Contains(got, "留言 <b>危险</b> & 符号") {
		t.Errorf("trusted content must be rendered raw (v11 |raw):\n%s", got)
	}
	if !strings.Contains(got, "游客 <b>甲</b>") {
		t.Errorf("trusted guest name must be rendered raw (v11 |raw):\n%s", got)
	}
}

// TestRenderGbookEmptyState locks the empty-list placeholder.
func TestRenderGbookEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", GbookTitle: "留言板"})

	if !strings.Contains(got, "k-rail-empty") {
		t.Errorf("empty-state placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderGbookErrorState locks the role=alert error branch.
func TestRenderGbookErrorState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Error: "留言加载失败，请稍后重试"})

	if !strings.Contains(got, "role=\"alert\"") {
		t.Errorf("error state missing:\n%s", got)
	}
	if !strings.Contains(got, "留言加载失败，请稍后重试") {
		t.Errorf("error message missing:\n%s", got)
	}
}
