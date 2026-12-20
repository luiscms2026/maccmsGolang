// Package userbuy renders the default theme 在线充值（online recharge）page
// (GET /user/buy, v11 `UserPayPages::buy`,
// `theme/default/html/user/buy.twig` which extends
// `theme/default/html/user/_user_layout.twig`) as a server-side,
// JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed buy page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/user/buy.twig + _user_layout.twig,
// driven by app/web/controller/UserPayPages.php): the first screen — the
// document title (`在线充值 - site.name`), the recharge amount input with the
// `最低 {min} 元` placeholder, the `1 元 = {scale} 金币` ratio hint, the
// enabled payment channel grid (`pay.pay_types`), the recharge-card form
// (`pay.card.enabled` gates the 购买充值卡 link) and the two submit buttons —
// is fully server-rendered. The submit actions (build order POST /user/buy and
// card redeem POST /user/buy?flag=card) are AJAX + CSRF driven by JavaScript
// (`user_scripts` block in buy.twig) and are intentionally absent here so the
// first screen stays readable without JS; the `onsubmit="return false;"`
// attributes are likewise dropped (they are JS).
//
// Structural guarantees, both mirroring v11 exactly:
//
//  1. The buy page never emits <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php:39), so this model has
//     no Canonical field and the template renders none — a canonical URL is
//     structurally impossible, matching the 09-trade.md「用户私有页」口径.
//  2. The buy page never enters the page cache. v11's MemberPageController and
//     its subclasses never call PageCacheGate (opt-in), so the page is
//     per-user and structurally uncacheable. This package likewise performs no
//     cache read/write.
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template; unsafe URL schemes are neutralized in href
// attributes (javascript: becomes #ZgotmplZ). The recharge amount (`Min`) is
// carried as a string so the server renders the exact normalized display
// ("10" or "10.5", v11 `YuanAmount::normalize`) without float formatting
// drift; the template only ever displays it, never parses it.
//
// V/G 对照（本切片为 SSR 页壳组件，非整站）：V = routes.tsv #1010 GET
// /user/buy（UserPayPages/buy，本模板）、#1011 POST /user/buy（UserPayPages/
// buySubmit，AJAX+CSRF，未接线）、V36709 GET /api/trade/pay-config（min/scale/
// pay_types/card 展示白名单的数据源）；G = TestD09/G02 充值下单定价（本页展示
// 的 min/scale 语义，只报价展示、不入账）。
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. 页面守卫：GET /user/buy 允许游客（v11 issue #1300，guestAllowedGetActions
//     含 buy），POST /user/buy 要求登录 —— 不在本切片（页壳渲染），由整合人在
//     SSR 路由/守卫层接线。
//  2. render.Render 的 embed 通配目前不递归 templates/default/*.html，本包模板
//     尚未进入受信模板集，需整合人扩展 render 的 dispatch 或让内部页面 API
//     直接调用本包的 Render。
//  3. 建单/充值卡提交（POST /user/buy）、支付方式选择、充值卡购买跳转等 JS
//     渐进增强，需整合人接上前台内部 API 与主题脚本。
package userbuy

import (
	"embed"
	"html/template"
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

// DefaultBuyTitle is the page heading/title source when Title is empty
// (v11 theme_lang('title_user_buy', '在线充值')).
const DefaultBuyTitle = "在线充值"

//go:embed buy.html
var buyFS embed.FS

var buyTmpl = template.Must(template.ParseFS(buyFS, "buy.html"))

// PayMethod is one enabled recharge channel rendered in the payment grid
// (v11 `pay.pay_types`, PayConfigService::get() `code`/`name`; only the
// display code/name reach the template — no merchant id, app id, key or
// gateway URL).
type PayMethod struct {
	// Code is the channel code (v11 method.code, e.g. alipay/weixin), the
	// data-payment marker and the value the submit JS sends as pay_type.
	Code string `json:"code"`
	// Name is the channel display name (v11 method.name, e.g. 支付宝/微信).
	Name string `json:"name"`
}

// CardConfig is the recharge-card config (v11 `pay.card`,
// PayConfigService::get() `card`): enabled is true when card.url is non-empty
// in config.pay.card_url.
type CardConfig struct {
	// Enabled reports whether the 购买充值卡 link renders (v11 pay.card.enabled,
	// config.pay.card_url non-empty).
	Enabled bool `json:"enabled"`
	// URL is the card purchase link (v11 pay.card.url), neutralized by
	// html/template if it carries an unsafe scheme.
	URL string `json:"url,omitempty"`
}

// BuyPage renders GET /user/buy (default theme html/user/buy.twig). The page is
// reachable by guests (issue #1300): the recharge sheet renders for everyone,
// and the login gate on submit is JS-driven — see the package doc. It has no
// Canonical field — see the package doc.
type BuyPage struct {
	// SiteName is site.name, the document <title> fallback when Title is empty.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11: 在线充值 - site.name, the
	// internal page API resolves the full title).
	Title string `json:"title,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Nav is the left member navigation (我的资料/消息中心/…). It reuses the
	// existing page.Item model (Title=label, URL=href).
	Nav []page.Item `json:"nav,omitempty"`

	// Min is the minimum recharge amount in yuan (v11 pay.min), displayed in
	// the `最低 {min} 元` placeholder and the data-min marker. Kept as a string
	// so the server renders the exact normalized display ("10" or "10.5").
	Min string `json:"min,omitempty"`
	// Scale is the points-per-yuan ratio (v11 pay.scale), displayed in the
	// `1 元 = {scale} 金币` hint and the data-scale marker.
	Scale int `json:"scale"`
	// PayTypes are the enabled recharge channels (v11 pay.pay_types); empty
	// renders the 暂无可用的支付方式 placeholder.
	PayTypes []PayMethod `json:"pay_types,omitempty"`
	// Card is the recharge-card config (v11 pay.card); Enabled gates the
	// 购买充值卡 link.
	Card CardConfig `json:"card"`
}

// DocumentTitle returns the document <title>, falling back to the v11
// `在线充值 - site.name` shape and finally to the bare heading.
func (p BuyPage) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	if p.SiteName != "" {
		return DefaultBuyTitle + " - " + p.SiteName
	}
	return DefaultBuyTitle
}

// LangOr returns the <html lang>, falling back to the v11 default "zh-Hans"
// (v11 base layout `lang|default(site.default_lang)`).
func (p BuyPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return "zh-Hans"
}

// HasPayTypes reports whether the payment grid renders real channels (v11
// `for method in pay.pay_types`); false renders the empty placeholder.
func (p BuyPage) HasPayTypes() bool { return len(p.PayTypes) > 0 }

// Render executes the default theme 在线充值 template into w.
func Render(w io.Writer, p BuyPage) error {
	return buyTmpl.Execute(w, p)
}
