// Member-center shell pages (v11 routes under /user/*, theme/kanju/html/user/
// *.twig) as server-side, JavaScript-free first screens.
//
// Faithful to v11: most member pages extend _generic/member.twig and only set
// `page_title` (and sometimes `empty_text`). _generic/member.twig renders the
// k-page bar with the title, then the `items` grid, else the `body_html`
// panel, else the empty state. v11's member controllers pass the list under
// page-specific keys (records/comment/gbook/plog/ulog/orders/…) — not the
// `items`/`body_html` the member shell reads — and, per issue #2156/#2153,
// the member list body is intentionally not SSR'd (it is fetched by the
// Bearer API on the client). So the faithful first screen is the title plus
// the empty state, reproduced here.
//
// The register page (user/reg.twig) and the notification page (user/notify.twig)
// have their own layouts: reg includes the auth gate with auth_mode=register,
// and notify renders the server list (notify.items/items) or the empty state.
package user

import (
	"embed"
	"html/template"
	"io"
)

//go:embed member.html
var memberFS embed.FS

var memberTmpl = template.Must(template.ParseFS(memberFS, "member.html"))

//go:embed reg.html
var regFS embed.FS

var regTmpl = template.Must(template.ParseFS(regFS, "reg.html"))

//go:embed notify.html
var notifyFS embed.FS

var notifyTmpl = template.Must(template.ParseFS(notifyFS, "notify.html"))

// zh-Hans page titles (widget/i18n.twig).
const (
	titlePlays    = "播放历史"
	titleDowns    = "下载记录"
	titlePlog     = "积分记录"
	titleUlog     = "浏览记录"
	titleOrders   = "我的订单"
	titleBuy      = "购买"
	titlePay      = "充值"
	titleMember   = "会员中心"
	titleCheckin  = "签到"
	titlePopedom  = "权限"
	titleBenefits = "会员权益"
	titleUpgrade  = "升级会员"
	titleMall     = "积分商城"
	titleCards    = "卡券"
	titleCash     = "提现"
	titlePortrait = "头像"
	titleReward   = "奖励"
	titleUnbind   = "解除绑定"
	titleReg      = "注册"
	titleNotify   = "站内通知"
)

// MemberPage is the typed model for the member-center shell first screen.
// Every field that reaches the browser is escaped contextually by html/template.
type MemberPage struct {
	Envelope
	// EmptyText overrides the v11 member-shell empty placeholder; empty
	// derives "这里会显示你的{title}".
	EmptyText string `json:"empty_text,omitempty"`
}

// TitleOr returns the resolved page title.
func (p MemberPage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return titleMember
}

// EmptyTextOr returns the empty-state placeholder: the explicit EmptyText, else
// v11's "这里会显示你的{title}".
func (p MemberPage) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return "这里会显示你的" + p.TitleOr()
}

// renderMember executes the generic member-shell template with the given
// default title.
func renderMember(w io.Writer, p MemberPage, title string) error {
	if p.Title == "" {
		p.Title = title
	}
	return memberTmpl.Execute(w, p)
}

// RenderPlays renders the "播放历史" shell.
func RenderPlays(w io.Writer, p MemberPage) error { return renderMember(w, p, titlePlays) }

// RenderDowns renders the "下载记录" shell.
func RenderDowns(w io.Writer, p MemberPage) error { return renderMember(w, p, titleDowns) }

// RenderPlog renders the "积分记录" shell.
func RenderPlog(w io.Writer, p MemberPage) error { return renderMember(w, p, titlePlog) }

// RenderUlog renders the "浏览记录" shell.
func RenderUlog(w io.Writer, p MemberPage) error { return renderMember(w, p, titleUlog) }

// RenderOrders renders the "我的订单" shell.
func RenderOrders(w io.Writer, p MemberPage) error { return renderMember(w, p, titleOrders) }

// RenderOrderInfo renders the order detail shell (v11 pt_member "会员中心").
func RenderOrderInfo(w io.Writer, p MemberPage) error { return renderMember(w, p, titleMember) }

// RenderBuy renders the "购买" shell.
func RenderBuy(w io.Writer, p MemberPage) error { return renderMember(w, p, titleBuy) }

// RenderPay renders the "充值" shell.
func RenderPay(w io.Writer, p MemberPage) error { return renderMember(w, p, titlePay) }

// RenderPaymentWeixin renders the wechat payment shell (v11 pt_member "会员中心").
func RenderPaymentWeixin(w io.Writer, p MemberPage) error { return renderMember(w, p, titleMember) }

// RenderCheckin renders the "签到" shell.
func RenderCheckin(w io.Writer, p MemberPage) error { return renderMember(w, p, titleCheckin) }

// RenderPopedom renders the "权限" shell.
func RenderPopedom(w io.Writer, p MemberPage) error { return renderMember(w, p, titlePopedom) }

// RenderBenefits renders the "会员权益" shell.
func RenderBenefits(w io.Writer, p MemberPage) error { return renderMember(w, p, titleBenefits) }

// RenderUpgrade renders the "升级会员" shell.
func RenderUpgrade(w io.Writer, p MemberPage) error { return renderMember(w, p, titleUpgrade) }

// RenderMall renders the "积分商城" shell.
func RenderMall(w io.Writer, p MemberPage) error { return renderMember(w, p, titleMall) }

// RenderMallOrders renders the mall-orders shell (v11 pt_member "会员中心").
func RenderMallOrders(w io.Writer, p MemberPage) error { return renderMember(w, p, titleMember) }

// RenderCards renders the "卡券" shell.
func RenderCards(w io.Writer, p MemberPage) error { return renderMember(w, p, titleCards) }

// RenderCash renders the "提现" shell.
func RenderCash(w io.Writer, p MemberPage) error { return renderMember(w, p, titleCash) }

// RenderPortrait renders the "头像" shell.
func RenderPortrait(w io.Writer, p MemberPage) error { return renderMember(w, p, titlePortrait) }

// RenderReward renders the "下线奖励" shell (v11 pt_reward "奖励").
func RenderReward(w io.Writer, p MemberPage) error { return renderMember(w, p, titleReward) }

// RenderUnbind renders the "解除绑定" shell (v11 pt_unbind).
func RenderUnbind(w io.Writer, p MemberPage) error { return renderMember(w, p, titleUnbind) }

// RegisterPage is the typed model for the register first screen.
type RegisterPage struct {
	Envelope
	// OAuthProviders lists the third-party register entries (optional).
	OAuthProviders []OAuthProvider `json:"oauth_providers,omitempty"`
	// InviteCode is the optional invite code carried through the form.
	InviteCode string `json:"invite_code,omitempty"`
	// Error carries a localized failure message (e.g. registration disabled).
	Error string `json:"error,omitempty"`
}

// RenderReg executes the register template into w.
func RenderReg(w io.Writer, p RegisterPage) error {
	if p.Title == "" {
		p.Title = titleReg
	}
	return regTmpl.Execute(w, p)
}

// NotifyPage is the typed model for the "站内通知" first screen.
type NotifyPage struct {
	Envelope
	// Items are the server-rendered notifications, newest first.
	Items []NotifyItem `json:"items,omitempty"`
}

// NotifyItem is one notification entry (v11 notify item: title/content/
// created_at).
type NotifyItem struct {
	Title     string `json:"title,omitempty"`
	Content   string `json:"content,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}

// TitleOr returns the page title, defaulting to "站内通知".
func (p NotifyPage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return titleNotify
}

// RenderNotify executes the notification template into w.
func RenderNotify(w io.Writer, p NotifyPage) error {
	if p.Title == "" {
		p.Title = titleNotify
	}
	return notifyTmpl.Execute(w, p)
}
