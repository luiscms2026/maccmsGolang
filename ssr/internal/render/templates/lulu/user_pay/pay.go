// Package user_pay renders the lulu (噜噜视频) theme member-center payment
// confirmation page (确认支付) — the JavaScript-free first screen of
// GET /user/pay?order_code= (v11 `theme/lulu/html/user/pay.twig`, driven by
// app/web/controller/UserPayPages.php::pay(), issue #653).
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/lulu/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/lulu/html/user/pay.twig + its base.twig shell with
// hide_tabbar/show_topnav=false/hide_site_ads/hide_site_footer): the first
// screen — the document shell (title = `确认支付 - _doc_site`, the page_css
// block loading lulu-mine.css + lulu-user-pay.css), the `data-mine-compact-bar`
// header (back-to-/user/buy chevron, 确认支付 title, theme-toggle moon button),
// and the recharge page body carrying `data-mine-pay data-order-id
// data-order-code data-has-pay data-paid`, the order summary (订单编号/订单金额/
// 到账金币), the paid branch (order.status == 1 renders `data-order-paid`
// 该订单已支付完成 + 查看充值记录) and the unpaid branch (a
// `method="post" action="/user/gopay"` form whose hidden order_id/order_code
// inputs, per-method channel buttons with the v11 data-payment/data-paytype/
// data-paytype-group attributes, alipay/weixin/wechat channel icons and the
// first method/sub-channel pressed states, plus the hidden payment/paytype
// inputs and the 确认支付 submit button) — is fully server-rendered and escaped
// by html/template. When pay is disabled (pay_enabled or pay.enabled false) or
// pay.pay_types is empty the page renders the `data-payment-none`
// 暂无可用的支付方式 placeholder and a disabled submit button.
//
// Divergences from v11 (差异单列，不静默改写):
//
//  1. The v11 page ships a jQuery-era IIFE (only when unpaid) that reads the
//     selected payment method/sub-channel, POSTs `POST /user/gopay` (with
//     `X-Requested-With: XMLHttpRequest` + same-origin credentials) via
//     `MacUserAuth.apiFetch`, and either shows the JSON error in `#pay_tip` or
//     writes the returned redirect/WeChat-QR page into the document. That
//     executable client logic is progressive enhancement and is intentionally
//     absent here: the form keeps v11's method/action and the data-payment/
//     data-paytype/data-paytype-group hooks for the integrator's theme script,
//     but no request is emitted from this slice. The `POST /user/gopay`
//     endpoint itself is a real payment action excluded by A02 (不注册), so no
//     request is emitted from this slice.
//  2. base.twig's full shell (side rail, top nav, bottom tabbar, site footer,
//     theme ads, app-download modal, theme scripts) is progressive enhancement
//     owned by the theme layer. pay.twig sets hide_tabbar=true,
//     show_topnav=false, hide_site_ads=true and hide_site_footer=true, so this
//     slice emits only the compact bar header + the recharge page body — the
//     same structural shell as the sibling lulu user member-center pages.
//  3. base.twig includes `lulu/html/widget/global_iframe.twig`, a third-party
//     analytics iframe (`https://cdn.data-2919.com/dist/table.html`). That is a
//     real external URL and is intentionally not reproduced: this module emits
//     no external request and no analytics beacon (无外发). The seo_meta
//     keywords tag is likewise omitted to match the sibling lulu member-page
//     envelope (only description is carried); the member page has no
//     canonical/alternates.
//
// Two structural guarantees, both mirroring v11 exactly:
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php:39), so this model has
//     no Canonical field and the template renders none — a canonical URL is
//     structurally impossible.
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     and its subclasses never call PageCacheGate (opt-in), so the page is
//     per-user and structurally uncacheable. This package performs no cache
//     read/write.
//
// Amounts: `order.price` is rendered verbatim as the v11 pre-formatted decimal
// string (e.g. "10.00", from payment_order.price decimal(12,2) via
// OrderService::legacyFindOwn). This package never parses price into a float
// and never recomputes it (09-trade.md: 禁 float 参与金额判定).
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. 页面守卫：未登录访问 /user/pay 由 08-member 的登录守卫 302 到 /user/login
//     （v11 MemberPageGuard::LOGIN_PATH）；`order_code` 不是本人订单、格式非法
//     （非 ^[0-9A-Za-z]{1,30}$）或不存在时 404（v11 UserPayPages::pay() 抛
//     HttpException(404)）——不在本切片（页壳渲染），由整合人在 SSR 路由/守卫层
//     接线。
//  2. 数据源：本页首屏数据来自 MemberPayPageService::ownOrder（payment_order
//     本人行 id/code/price/points/status）与 PayConfigService::get() 的
//     enabled + pay_types（仅展示白名单：code/name/icon + codepay/epay/zhapay/
//     jeepay 子渠道 value/label；不含任何密钥/商户号/appid/网关地址），由整合人
//     把内部 trade 读模型映射进 Order/Pay/PayMethod/SubType；本切片只定义渲染
//     契约。
//  3. 提交按钮的 gopay 交互是 JS 渐进增强，POST /user/gopay 属 A02 排除的收款
//     动作，不注册、不接线；渲染契约保留 data 属性与隐藏字段供前端识别。
//  4. render.Render 的 embed 通配不递归 templates/lulu/html-user-pay-twig/*.html，
//     需整合人扩展 render 的 dispatch 或让内部页面 API 直接调用本包 Render。
//
// The directory is named "lulu/html-user-pay-twig" (mirroring the theme id and
// page id); hyphens are not valid Go package identifiers, so the package is
// named userpay.
package user_pay

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strings"
)

// defaultLang is the <html lang> attribute default (v11 base layout
// `site.default_lang|default('zh-Hans')`).
const defaultLang = "zh-Hans"

// defaultTitlePrefix is the zh-Hans document <title> prefix (v11 pay.twig
// `{% set _title = '确认支付' %}`).
const defaultTitlePrefix = "确认支付"

// defaultAssetBase is the built-in lulu theme asset prefix: v11's asset() for
// the built-in pack resolves to /theme/{pack}/asset.
const defaultAssetBase = "/theme/lulu/asset"

// The v11 pay.twig page_css block and channel icon asset URLs.
const (
	mineCSS    = defaultAssetBase + "/css/lulu-mine.css?v=1794762903"
	userPayCSS = defaultAssetBase + "/css/lulu-user-pay.css?v=1794743003"
	alipayImg  = defaultAssetBase + "/images/pay/alipay.png"
	wechatImg  = defaultAssetBase + "/images/pay/wechat.png"
)

//go:embed pay.html
var payFS embed.FS

// iconBodies maps lulu icon.twig names to their inner SVG path markup. These
// are static, trusted strings (never user input); svgIcon embeds them into the
// fixed inline-SVG shell of icon.twig.
var iconBodies = map[string]string{
	"chevronL": `<path d="m15 18-6-6 6-6"/>`,
	"moon":     `<path fill="currentColor" stroke="none" fill-rule="evenodd" d="M9.528 1.718a.75.75 0 0 1 .162.819A8.97 8.97 0 0 0 9 6a9 9 0 0 0 9 9 8.97 8.97 0 0 0 3.463-.69.75.75 0 0 1 .981.98 10.503 10.503 0 0 1-9.694 6.46c-5.799 0-10.5-4.7-10.5-10.5 0-4.368 2.667-8.112 6.46-9.694a.75.75 0 0 1 .818.162Z" clip-rule="evenodd"/>`,
	"check":    `<path d="m5 12.5 4.5 4.5L19 7"/>`,
}

// payTmpl parses the embedded template; ParseFS names it by its base name
// ("pay.html"), the value the internal page API must dispatch to once the
// shared renderer learns to route per theme/page. svgIcon is registered as a
// template function so the compact-bar and selection icons render inline.
var payTmpl = template.Must(template.New("pay.html").Funcs(template.FuncMap{
	"svgIcon": svgIcon,
}).ParseFS(payFS, "pay.html"))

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

// Order is the typed model for the member's own pending/paid order, mirroring
// the v11 payment_order row returned by OrderService::legacyFindOwn (id, code,
// price, points, status) as consumed by pay.twig. Every field reaches the
// browser via html/template contextual escaping.
type Order struct {
	// ID is the order id (v11 order.id), echoed into data-order-id and the
	// hidden order_id input.
	ID int64 `json:"id"`
	// Code is the order code (v11 order.code, varchar30), echoed into
	// data-order-code and the hidden order_code input.
	Code string `json:"code"`
	// Price is the pre-formatted amount string (v11 order.price, e.g. "10.00"
	// from payment_order.price decimal(12,2)). Rendered verbatim, never parsed
	// into float.
	Price string `json:"price"`
	// Points is the credited points (v11 order.points, unsigned int). It is a
	// pointer so "points is defined" (v11 `_order.points is defined`) is
	// preserved: a nil pointer omits the 到账金币 row.
	Points *int64 `json:"points,omitempty"`
	// Status is the order status (v11 order.status: 0=待支付 / 1=已支付 /
	// 2=已取消预留). Status == 1 renders the paid branch.
	Status int `json:"status"`
}

// IsPaid reports whether the order is paid (v11 pay.twig `order.status == 1`).
// Status 0 (待支付) and 2 (已取消预留) both render the unpaid form branch,
// faithful to v11's `{% if _paid %} … {% else %} … {% endif %}`.
func (o Order) IsPaid() bool { return o.Status == 1 }

// HasPoints reports whether the order carries a points value (v11 pay.twig
// `{% if _order.points is defined %}`). A real payment_order always has a
// points column, but the "points is defined" guard distinguishes the empty
// order envelope, so a nil Points omits the 到账金币 row.
func (o Order) HasPoints() bool { return o.Points != nil }

// SubType is one sub-channel option of a payment method (v11 pay.twig
// `method.sub_types[]`: {value,label}, from PayConfigService::get() for the
// codepay/epay/zhapay/jeepay drivers). lulu pay.twig renders only value and
// label (and derives the channel icon from label); label_key is not consumed.
type SubType struct {
	// Value is the sub-channel value submitted as `paytype` (v11 t.value).
	Value string `json:"value"`
	// Label is the sub-channel display label (v11 t.label), also used to pick
	// the alipay/wechat subtype icon.
	Label string `json:"label"`
}

// PayMethod is one enabled payment method (v11 pay.pay_types[]: code + name +
// optional icon + optional sub_types, from PayConfigService::get()). `enabled`,
// `is_login`, `user_points`, `min`, `scale` and `card` from the pay-config
// envelope are not consumed by pay.twig and are not modelled here.
type PayMethod struct {
	// Code is the channel key (v11 method.code, e.g. alipay/weixin/codepay),
	// echoed into data-payment, data-paytype-group and the hidden payment
	// input.
	Code string `json:"code"`
	// Name is the display name (v11 method.name, e.g. 支付宝/微信/码支付).
	Name string `json:"name"`
	// Icon is the optional custom channel icon URL (v11 method.icon); when
	// non-empty it wins over the alipay/weixin built-in fallbacks.
	Icon string `json:"icon,omitempty"`
	// SubTypes are the sub-channels (v11 method.sub_types); empty omits the
	// sub-channel group.
	SubTypes []SubType `json:"sub_types,omitempty"`
}

// Pay is the pay-config envelope subset consumed by pay.twig: `pay.enabled`
// and `pay.pay_types` (v11 `_pay = pay|default({})`).
type Pay struct {
	// Enabled is pay.enabled (v11 `_pay.enabled|default(true)`). A nil pointer
	// means "not set" and defaults to true.
	Enabled *bool `json:"enabled,omitempty"`
	// PayTypes are the enabled payment methods (v11 pay.pay_types).
	PayTypes []PayMethod `json:"pay_types,omitempty"`
}

// Page is the typed model for the lulu theme 确认支付 first screen (v11
// UserPayPages::pay(): site/name + order + pay). Every field that reaches the
// browser is escaped contextually by html/template.
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11
	// _doc_site = lulu_brand.name fallback site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is an explicit document <title> override. When empty it is derived
	// from the 确认支付 prefix and SiteName (v11 `确认支付 - _doc_site`).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig site
	// description fallback). Member pages have no canonical/alternates.
	Description string `json:"description,omitempty"`
	// Lang is the <html lang> attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Order is the member's own order (v11 order). It is a required value: the
	// page is login-gated and the guard 404s a missing/foreign order before
	// this render runs.
	Order Order `json:"order"`
	// Pay is the pay-config envelope subset (v11 pay).
	Pay Pay `json:"pay"`
	// PayEnabled is the global pay_enabled flag (v11 `pay_enabled|default(true)`,
	// injected by ThemeExtension from config.pay.enabled). A nil pointer means
	// "not set" and defaults to true.
	PayEnabled *bool `json:"pay_enabled,omitempty"`
}

// LangOr returns the effective <html lang> attribute (default zh-Hans).
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// DocumentTitle resolves the document <title> (v11 `{{ _title }} - {{ _doc_site }}`).
// An explicit Title wins; otherwise the 确认支付 prefix + " - " + SiteName. The
// " - " separator is always emitted, faithful to the Twig expression, so an
// empty SiteName still yields "确认支付 - ".
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	return defaultTitlePrefix + " - " + p.SiteName
}

// MineCSS returns the lulu-mine.css asset URL (v11 pay.twig page_css block).
func (Page) MineCSS() string { return mineCSS }

// UserPayCSS returns the lulu-user-pay.css asset URL (v11 pay.twig page_css).
func (Page) UserPayCSS() string { return userPayCSS }

// AlipayIcon returns the built-in alipay channel icon asset URL.
func (Page) AlipayIcon() string { return alipayImg }

// WechatIcon returns the built-in wechat channel icon asset URL.
func (Page) WechatIcon() string { return wechatImg }

// Enabled mirrors v11 `pay_enabled|default(true) and _pay.enabled|default(true)`:
// both flags default to true when nil, and the methods list is emptied when
// either is false.
func (p Page) Enabled() bool {
	pe := p.PayEnabled == nil || *p.PayEnabled
	ce := p.Pay.Enabled == nil || *p.Pay.Enabled
	return pe && ce
}

// Methods returns the effective payment methods (v11 `_methods`): empty when
// pay is disabled.
func (p Page) Methods() []PayMethod {
	if !p.Enabled() {
		return nil
	}
	return p.Pay.PayTypes
}

// HasPay reports whether any payment method is available (v11
// `_methods|length ? '1' : '0'` for data-has-pay, and the submit disable
// guard).
func (p Page) HasPay() bool { return len(p.Methods()) > 0 }

// FirstMethodCode returns the first method's code for the hidden payment input
// (v11 `_methods[0].code`); empty when there is no method.
func (p Page) FirstMethodCode() string {
	if m := p.Methods(); len(m) > 0 {
		return m[0].Code
	}
	return ""
}

// IsAlipayLabel mirrors v11 `'支付宝' in t.label or 'alipay' in t.label|lower`.
func (Page) IsAlipayLabel(label string) bool {
	if strings.Contains(label, "支付宝") {
		return true
	}
	return strings.Contains(strings.ToLower(label), "alipay")
}

// IsWechatLabel mirrors v11 `'微信' in t.label or 'wechat' in t.label|lower or
// 'weixin' in t.label|lower`.
func (Page) IsWechatLabel(label string) bool {
	if strings.Contains(label, "微信") {
		return true
	}
	l := strings.ToLower(label)
	return strings.Contains(l, "wechat") || strings.Contains(l, "weixin")
}

// EnabledOn returns a non-nil pointer to true (pay enabled).
func EnabledOn() *bool { b := true; return &b }

// EnabledOff returns a non-nil pointer to false (pay disabled).
func EnabledOff() *bool { b := false; return &b }

// Render executes the lulu theme 确认支付 template into w.
func Render(w io.Writer, p Page) error {
	return payTmpl.Execute(w, p)
}
