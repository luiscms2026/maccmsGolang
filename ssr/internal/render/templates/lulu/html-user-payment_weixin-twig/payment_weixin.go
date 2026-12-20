// Package paymentweixin renders the lulu (噜噜视频) theme WeChat native-pay QR
// page (v11 POST /user/gopay, driver=weixin → theme/lulu/html/user/
// payment_weixin.twig) as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/lulu/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/lulu/html/user/payment_weixin.twig + widget/icon.twig,
// driven by app/web/controller/UserPayPages.php::gopay()): the first screen —
// the document shell (title = `微信支付 - _doc_site`, meta viewport/referrer/
// theme-color), the mine compact bar (back-to-/user/buy link, the 微信支付
// heading, the theme toggle), and the recharge page body (order summary
// 订单编号/订单金额, the WeChat QR placeholder with data-code-url, the
// completion hint and the 查看充值记录 link) — is fully server-rendered and
// readable/navigable without JavaScript. The QR code itself, the theme toggle
// and the htmx/global shell scripts are progressive enhancement driven by
// JavaScript and are intentionally absent here so the first screen stays
// readable without JS.
//
// Escaping contract (v11 payment_weixin.twig):
//
//   - `payment.code_url` is emitted into the data-code-url attribute. It is a
//     data attribute (never href/src, never navigated) read back by the QR
//     renderer via getAttribute. html/template nevertheless classifies
//     `data-code-url` as a URL attribute (its attrType heuristic treats any
//     data-* name containing "url" as a URL) and would strip the non-http
//     `weixin:` scheme to "#ZgotmplZ". The renderer therefore marks the value
//     as a trusted URL via template.URL (Page.CodeURL) — the documented way to
//     keep a custom scheme — while html/template still HTML-escapes the
//     attribute (e.g. & → &amp;). This matches v11's auto-escape for the
//     realistic `weixin://wxpay/bizpayurl?pr=…` value; the only divergence is
//     that a pathological `"` inside the code URL is URL-encoded (%22) rather
//     than entity-escaped, which is harmless and never occurs in a real code URL.
//   - `payment.out_trade_no` and `payment.total_fee` are plain text and are
//     escaped contextually by html/template (text context), matching v11's
//     auto-escape. `total_fee` arrives pre-formatted ("10.00", v11
//     number_format(price, 2) with two decimals), so the renderer never
//     re-formats a number into a locale-dependent string.
//
// Two structural guarantees, both mirroring v11 exactly (08-member.md E + G08
// and 09-trade.md "用户私有页"):
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php:39), so this model has
//     no Canonical field and the template cannot render one — a canonical URL
//     is structurally impossible.
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     and its subclasses never call PageCacheGate (opt-in), and this page is
//     per-user private data (an order being paid). This package performs no
//     cache read/write either; render is stateless.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//
//  1. 页面守卫：POST /user/gopay 是写操作，v11 经 requireWriteLogin() 校验
//     登录态，未登录 302 /user/login（MemberPageGuard::LOGIN_PATH）。本切片
//     只渲染二维码页壳，登录门闸与 CSRF 校验由整合人在 SSR 路由/守卫层接线。
//  2. 数据来源：本页在 v11 由 gopay() 发起真实微信收款后返回 `payment`
//     {code_url,total_fee,out_trade_no}。按 A02「支付仅配置」，Go 侧不移植
//     支付驱动、不生成真实 pay_url、不调 PaymentDriverRegistry；若整合人日后
//     接线本页，code_url 只能来自合成替身（测试/演示），total_fee/out_trade_no
//     来自 D09 的 payment_order。本切片只是展示模板，不做任何支付语义。
//  3. render.Render 的 embed 通配目前不递归 templates/lulu/*.html，本包模板
//     尚未进入受信模板集，需整合人扩展 render 的 dispatch 或让内部页面 API
//     直接调用本包的 Render。
//  4. 二维码绘制（window.qrcode → createSvgTag）、主题切换（data-k-theme-toggle）
//     与 base.twig 全局壳（侧栏/顶栏/底栏/页脚/全局脚本）是 JS/主题层渐进
//     增强，需要整合人接上前台主题脚本；`hide_tabbar/show_topnav=false/
//     hide_site_ads/hide_site_footer` 这些壳开关由主题层按本页语义应用。
package paymentweixin

import (
	"embed"
	"fmt"
	"html/template"
	"io"
)

//go:embed payment_weixin.html
var pageFS embed.FS

// pageTmpl parses the embedded template; ParseFS names it by its base name
// ("payment_weixin.html"), the value the internal page API must dispatch to
// once the shared renderer learns to route per theme/page. The FuncMap provides
// the helper v11 payment_weixin.twig needs that html/template does not have
// natively: the lulu inline SVG icon renderer (widget/icon.twig).
var pageTmpl = template.Must(template.New("payment_weixin.html").Funcs(template.FuncMap{
	"svgIcon": svgIcon,
}).ParseFS(pageFS, "payment_weixin.html"))

// defaultAssetBase is the built-in lulu theme asset prefix: v11's asset() for
// the built-in pack resolves to /theme/{pack}/asset.
const defaultAssetBase = "/theme/lulu/asset"

// mineCSS is the v11 lulu member-center stylesheet URL (payment_weixin.twig
// page_css block: asset('css/lulu-mine.css')?v=1794762903).
const mineCSS = defaultAssetBase + "/css/lulu-mine.css?v=1794762903"

// userPayCSS is the v11 lulu member-pay stylesheet URL (payment_weixin.twig
// page_css block: asset('css/lulu-user-pay.css')?v=1794743000).
const userPayCSS = defaultAssetBase + "/css/lulu-user-pay.css?v=1794743000"

// iconBodies maps icon.twig names to their inner SVG path markup. These are
// static, trusted strings (never user input); svgIcon embeds them into the
// fixed inline-SVG shell of icon.twig.
var iconBodies = map[string]string{
	"chevronL": `<path d="m15 18-6-6 6-6"/>`,
	"moon":     `<path fill="currentColor" stroke="none" fill-rule="evenodd" d="M9.528 1.718a.75.75 0 0 1 .162.819A8.97 8.97 0 0 0 9 6a9 9 0 0 0 9 9 8.97 8.97 0 0 0 3.463-.69.75.75 0 0 1 .981.98 10.503 10.503 0 0 1-9.694 6.46c-5.799 0-10.5-4.7-10.5-10.5 0-4.368 2.667-8.112 6.46-9.694a.75.75 0 0 1 .818.162Z" clip-rule="evenodd"/>`,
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

// Page is the typed model for the lulu theme WeChat native-pay QR first screen.
// Every field that reaches the browser is escaped contextually by html/template
// (text or data-attribute context).
type Page struct {
	// Title is the explicit document <title>. When empty, DocTitle falls back
	// to "微信支付 - {SiteName}" (v11 block title `_title ~ ' - ' ~ _doc_site`).
	Title string `json:"title,omitempty"`
	// SiteName is the brand/site name used as the <title> suffix (v11
	// lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Payment is the WeChat payment envelope produced by the (unwired) gopay
	// flow: the native-pay code URL, the pre-formatted amount and the order
	// code. Zero-value renders an empty (but well-formed) page.
	Payment Payment `json:"payment"`
}

// Payment is the v11 `payment` envelope built by UserPayPages::gopay() when the
// driver is WeChat. The render slice never derives any of these values itself.
type Payment struct {
	// CodeURL is the WeChat native-pay code URL (v11 pay_url), emitted into the
	// data-code-url attribute and consumed by the client-side QR renderer. In Go
	// it can only be synthetic (A02: no real payment driver is ported).
	CodeURL string `json:"code_url,omitempty"`
	// TotalFee is the pre-formatted order amount, e.g. "10.00" (v11
	// number_format(order.price, 2, '.', '')). It is rendered verbatim.
	TotalFee string `json:"total_fee,omitempty"`
	// OutTradeNo is the order code (v11 order.code).
	OutTradeNo string `json:"out_trade_no,omitempty"`
}

// DocTitle returns the document <title>: an explicit Title wins, otherwise
// "微信支付 - {SiteName}", otherwise just "微信支付" (v11
// `_title ~ ' - ' ~ _doc_site` with _title = 微信支付 and empty components
// omitted so a missing site never leaves a dangling separator).
func (p Page) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	if p.SiteName != "" {
		return "微信支付 - " + p.SiteName
	}
	return "微信支付"
}

// LangAttr returns the html lang attribute value, defaulting to zh-Hans.
func (p Page) LangAttr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return "zh-Hans"
}

// MineCSS returns the lulu-mine.css asset URL (v11 payment_weixin.twig
// page_css block).
func (Page) MineCSS() string { return mineCSS }

// UserPayCSS returns the lulu-user-pay.css asset URL (v11 payment_weixin.twig
// page_css block).
func (Page) UserPayCSS() string { return userPayCSS }

// CodeURL returns the WeChat native-pay code URL as a trusted template.URL so
// html/template does not strip the non-http `weixin:` scheme (see the package
// escaping contract). The value is still HTML-escaped for the attribute
// context; it is never navigated, only read back by the theme-layer QR renderer.
func (p Page) CodeURL() template.URL { return template.URL(p.Payment.CodeURL) }

// Render executes the lulu theme WeChat native-pay QR template into w.
func Render(w io.Writer, p Page) error {
	return pageTmpl.Execute(w, p)
}
