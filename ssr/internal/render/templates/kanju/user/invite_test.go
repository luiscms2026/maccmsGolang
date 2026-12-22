package user

import (
	"strings"
	"testing"
)

func renderInvite(t *testing.T, p InvitePage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderInvite(&sb, p); err != nil {
		t.Fatalf("RenderInvite: %v", err)
	}
	return sb.String()
}

// TestRenderInvite asserts the invite page chrome (code, links, stats, list)
// renders server-side with no <script>, and escaping.
func TestRenderInvite(t *testing.T) {
	got := renderInvite(t, InvitePage{
		Envelope:   Envelope{SiteName: "看剧站"},
		InviteCode: "ABC123",
		UserID:     7,
		SiteURL:    "https://example.test/",
		Total:      2,
		Invitees: []Invitee{
			{ID: 11, NickName: `好友 <b>一</b>`, InviteCount: 1, SubCount: 0, CreatedAt: "2026-12-22"},
			{ID: 12, InviteCount: 0, SubCount: 2},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Fatalf("not a standalone document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Fatalf("first screen must not depend on JS:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">邀请好友</span>`) {
		t.Errorf("bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong class="k-invite__code" data-k-invite-code>ABC123</strong>`) {
		t.Errorf("invite code missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/?uid=7"`) {
		t.Errorf("uid link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/?invite_code=ABC123"`) {
		t.Errorf("code link missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong data-k-invite-total>2</strong>`) {
		t.Errorf("total count missing:\n%s", got)
	}
	if strings.Contains(got, "<b>一</b>") {
		t.Errorf("invitee name markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, "好友 &lt;b&gt;一&lt;/b&gt;") {
		t.Errorf("escaped invitee name missing:\n%s", got)
	}
	if !strings.Contains(got, "<strong>会员</strong>") {
		t.Errorf("invitee name fallback missing:\n%s", got)
	}
}

// TestRenderInviteEmpty asserts the empty state and the "—" code fallback.
func TestRenderInviteEmpty(t *testing.T) {
	got := renderInvite(t, InvitePage{})
	if !strings.Contains(got, `<strong class="k-invite__code" data-k-invite-code>—</strong>`) {
		t.Errorf("empty code fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-invite-gen>生成邀请码</button>`) {
		t.Errorf("generate button missing when no code:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-invite__empty"><p>暂时还没有邀请人，快发起邀请吧</p></div>`) {
		t.Errorf("empty state missing:\n%s", got)
	}
}

// TestRenderReward asserts the reward member shell.
func TestRenderReward(t *testing.T) {
	got := renderMemberShell(t, RenderReward, MemberPage{Envelope: Envelope{SiteName: "看剧站"}})
	if !strings.Contains(got, `<span class="k-page__bar-title">奖励</span>`) {
		t.Errorf("reward bar title missing:\n%s", got)
	}
}
