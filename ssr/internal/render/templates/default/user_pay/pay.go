// Package userpay renders the default theme 会员中心支付确认页 (payment
// confirmation page) — the JavaScript-free first screen of GET /user/pay
// (v11 `theme/default/html/user/pay.twig`, driven by
// app/web/controller/UserPayPages.php::pay(), issue #653 — v10 `user/pay`).
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/user/pay.twig): the first screen — the
// document shell with `class="page-user-pay"` on <body>, the document <title>
// (`theme_lang('title_user_pay', '确认订单') - site.name`), the mobile back
// bar (`.m-nav` → /user/index), the order summary (订单编号 `order.code`,
// 订单金额 `order.price` + 元), the paid branch (order.status == 1 renders the
// `data-order-paid` 该订单已支付完成 hint) and the unpaid branch (a
// `method="post" action="/user/gopay"` form whose hidden `order_id`/`order_code`
// inputs and per-payment-method radio/select rows carry the v11
// `data-payment`/`data-paytype-for`/`data-lang` attributes; the first method is
// `checked`, and a select with sub-options is rendered only when the method has
// non-empty `sub_types`) — is fully server-rendered and escaped by
// html/template. When `pay.pay_types` is empty the page renders the
// `data-payment-none` 暂无可用的支付方式 placeholder instead of the form.
//
// Divergences from v11 (差异单列，不静默改写):
//
//  1. The v11 page ships a jQuery-era IIFE that reads the checked payment
//     method, POSTs `POST /user/gopay` (with `X-Requested-With:
//     XMLHttpRequest` + same-origin credentials) via `MacUserAuth.apiFetch`,
//     and either shows the JSON error in `#pay_tip` or writes the returned
//     redirect/WeChat-QR page into the document. That executable client logic
//     is progressive enhancement and is intentionally absent here: the form
//     keeps v11's inert `onsubmit="return false;"` and the `#btn_submit` button
//     is a plain, non-functional hook for the integrator's Alpine.js wiring
//     (待联调). The `POST /user/gopay` endpoint itself is a real payment action
//     excluded by A02 (不注册), so no request is emitted from this slice.
//  2. pay.twig `{% extends default/html/user/_user_layout.twig %}`: that
//     layout's left member navigation, base.twig header/footer/site-nav, theme
//     switching, jQuery/lazy-load scripts and stylesheets are progressive
//     enhancement owned by the separate `user` package and are intentionally
//     absent here — this slice emits only pay.twig's own blocks (`body_attrs`
//     `class="page-user-pay"` + the `user_content` order/payment markup).
//  3. base.twig includes `default/html/widget/global_iframe.twig`, a
//     third-party analytics iframe. That is a real external URL and is
//     intentionally not reproduced: this module emits no external request and
//     no analytics beacon (无外发).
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
//     （v11 MemberPageGuard::LOGIN_PATH）；`order_code` 不是本人订单或不存在时
//     404（v11 UserPayPages::pay() 抛 HttpException(404)）——不在本切片（页壳
//     渲染），由整合人在 SSR 路由/守卫层接线。
//  2. 数据源：本页首屏数据来自 MemberPayPageService::ownOrder（payment_order
//     本人行）与 PayConfigService::get() 的 pay_types（仅展示白名单，不含任何
//     密钥/商户号/appid/网关地址），由整合人把内部 trade 读模型映射进 Order /
//     PayTypes；本切片只定义渲染契约。
//  3. 提交按钮的 gopay 交互是 JS 渐进增强，POST /user/gopay 属 A02 排除的收款
//     动作，不注册、不接线；渲染契约保留 data 属性与隐藏字段供前端识别。
//  4. render.Render 的 embed 通配不递归 templates/default/html-user-pay-twig/*.html，
//     需整合人扩展 render 的 dispatch 或让内部页面 API 直接调用本包 Render。
//
// The directory is named "default/html-user-pay-twig" (mirroring the theme id
// and page id); hyphens are not valid Go package identifiers, so the package is
// named userpay.
package userpay

import (
	"embed"
	"html/template"
	"io"
)

// defaultLang is the <html lang> attribute default (v11 base layout
// `lang|default('zh-Hans')`; the default theme enables zh-Hans).
const defaultLang = "zh-Hans"

// defaultTitlePrefix is the zh-Hans document <title> prefix (v11
// `theme_lang('title_user_pay', '确认订单')`, the same string as
// string_pay_qrdd). Used when the page API leaves Title empty.
const defaultTitlePrefix = "确认订单"

//go:embed pay.html
var payFS embed.FS

// payTmpl parses the embedded template; ParseFS names it by its base name
// ("pay.html"), the value the internal page API must dispatch to once the
// shared renderer learns to route per theme/page.
var payTmpl = template.Must(template.ParseFS(payFS, "pay.html"))

// Order is the typed model for the member's own pending/paid order, mirroring
// the v11 payment_order row returned by OrderService::legacyFindOwn (id, code,
// price, status) as consumed by pay.twig. Every field reaches the browser via
// html/template contextual escaping.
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
	// Status is the order status (v11 order.status: 0=待支付 / 1=已支付 /
	// 2=已取消预留). Status == 1 renders the paid branch.
	Status int `json:"status"`
}

// IsPaid reports whether the order is paid (v11 pay.twig `order.status == 1`).
// Status 0 (待支付) and 2 (已取消预留) both render the unpaid form branch,
// faithful to v11's `{% if order.status == 1 %} … {% else %} … {% endif %}`.
func (o Order) IsPaid() bool { return o.Status == 1 }

// SubType is one sub-channel option of a payment method (v11 pay.twig
// `method.sub_types[]`: {value,label,label_key}, from PayConfigService::get()).
type SubType struct {
	// Value is the sub-channel value submitted as `paytype` (v11 t.value).
	Value string `json:"value"`
	// Label is the sub-channel display label (v11 t.label).
	Label string `json:"label"`
	// LabelKey is the language-pack key (v11 t.label_key); when non-empty the
	// option carries `data-lang` so the front can resolve the per-language
	// label, otherwise the option has no data-lang (v11
	// `t.label_key|default('')`).
	LabelKey string `json:"label_key,omitempty"`
}

// HasLabelKey reports whether the option carries a data-lang key (v11 pay.twig:
// only a non-empty t.label_key renders the data-lang attribute).
func (s SubType) HasLabelKey() bool { return s.LabelKey != "" }

// PayMethod is one enabled payment method (v11 pay.pay_types[]: code + name +
// optional sub_types, from PayConfigService::get()). `icon`, `enabled`,
// `is_login`, `user_points`, `min`, `scale` and `card` from the pay-config
// envelope are not consumed by pay.twig and are not modelled here.
type PayMethod struct {
	// Code is the channel key (v11 method.code, e.g. alipay/weixin/codepay),
	// echoed into the radio value and data-payment/data-paytype-for.
	Code string `json:"code"`
	// Name is the display name (v11 method.name, e.g. 支付宝/微信/码支付).
	Name string `json:"name"`
	// SubTypes are the sub-channels (v11 method.sub_types); empty omits the
	// select.
	SubTypes []SubType `json:"sub_types,omitempty"`
}

// Page is the typed model for the default theme 支付确认页 first screen
// (v11 UserPayPages::pay(): site/name + order + pay.pay_types). Every field
// that reaches the browser is escaped contextually by html/template.
type Page struct {
	// SiteName is site.name (v11 site.name), appended to the document <title>.
	SiteName string `json:"site_name,omitempty"`
	// Title is an explicit document <title> override. When empty it is derived
	// from the title_user_pay prefix and SiteName (v11
	// `title_user_pay - site.name`).
	Title string `json:"title,omitempty"`
	// Robots is the robots meta directive (member pages have none by default).
	Robots string `json:"robots,omitempty"`
	// Lang is the <html lang> attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Order is the member's own order (v11 order). It is a required value: the
	// page is login-gated and the guard 404s a missing/foreign order before
	// this render runs.
	Order Order `json:"order"`
	// PayTypes are the enabled payment methods (v11 pay.pay_types). Empty
	// renders the 暂无可用的支付方式 placeholder.
	PayTypes []PayMethod `json:"pay_types,omitempty"`
}

// LangOr returns the effective <html lang> attribute (default zh-Hans).
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// DocumentTitle resolves the document <title> (v11
// `{{ theme_lang('title_user_pay', '确认订单') }} - {{ site.name }}`). An
// explicit Title wins; otherwise the title_user_pay prefix + " - " + SiteName.
// The " - " separator is always emitted, faithful to the Twig expression, so
// an empty SiteName still yields "确认订单 - ".
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	return defaultTitlePrefix + " - " + p.SiteName
}

// Render executes the default theme 支付确认页 template into w.
func Render(w io.Writer, p Page) error {
	return payTmpl.Execute(w, p)
}
