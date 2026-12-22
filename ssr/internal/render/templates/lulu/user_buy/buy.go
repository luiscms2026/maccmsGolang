// Package user_buy renders the lulu (噜噜视频) theme member-center wallet
// recharge page (v11 GET /user/buy → UserPayPages::buy() →
// theme/lulu/html/user/buy.twig) as a server-side, JavaScript-free first
// screen.
//
// It is a self-contained feature slice: it owns the typed buy-page model, the
// embedded html/template and the render entrypoint. It is not wired into the
// shared render package (render.Render drives the minimal page.Model against
// templates/*.html and its embed glob does not recurse into
// templates/lulu/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/lulu/html/user/buy.twig, which extends
// lulu/html/layout/base.twig and supplies the `fragment` block): the first
// screen — the document shell (title = `钱包充值 - {site}`, meta description/
// keywords from the site-config fallback), the compact mine-shell header (back
// to /user/plog, title, theme toggle), the recharge page (当前余额, 支付方式
// channels, 充值金额 tiers 30/50/100/300/500/1000, the native
// POST /user/buy order form with hidden price/payment, 查看充值记录 link and
// the optional 充值卡 entry), and the pay-disabled state (支付功能已关闭) — is
// fully server-rendered and readable/navigable without JavaScript. The inline
// buy-form script in v11 (amount/payment selection, AJAX order creation and
// redirect, guest → /user/login?redirect=…) is progressive enhancement and is
// intentionally absent here so the first screen stays JS-free; the native form
// action /user/buy still creates an order without JS (v11 returns a JSON
// envelope to the raw POST, which the JS flow otherwise turns into a redirect —
// a known v11 no-JS degradation reproduced, not "fixed").
//
// The model re-declares the render half of the v11 pay payload
// (app/common/service/trade/PayConfigService::get) instead of importing it,
// because the SSR module and the server module are separate Go modules; the
// integrator maps the internal page API's pay payload straight into Page.
//
// Data-shape notes (all mirrored from v11 buy.twig):
//
//   - `pay.enabled` (PayConfigService) and the `pay_enabled` global
//     (ThemeExtension::getGlobals) are both `(bool)(config.pay.enabled ?? true)`
//     — the same config key — so the template's `pay_enabled|default(true) and
//     _pay.enabled|default(true)` collapses to a single resolved bool, exposed
//     here as Page.PayEnabled.
//   - `_min` is `YuanAmount::normalize(config.pay.min ?? 0)` (Yuan, an int for
//     whole Yuan or a float otherwise); `_display_min` is the literal 30; the
//     tiers are the six literals 30/50/100/300/500/1000; `_default_amount`
//     starts at 100 and is raised to `_min` when 100 < `_min`.
//   - `member_points` renders the zh-Hans literal 金币 (the slice hardcodes the
//     zh-Hans i18n like the sibling lulu slices; lang-parameterised i18n is the
//     integrator's concern).
//
// Two structural guarantees, mirroring v11 (08-member.md E + G08, inherited via
// MemberPageController):
//
//  1. The buy page never emits <link rel="canonical"> and never emits a robots
//     meta — member pages are outside url_rule and outside the page cache.
//  2. The buy page is reachable by guests (issue #1300 guestAllowedGetActions
//     includes `buy`): a guest sees the page with balance 0 and data-logged="0";
//     the POST order creation is still login-gated (v11 requireWriteLogin →
//     302 /user/login).
//
// Out of scope / not wired here (progressive enhancement / theme layer,
// intentionally absent so the first screen stays readable without JS):
//
//   - the inline buy-form script (amount/payment selection, aria-pressed sync,
//     AJAX order creation, guest redirect) — deferred to the theme layer;
//   - the theme-toggle icon sync script and the base.twig shell (side rail,
//     top nav, tab bar, global scripts) — the integrator supplies the shell;
//   - the popup ad slot content (the empty `vv-ad-slot` placeholder is rendered
//     faithfully, but ad filling is the ads layer's job);
//   - the POST /user/buy order creation itself (D09 MemberPayPageService::buy +
//     PayConfigService) — this slice only renders the page.
package user_buy

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strconv"
)

//go:embed buy.html
var buyFS embed.FS

// buyTmpl parses the embedded template; ParseFS names it by its base name
// ("buy.html"), the value the internal page API must dispatch to once the
// shared renderer learns to route per theme/page. The FuncMap provides the
// helpers v11 buy.twig needs that html/template does not have natively: the
// lulu inline SVG icon renderer (widget/icon.twig, with an explicit stroke
// width — crownSolid passes stroke 0) and the Yuan amount formatter.
var buyTmpl = template.Must(template.New("buy.html").Funcs(template.FuncMap{
	"svgIcon": svgIcon,
}).ParseFS(buyFS, "buy.html"))

// Defaults mirroring v11 buy.twig constants.
const (
	// defaultLang is the v11 lang default factory value.
	defaultLang = "zh-Hans"
	// pageTitle is the v11 buy.twig `_title` (钱包充值).
	pageTitle = "钱包充值"
	// displayMin is the v11 `_display_min` literal (the 单笔最低 display floor).
	displayMin = 30
	// maxAmount is the v11 `最高 1000` literal.
	maxAmount = 1000
	// defaultAmount is the v11 `_default_amount` starting value.
	defaultAmount = 100

	// defaultAssetBase is the built-in lulu theme asset prefix (v11 asset()).
	defaultAssetBase = "/theme/lulu/asset"

	// mineCSS and userPayCSS are the two page_css links v11 buy.twig emits
	// (asset('css/lulu-mine.css')?v=1794762903 and
	// asset('css/lulu-user-pay.css')?v=1794765400).
	mineCSS    = defaultAssetBase + "/css/lulu-mine.css?v=1794762903"
	userPayCSS = defaultAssetBase + "/css/lulu-user-pay.css?v=1794765400"

	// alipayIcon and weixinIcon are the fallback channel icons for the two
	// built-in codes (v11 `asset('images/pay/alipay.png')` /
	// `asset('images/pay/wechat.png')`).
	alipayIcon = defaultAssetBase + "/images/pay/alipay.png"
	weixinIcon = defaultAssetBase + "/images/pay/wechat.png"
)

// tierAmounts are the six v11 `_tiers` amounts (Yuan), rendered in order.
var tierAmounts = []int{30, 50, 100, 300, 500, 1000}

// iconBodies maps icon.twig names used by buy.twig to their inner SVG path
// markup. These are static, trusted strings (never user input); svgIcon embeds
// them into the fixed inline-SVG shell of icon.twig.
var iconBodies = map[string]string{
	"chevronL":   `<path d="m15 18-6-6 6-6"/>`,
	"chevronR":   `<path d="m9 18 6-6-6-6"/>`,
	"check":      `<path d="m5 12.5 4.5 4.5L19 7"/>`,
	"moon":       `<path fill="currentColor" stroke="none" fill-rule="evenodd" d="M9.528 1.718a.75.75 0 0 1 .162.819A8.97 8.97 0 0 0 9 6a9 9 0 0 0 9 9 8.97 8.97 0 0 0 3.463-.69.75.75 0 0 1 .981.98 10.503 10.503 0 0 1-9.694 6.46c-5.799 0-10.5-4.7-10.5-10.5 0-4.368 2.667-8.112 6.46-9.694a.75.75 0 0 1 .818.162Z" clip-rule="evenodd"/>`,
	"crownSolid": `<path fill="currentColor" stroke="none" d="M12 2.25 8.8 7.1 3.25 5 4.9 16.5h14.2l1.65-11.5-5.55 2.1L12 2.25z"/><path fill="currentColor" stroke="none" d="M5.75 18.25h12.5v2.75H5.75v-2.75z"/>`,
}

// svgIcon renders the lulu icon.twig inline-SVG for the named icon at the given
// size and stroke width. Unknown names render an empty, aria-hidden SVG body,
// mirroring the v11 icon.twig fallback when an icon name is absent.
func svgIcon(name string, size int, stroke float64) template.HTML {
	if size <= 0 {
		size = 20
	}
	body := iconBodies[name]
	return template.HTML(fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="%s" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">%s</svg>`,
		size, size, formatYuan(stroke), body))
}

// formatYuan renders a Yuan amount the way v11 does when echoing a normalized
// amount: whole amounts have no decimal point ("100"), fractional amounts keep
// up to their significant decimals ("150.5").
func formatYuan(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// PayMethod is one enabled payment channel (v11 pay_types item). Code is the
// channel key used by POST /user/buy/… payment selection; Name is the display
// label; Icon is an optional custom channel icon URL (empty falls back to the
// built-in alipay/weixin images).
type PayMethod struct {
	Code string `json:"code"`
	Name string `json:"name"`
	Icon string `json:"icon,omitempty"`
}

// CardPay is the v11 pay.card entry ({enabled, url}); enabled means
// config.pay.card_url is non-empty.
type CardPay struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url,omitempty"`
}

// Page is the typed model for the lulu theme wallet recharge page. Every field
// that reaches the browser is escaped contextually by html/template.
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11:
	// lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>; when empty DocTitle falls back
	// to "{pageTitle} - {SiteName}".
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig site
	// description fallback).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 widget/seo_meta.twig site keywords
	// fallback).
	Keywords string `json:"keywords,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// PayEnabled is the resolved pay switch (config.pay.enabled ?? true — see
	// the package doc). When false the page renders the 支付功能已关闭 state
	// and suppresses the recharge form.
	PayEnabled bool `json:"pay_enabled"`
	// IsLogin is the resolved member login state (v11 pay.is_login); guests
	// (false) see balance 0 and data-logged="0".
	IsLogin bool `json:"is_login"`
	// UserPoints is the 金币 balance (v11 pay.user_points; 0 for guests).
	UserPoints int64 `json:"user_points,omitempty"`
	// Min is the per-order minimum amount in Yuan (v11 pay.min, normalized by
	// the internal page API).
	Min float64 `json:"min,omitempty"`
	// Scale is the points-per-Yuan scale (v11 pay.scale).
	Scale int `json:"scale,omitempty"`
	// Methods are the enabled payment channels (v11 pay.pay_types).
	Methods []PayMethod `json:"pay_types,omitempty"`
	// Card is the recharge-card entry (v11 pay.card).
	Card CardPay `json:"card,omitempty"`
}

// Tier is one rendered 充值金额 quick tier (v11 `_tiers` filtered by `>= _min`),
// with the v11 aria-pressed pre-selection for the default amount.
type Tier struct {
	Amount  int
	Pressed bool
}

// LangAttr returns the <html lang> attribute, defaulting to "zh-Hans".
func (p Page) LangAttr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// DocTitle returns the document <title> (v11 `{_title} - {_doc_site}`): Title
// when set, otherwise "{钱包充值} - {SiteName}", otherwise "钱包充值".
func (p Page) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	if p.SiteName != "" {
		return pageTitle + " - " + p.SiteName
	}
	return pageTitle
}

// MinValue returns the resolved minimum amount (v11 `_min`). The internal page
// API resolves it (PayConfigService always returns min, normalising an unset
// config to 0).
func (p Page) MinValue() float64 { return p.Min }

// MinAttr returns the data-min attribute value (v11 `data-min="{{ _min }}"`).
func (p Page) MinAttr() string { return formatYuan(p.Min) }

// LoggedAttr returns the data-logged attribute value ("1"/"0").
func (p Page) LoggedAttr() string {
	if p.IsLogin {
		return "1"
	}
	return "0"
}

// HasMethods reports whether any payment channel is rendered.
func (p Page) HasMethods() bool { return len(p.Methods) > 0 }

// HasPayAttr returns the data-has-pay attribute value ("1"/"0").
func (p Page) HasPayAttr() string {
	if p.HasMethods() {
		return "1"
	}
	return "0"
}

// PayDisabledAttr returns the data-pay-disabled attribute value ("0" when pay
// is enabled, "1" when disabled — v11 `_pay_enabled ? '0' : '1'`).
func (p Page) PayDisabledAttr() string {
	if p.PayEnabled {
		return "0"
	}
	return "1"
}

// DefaultAmount returns the v11 `_default_amount`: 100 raised to Min when
// 100 < Min.
func (p Page) DefaultAmount() float64 {
	if defaultAmount < p.Min {
		return p.Min
	}
	return defaultAmount
}

// DefaultAmountAttr returns the formatted default amount (v11
// `{{ _default_amount }}`), used by the confirmation and the hidden price.
func (p Page) DefaultAmountAttr() string { return formatYuan(p.DefaultAmount()) }

// FirstPaymentCode returns the pre-selected payment code (v11 `_methods[0].code`,
// empty when there are no methods).
func (p Page) FirstPaymentCode() string {
	if len(p.Methods) > 0 {
		return p.Methods[0].Code
	}
	return ""
}

// Tiers returns the rendered 充值金额 quick tiers (v11 `_tiers` filtered by
// `amount >= _min`), with the default amount pre-pressed.
func (p Page) Tiers() []Tier {
	def := p.DefaultAmount()
	out := make([]Tier, 0, len(tierAmounts))
	for _, a := range tierAmounts {
		if float64(a) >= p.Min {
			out = append(out, Tier{Amount: a, Pressed: float64(a) == def})
		}
	}
	return out
}

// CardEnabled reports whether the 充值卡 entry renders (v11 `_pay.card.enabled`).
func (p Page) CardEnabled() bool { return p.Card.Enabled }

// ChannelIcon returns the rendered channel icon source for the given method:
// the custom icon when present, otherwise the built-in alipay/weixin image for
// those codes, otherwise "" (v11 buy.twig icon fallback chain).
func (m PayMethod) ChannelIcon() string {
	if m.Icon != "" {
		return m.Icon
	}
	switch m.Code {
	case "alipay":
		return alipayIcon
	case "weixin":
		return weixinIcon
	}
	return ""
}

// Render executes the lulu wallet recharge template into w.
func Render(w io.Writer, p Page) error {
	return buyTmpl.Execute(w, p)
}
