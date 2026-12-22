package user

import (
	"io"
	"strings"
	"testing"
)

func renderMemberShell(t *testing.T, fn func(w io.Writer, p MemberPage) error, p MemberPage) string {
	t.Helper()
	var sb strings.Builder
	if err := fn(&sb, p); err != nil {
		t.Fatalf("render member: %v", err)
	}
	return sb.String()
}

func renderReg(t *testing.T, p RegisterPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderReg(&sb, p); err != nil {
		t.Fatalf("RenderReg: %v", err)
	}
	return sb.String()
}

func renderNotify(t *testing.T, p NotifyPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderNotify(&sb, p); err != nil {
		t.Fatalf("RenderNotify: %v", err)
	}
	return sb.String()
}

// TestRenderMemberShellTitles asserts each shell entrypoint renders the right
// bar title and the faithful v11 empty state, with no <script>.
func TestRenderMemberShellTitles(t *testing.T) {
	cases := []struct {
		name  string
		fn    func(w io.Writer, p MemberPage) error
		title string
	}{
		{"favs", RenderFavs, titleFavs},
		{"plays", RenderPlays, titlePlays},
		{"downs", RenderDowns, titleDowns},
		{"plog", RenderPlog, titlePlog},
		{"ulog", RenderUlog, titleUlog},
		{"orders", RenderOrders, titleOrders},
		{"order-info", RenderOrderInfo, titleMember},
		{"buy", RenderBuy, titleBuy},
		{"pay", RenderPay, titlePay},
		{"payment-weixin", RenderPaymentWeixin, titleMember},
		{"checkin", RenderCheckin, titleCheckin},
		{"popedom", RenderPopedom, titlePopedom},
		{"benefits", RenderBenefits, titleBenefits},
		{"upgrade", RenderUpgrade, titleUpgrade},
		{"mall", RenderMall, titleMall},
		{"cards", RenderCards, titleCards},
		{"cash", RenderCash, titleCash},
		{"portrait", RenderPortrait, titlePortrait},
		{"dynamics", RenderDynamics, titleDynamics},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := renderMemberShell(t, c.fn, MemberPage{Envelope: Envelope{SiteName: "看剧站"}})
			if !strings.HasPrefix(got, "<!DOCTYPE html>") {
				t.Fatalf("not a standalone document:\n%s", got)
			}
			if strings.Contains(strings.ToLower(got), "<script") {
				t.Fatalf("first screen must not depend on JS:\n%s", got)
			}
			if !strings.Contains(got, `<span class="k-page__bar-title">`+c.title+`</span>`) {
				t.Errorf("bar title %q missing:\n%s", c.title, got)
			}
			if !strings.Contains(got, `<div class="k-rail-empty">这里会显示你的`+c.title+`</div>`) {
				t.Errorf("faithful empty state missing for %q:\n%s", c.title, got)
			}
		})
	}
}

// TestRenderMemberEscapes asserts the title/empty-text are escaped and a custom
// EmptyText overrides the default.
func TestRenderMemberEscapes(t *testing.T) {
	got := renderMemberShell(t, RenderFavs, MemberPage{
		Envelope:  Envelope{SiteName: "看剧站", Title: `我的 <收藏> & "列表"`},
		EmptyText: "暂无 <b>内容</b>",
	})
	if !strings.Contains(got, `<span class="k-page__bar-title">我的 &lt;收藏&gt; &amp; &#34;列表&#34;</span>`) {
		t.Errorf("escaped bar title missing:\n%s", got)
	}
	if strings.Contains(got, "<收藏>") {
		t.Errorf("raw title markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">暂无 &lt;b&gt;内容&lt;/b&gt;</div>`) {
		t.Errorf("escaped custom empty text missing:\n%s", got)
	}
}

// TestRenderReg asserts the register auth gate: the form fields, the invite
// code when present, and the escaped error line, with no <script>.
func TestRenderReg(t *testing.T) {
	got := renderReg(t, RegisterPage{
		Envelope:   Envelope{SiteName: "看剧站"},
		InviteCode: "ABC123",
		Error:      `注册已关闭 <b>详情</b>`,
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Fatalf("not a standalone document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Fatalf("first screen must not depend on JS:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">注册</span>`) {
		t.Errorf("bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-auth-gate" data-k-auth-gate="register">`) {
		t.Errorf("register auth gate missing:\n%s", got)
	}
	if !strings.Contains(got, `name="password_confirm"`) {
		t.Errorf("password confirm field missing:\n%s", got)
	}
	if !strings.Contains(got, `value="ABC123"`) {
		t.Errorf("invite code missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-form__err">注册已关闭 &lt;b&gt;详情&lt;/b&gt;</p>`) {
		t.Errorf("escaped error line missing:\n%s", got)
	}
}

// TestRenderNotify asserts the notification list renders items (escaped) and
// the empty state when there are none.
func TestRenderNotify(t *testing.T) {
	got := renderNotify(t, NotifyPage{
		Envelope: Envelope{SiteName: "看剧站"},
		Items: []NotifyItem{
			{Title: `消息 <一>`, Content: "内容 & 更多", CreatedAt: "2026-12-22"},
			{Content: "无标题通知"},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Fatalf("not a standalone document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Fatalf("first screen must not depend on JS:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">站内通知</span>`) {
		t.Errorf("bar title missing:\n%s", got)
	}
	if !strings.Contains(got, "<strong>消息 &lt;一&gt;</strong>") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if !strings.Contains(got, "<p>内容 &amp; 更多</p>") {
		t.Errorf("escaped content missing:\n%s", got)
	}
	if !strings.Contains(got, "<strong>通知</strong>") {
		t.Errorf("untitled fallback missing:\n%s", got)
	}

	empty := renderNotify(t, NotifyPage{Envelope: Envelope{SiteName: "看剧站"}})
	if !strings.Contains(empty, `<p class="k-notify__empty-title">暂无新通知</p>`) {
		t.Errorf("empty title missing:\n%s", empty)
	}
	if strings.Contains(empty, "k-notify__list") {
		t.Errorf("list must be absent when empty:\n%s", empty)
	}
}
