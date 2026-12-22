// Package user_invite renders the lulu (噜噜视频) theme member-center invite page
// (GET /user/invite, v11 UserInvitePage::invite(),
// theme/lulu/html/user/invite.twig) as a server-side, JavaScript-free first
// screen.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. It is not yet wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/lulu/html-user-invite-twig/*), so the internal page API must render
// through this package directly — that wiring is pending integration (待联调).
// It does not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 theme/lulu/html/user/invite.twig (block fragment, rendered
// inside layout/base.twig): the first screen — the document title
// (`inv_title - _doc_site`), the page bar (back-to-home button + title), the
// invite card (kicker, invite code, UID/code invite links with copy buttons and
// a generate-code button), and the invitee stats (累计邀请人数 + the level-1
// downline list or the empty state) — is fully server-rendered. The
// generate-code button and the two copy buttons (data-k-invite-gen /
// data-k-invite-copy) are progressive enhancement driven by the theme script
// and are intentionally inert here so the first screen stays readable and
// navigable without JavaScript (the invite code, the UID link and the code link
// are already rendered server-side and usable).
//
// Two structural guarantees, both mirroring v11 exactly (08-member.md E + G08):
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page, so this model has no Canonical field and the template renders none —
//     a canonical URL is structurally impossible.
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     never calls PageCacheGate (opt-in), so the page is per-user and
//     structurally uncacheable. This package performs no cache read/write
//     either; render is stateless.
//
// Escaping contract (v11 invite.twig auto-escape):
//
//   - The invite code, the UID/code link paths and every invitee field (name,
//     user_name, created_at) are plain text / derived strings; html/template
//     escapes them contextually (text/attribute/URL), so a code or name
//     containing markup is rendered inert rather than injected.
//   - The chevronL back-button icon is a static, trusted inline SVG from
//     widget/icon.twig; svgIcon embeds it verbatim (template.HTML), matching
//     v11's |raw icon output. It never receives user input.
//
// Data mapping (v11 UserInvitePage::invite() + UserInviteService::summary() /
// invitePageList(), plus ThemeRenderer's injected `user` envelope):
//
//   - Page.InviteCode  ← summary.invite_code (fallback user.invite_code),
//     trimmed; the `—` (em dash) is rendered when empty.
//   - Page.UserID      ← user.user_id (fallback user.id); drives the UID link
//     `/user/reg?uid=<id>`.
//   - Page.Invitees    ← invitees.items (level-1 downlines, each with
//     name/user_name/invite_count/sub_count/created_at).
//   - Page.Total       ← invitees.total; Page.InviteCount ←
//     summary.milestone.invite_count — the stats head shows Total when non-zero,
//     otherwise InviteCount (v11 `_total = invitees.total|default(
//     summary.milestone.invite_count|default(0))`).
//
// Deliberate, documented divergences from v11 (matching the sibling lulu
// html-*-twig slices):
//
//   - The full layout/base.twig chrome (side rail, top nav, bottom tabbar,
//     theme scripts and the lulu stylesheet links) is progressive enhancement
//     and is intentionally absent, so the first screen is a standalone document
//     with the k-page shell only. The `nav_active`/`tab_active = 'history'`
//     markers and `hide_site_ads = true` of invite.twig only affect that
//     chrome/ads layer, so they are recorded here and deferred to the
//     integrator's theme layer.
//   - i18n is the zh-Hans first screen only (D2 "先做 zh-Hans", the same scope
//     as the sibling lulu slices); the inv_* strings are fixed zh-Hans constants
//     below and the multi-language T.t() lookup is out of scope.
package user_invite

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"strings"
)

//go:embed invite.html
var inviteFS embed.FS

// inviteTmpl parses the embedded template; ParseFS names it by its base name
// ("invite.html"), the value the internal page API must dispatch to once the
// shared renderer learns to route per theme/page. The FuncMap provides the
// lulu inline SVG icon renderer (widget/icon.twig) the page bar needs.
var inviteTmpl = template.Must(template.New("invite.html").Funcs(template.FuncMap{
	"svgIcon": svgIcon,
}).ParseFS(inviteFS, "invite.html"))

const (
	// defaultLang is the v11 lang.default factory value (zh-Hans first).
	defaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n inv_title (zh-Hans) "邀请好友".
	defaultPageTitle = "邀请好友"
)

// Zh-Hans i18n labels (v11 widget/i18n.twig), used verbatim by the template.
const (
	labelBack     = "返回"              // page_back
	labelKicker   = "我的推广信息"          // inv_kicker
	labelCode     = "邀请码"             // inv_code_label
	labelHint     = "分享链接，邀请好友一起看。"   // inv_hint
	labelGen      = "生成邀请码"           // inv_gen
	labelLinkUID  = "推广链接（UID）"       // inv_link_uid
	labelLinkCode = "推广链接（邀请码）"       // inv_link_code
	labelCopy     = "复制"              // inv_copy
	labelTotal    = "累计邀请人数"          // inv_total
	labelCount    = "邀请"              // inv_count
	labelSub      = "二级"              // inv_sub
	labelEmpty    = "暂时还没有邀请人，快发起邀请吧" // inv_empty
)

// iconBodies maps icon.twig names to their inner SVG path markup. These are
// static, trusted strings (never user input); svgIcon embeds them into the
// fixed inline-SVG shell of icon.twig.
var iconBodies = map[string]string{
	"chevronL": `<path d="m15 18-6-6 6-6"/>`,
}

// svgIcon renders the lulu icon.twig inline-SVG for the named icon at the given
// size. Unknown names render an empty, aria-hidden SVG body, mirroring the v11
// icon.twig fallback when an icon name is absent.
func svgIcon(name string, size int) template.HTML {
	if size <= 0 {
		size = 20
	}
	body := iconBodies[name]
	return template.HTML(fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">%s</svg>`,
		size, size, body))
}

// Page is the typed model for the lulu invite page first screen. Every field
// that reaches the browser is escaped contextually by html/template.
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11
	// lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>. When empty, DocTitle falls back
	// to "{PageTitle|邀请好友} - {SiteName}" (v11 block title
	// `{{ _title }} - {{ _doc_site }}`).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig site
	// description fallback for member pages).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig site keywords
	// fallback for member pages).
	Keywords string `json:"keywords,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// PageTitle is the page bar title and the document-title seed (v11 inv_title,
	// zh-Hans "邀请好友"); empty defaults to "邀请好友".
	PageTitle string `json:"page_title,omitempty"`

	// InviteCode is the member's invite code (v11 summary.invite_code, fallback
	// user.invite_code). It is trimmed on render; empty renders the "—" em dash.
	InviteCode string `json:"invite_code,omitempty"`
	// UserID is the signed-in member id (v11 user.user_id), driving the UID
	// invite link `/user/reg?uid=<id>`.
	UserID int64 `json:"user_id,omitempty"`

	// Total is the level-1 downline count (v11 invitees.total).
	Total int `json:"total,omitempty"`
	// InviteCount is the aggregate invite count (v11 summary.milestone
	// .invite_count), used as the stats-head fallback when Total is 0.
	InviteCount int `json:"invite_count,omitempty"`

	// Invitees are the level-1 downlines (v11 invitees.items, order id desc).
	Invitees []Invitee `json:"invitees,omitempty"`
}

// Invitee is one level-1 downline row (v11 invitePageList item). v11 renders
// each row with its own invite count (邀请) and its level-2 sub count (二级),
// but only the level-1 downline's own identity is shown here — the
// sub_invitees list is carried by the JSON contract and not rendered by this
// page (v11 invite.twig only reads invite_count/sub_count per row).
type Invitee struct {
	// ID is the downline user id (v11 it.id).
	ID int64 `json:"id,omitempty"`
	// Name is the login name (v11 it.name).
	Name string `json:"name,omitempty"`
	// UserName is the display name fallback (v11 it.user_name).
	UserName string `json:"user_name,omitempty"`
	// InviteCount is the downline's own level-1 invite count (v11 it.invite_count).
	InviteCount int `json:"invite_count,omitempty"`
	// SubCount is the downline's level-2 count (v11 it.sub_count).
	SubCount int `json:"sub_count,omitempty"`
	// CreatedAt is the registration time (v11 it.created_at).
	CreatedAt string `json:"created_at,omitempty"`
	// RegTime is the legacy registration-time fallback (v11 it.user_reg_time).
	RegTime string `json:"reg_time,omitempty"`
}

// DocTitle builds the document <title> (v11 "{{ _title }} - {{ _doc_site }}").
// An explicit Title wins; otherwise the page title (PageTitle, default "邀请好友")
// is joined with SiteName. v11 always emits the " - " separator, even when the
// site name is empty.
func (p Page) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	seed := p.PageTitle
	if seed == "" {
		seed = defaultPageTitle
	}
	return seed + " - " + p.SiteName
}

// code returns the trimmed invite code (v11 `...|trim`).
func (p Page) code() string { return strings.TrimSpace(p.InviteCode) }

// HasCode reports whether an invite code exists (v11 `_code != ""`); it drives
// the generate-button hide and the code-link block visibility.
func (p Page) HasCode() bool { return p.code() != "" }

// CodeDisplay returns the invite code to show, or the "—" em dash when empty
// (v11 `_code != "" ? _code : '—'`).
func (p Page) CodeDisplay() string {
	if c := p.code(); c != "" {
		return c
	}
	return "—"
}

// UidPath returns the UID invite link (v11 `_uid_path = '/user/reg?uid=' ~ _uid`).
func (p Page) UidPath() string { return "/user/reg?uid=" + strconv.FormatInt(p.UserID, 10) }

// CodePath returns the invite-code link, or "" when no code exists (v11
// `_code_path = _code != "" ? ('/user/reg?invite_code=' ~ _code) : ""`).
func (p Page) CodePath() string {
	if c := p.code(); c != "" {
		return "/user/reg?invite_code=" + c
	}
	return ""
}

// TotalShown returns the 累计邀请人数 value (v11
// `_total = invitees.total|default(summary.milestone.invite_count|default(0))`):
// Total when non-zero, otherwise InviteCount.
func (p Page) TotalShown() int {
	if p.Total != 0 {
		return p.Total
	}
	return p.InviteCount
}

// DisplayName returns the downline display name (v11
// `it.name|default(it.user_name|default('—'))`).
func (i Invitee) DisplayName() string {
	if i.Name != "" {
		return i.Name
	}
	if i.UserName != "" {
		return i.UserName
	}
	return "—"
}

// UIDLabel returns the "UID" suffix (v11 `it.id|default(it.user_id|default(""))`):
// the id as a string when positive, otherwise "" (the template still renders the
// literal "UID " prefix, matching v11).
func (i Invitee) UIDLabel() string {
	if i.ID > 0 {
		return strconv.FormatInt(i.ID, 10)
	}
	return ""
}

// Time returns the row time (v11 `it.created_at|default(it.user_reg_time|default(""))`).
func (i Invitee) Time() string {
	if i.CreatedAt != "" {
		return i.CreatedAt
	}
	return i.RegTime
}

// Render executes the lulu invite page template into w. Defaults are applied to
// a local copy (language and page title) so the embedded template can read
// fields directly without mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.PageTitle == "" {
		p.PageTitle = defaultPageTitle
	}
	return inviteTmpl.Execute(w, p)
}
