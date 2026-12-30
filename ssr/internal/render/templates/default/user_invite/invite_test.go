package userinvite

import (
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

func render(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

func samplePage() Page {
	return Page{
		SiteName:   "默认站",
		Nav:        []page.Item{{Title: "我的资料", URL: "/user/info"}},
		InviteCode: "ABC123",
		UserID:     42,
		SiteURL:    "https://example.test",
		Total:      2,
		Items: []Invitee{
			{ID: 100, Name: "用户A", InviteCount: 2, SubCount: 1, SubInvitees: []SubInvitee{{ID: 101, Name: "用户B"}}, CreatedAt: "2026-12-21"},
			{ID: 102, Name: "用户C", InviteCount: 0, SubCount: 0, CreatedAt: "2026-12-20"},
		},
		Page: 1, PageCount: 1,
	}
}

// TestRenderInviteNoJSFirstScreen locks the document shell and no script.
func TestRenderInviteNoJSFirstScreen(t *testing.T) {
	got := render(t, samplePage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<title>邀请推广 - 默认站</title>`) {
		t.Errorf("title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="mac-invite-page-title">邀请推广</h2>`) {
		t.Errorf("heading missing:\n%s", got)
	}
}

// TestRenderInviteDocTitleFallback locks the title rule.
func TestRenderInviteDocTitleFallback(t *testing.T) {
	if got := (Page{Title: "显式", SiteName: "站"}).DocTitle(); got != "显式" {
		t.Errorf("explicit title = %q", got)
	}
	if got := (Page{SiteName: "站"}).DocTitle(); got != "邀请推广 - 站" {
		t.Errorf("fallback title = %q", got)
	}
}

// TestRenderInviteLinks locks the invite code and the UID/code links.
func TestRenderInviteLinks(t *testing.T) {
	got := render(t, samplePage())

	if !strings.Contains(got, `<span class="invite-code-value mac-invite-code">ABC123</span>`) {
		t.Errorf("invite code missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/user/reg?uid=42"`) {
		t.Errorf("UID link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/reg?invite_code=ABC123"`) {
		t.Errorf("code link missing:\n%s", got)
	}
}

// TestRenderInviteNoCode locks the "—" fallback and the absent code link.
func TestRenderInviteNoCode(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", UserID: 42, SiteURL: "https://e.test"})
	if !strings.Contains(got, `<span class="invite-code-value mac-invite-code">—</span>`) {
		t.Errorf("invite code dash fallback missing:\n%s", got)
	}
	if strings.Contains(got, "invite_code=") {
		t.Errorf("code link must be absent without a code:\n%s", got)
	}
}

// TestRenderInviteTable locks the invitee table and the sub-invitee details.
func TestRenderInviteTable(t *testing.T) {
	got := render(t, samplePage())

	if !strings.Contains(got, `<strong class="invite-stats-num">2</strong>`) {
		t.Errorf("total missing:\n%s", got)
	}
	if !strings.Contains(got, `<details class="mac-invite-sub"><summary>1</summary>`) {
		t.Errorf("sub-invitee details missing:\n%s", got)
	}
	if !strings.Contains(got, `<li>101 · 用户B</li>`) {
		t.Errorf("sub-invitee entry missing:\n%s", got)
	}
	if !strings.Contains(got, `<td align="center">用户A</td>`) {
		t.Errorf("invitee name missing:\n%s", got)
	}
}

// TestRenderInviteEmptyState locks the empty placeholder.
func TestRenderInviteEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})
	if !strings.Contains(got, "暂时还没有邀请人，快发起邀请吧～") {
		t.Errorf("empty state missing:\n%s", got)
	}
}

// TestRenderInviteErrorState locks the controlled error state.
func TestRenderInviteErrorState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Error: "加载失败", Items: []Invitee{{ID: 1, Name: "x"}}})
	if !strings.Contains(got, "加载失败") {
		t.Errorf("error text missing:\n%s", got)
	}
	if strings.Contains(got, "invite-header-card") {
		t.Errorf("content must not render in the error state:\n%s", got)
	}
}

// TestRenderInvitePager locks the pager.
func TestRenderInvitePager(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Items: []Invitee{{ID: 1, Name: "x"}}, Page: 2, PageCount: 3})
	if !strings.Contains(got, `href="/user/invite?page=1">上一页</a>`) {
		t.Errorf("prev link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/invite?page=3">下一页</a>`) {
		t.Errorf("next link missing:\n%s", got)
	}
}

// TestRenderInviteEscaping locks escaping of invitee name.
func TestRenderInviteEscaping(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Items: []Invitee{{ID: 1, Name: "A & <b>B</b>", InviteCount: 0}}})
	if strings.Contains(got, "<b>B</b>") {
		t.Errorf("invitee name markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, "A &amp; &lt;b&gt;B&lt;/b&gt;") {
		t.Errorf("escaped invitee name missing:\n%s", got)
	}
}
