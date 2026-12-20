package payshell

import (
	"embed"
	"html/template"
	"io"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the pay_shell template. Every dynamic value is escaped contextually
// by html/template (route URLs in attribute/URL context, path_tpl-derived asset
// bases in attribute/URL context, the admin-configured contact URL in URL
// context), so a hostile path_tpl or contact URL cannot inject markup. The
// shared include panels are injected verbatim as already-escaped template.HTML
// produced by their owning component/shared packages.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// Panels carries the already-rendered shared includes the v11 pay_shell
// template inlines. Each field is pre-escaped HTML produced by the owning
// component/shared package (page-builder-kit/shared/pay_tabs.twig,
// recharge_panel.twig, vip_panel.twig, pay_overlay.twig, pay_icons_tpl.twig).
// An empty field means the include is omitted — the kit renders the shell
// wrapper without that shared piece (they are separate component tasks).
type Panels struct {
	// PayTabs is the rendered pay_tabs.twig (recharge/VIP tab bar).
	PayTabs template.HTML
	// Recharge is the rendered recharge_panel.twig.
	Recharge template.HTML
	// Vip is the rendered vip_panel.twig.
	Vip template.HTML
	// PayOverlay is the rendered pay_overlay.twig (payment confirmation modal).
	PayOverlay template.HTML
	// PayIconsTpl is the rendered pay_icons_tpl.twig (payment-method SVG template).
	PayIconsTpl template.HTML
}

// Resolvers bundles the SSR/shared concerns the template delegates to (the v11
// maccms/mac_url/tplconfig/user values). A nil Resolvers (or a nil URL) means
// "shared data unavailable", in which case the component degrades exactly as
// the v11 template does with the kit defaults: empty maccms.path / path_tpl,
// the default /user/* URLs, guest login state and no contact-service block.
type Resolvers struct {
	// Path is maccms.path (the site base path); api_base = trim(Path,'/') +
	// "/api.php". Empty is the kit default (api_base "/api.php").
	Path string
	// PathTpl is maccms.path_tpl (the theme template base). Empty is the kit
	// default (shared img/js bases are then bare "page-builder-components/…").
	PathTpl string
	// URL resolves mac_url(action) for the fixed user/* routes (user/login,
	// user/upgrade, user/orders, user/cards, user/benefits). nil = DefaultURL.
	URL func(action string) string
	// IsLogin is user.user_id|default(0) != 0 → data-is-login "1" else "0".
	IsLogin bool
	// ContactURL is tplconfig.theme.contact.url; empty hides the
	// member-pay-service block (the template's `if … is non-empty` gate).
	ContactURL string
	// Panels are the already-rendered shared include panels (pay_tabs /
	// recharge_panel / vip_panel / pay_overlay / pay_icons_tpl).
	Panels Panels
}

// Config is the full render input for pay_shell: the nested designer props,
// the legacy pay_default_tab alias and the shared resolvers.
type Config struct {
	Props  Props  `json:"props"`
	Legacy Legacy `json:"legacy,omitempty"`
	// Resolvers are the shared maccms/mac_url/tplconfig/user values.
	Resolvers *Resolvers `json:"-"`
}

// scriptSrc is the fixed list of pay_shell entry scripts.
var scriptSrc = []string{
	"pay-qrcode.js",
	"member-pay.js",
	"coupon.js",
	"upgrade-ajax.js",
	"seckill.js",
	"upgrade-submit.js",
}

// scriptView is one <script src=… defer> entry.
type scriptView struct {
	Src string // resolved _pay_shell_js + file (URL-escaped)
}

// view is the template data model.
type view struct {
	Variant       string // member-pay-root--<variant> ("default"/"minimal")
	DefaultTab    string // data-default-tab
	URLLogin      string // data-url-login
	URLUpgrade    string // data-url-user-upgrade
	IsLogin       string // data-is-login "0"/"1"
	APIBase       string // api_base prefix for the data-url-* api endpoints
	URLBenefits   string // data-url-benefits (and the 我的权益 nav link)
	PathTpl       string // data-path-tpl
	SharedImgBase string // _pb_shared_img (upgrade/recharge/contact-service bases)
	JSBase        string // _pay_shell_js (script src base)
	PayTabs       template.HTML
	URLOrders     string // 充值记录 link href
	URLCards      string // 卡密充值 link href
	Recharge      template.HTML
	Vip           template.HTML
	PayOverlay    template.HTML
	ContactURL    string // empty hides the member-pay-service block
	PayIconsTpl   template.HTML
	Scripts       []scriptView
}

// Render executes the pay_shell template into w for cfg. It mirrors the v11
// template: the props default chain and legacy alias are applied, variant is
// clamped to default/minimal, the api_base/shared-img/js bases are derived from
// the resolvers, the nav links and conditional contact-service block are
// emitted, and the shared include panels and entry scripts are inlined. It
// performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	return tmpl.Execute(w, buildView(cfg))
}

func buildView(cfg Config) view {
	r := cfg.Resolvers
	variant := effectiveVariant(cfg.Props)
	defaultTab := effectiveDefaultTab(cfg.Props, cfg.Legacy)

	path := ""
	pathTpl := ""
	contactURL := ""
	isLogin := false
	if r != nil {
		path = r.Path
		pathTpl = r.PathTpl
		contactURL = r.ContactURL
		isLogin = r.IsLogin
	}

	apiBase := apiBase(path)
	sharedImgBase := sharedImgBase(pathTpl)
	jsBase := jsBase(pathTpl)

	scripts := make([]scriptView, 0, len(scriptSrc))
	for _, src := range scriptSrc {
		scripts = append(scripts, scriptView{Src: jsBase + src})
	}

	login := "0"
	if isLogin {
		login = "1"
	}

	return view{
		Variant:       variant,
		DefaultTab:    defaultTab,
		URLLogin:      url(r, "user/login"),
		URLUpgrade:    url(r, "user/upgrade"),
		IsLogin:       login,
		APIBase:       apiBase,
		URLBenefits:   url(r, "user/benefits"),
		PathTpl:       pathTpl,
		SharedImgBase: sharedImgBase,
		JSBase:        jsBase,
		PayTabs:       panels(r).PayTabs,
		URLOrders:     url(r, "user/orders"),
		URLCards:      url(r, "user/cards"),
		Recharge:      panels(r).Recharge,
		Vip:           panels(r).Vip,
		PayOverlay:    panels(r).PayOverlay,
		ContactURL:    contactURL,
		PayIconsTpl:   panels(r).PayIconsTpl,
		Scripts:       scripts,
	}
}

// effectiveDefaultTab mirrors the template's
// `p.default_tab|default(pay_default_tab|default('recharge'))` chain. No
// clamping: an unknown (non-empty) value passes through, exactly as the
// template does.
func effectiveDefaultTab(p Props, l Legacy) string {
	if p.DefaultTab != "" {
		return p.DefaultTab
	}
	if l.PayDefaultTab != "" {
		return l.PayDefaultTab
	}
	return DefaultTabRecharge
}

// effectiveVariant mirrors the template's
// `p.variant|default('default')` + `if pay_variant != 'minimal'` clamp: only
// "minimal" survives, everything else (including "", "default" and unknown
// values) becomes "default".
func effectiveVariant(p Props) string {
	if p.Variant == VariantMinimal {
		return VariantMinimal
	}
	return VariantDefault
}

// apiBase mirrors `maccms.path|trim('/') ~ '/api.php'`.
func apiBase(path string) string {
	return strings.Trim(path, "/") + "/api.php"
}

// sharedImgBase mirrors `maccms.path_tpl (default empty) + 'page-builder-components/_shared/img/'`.
func sharedImgBase(pathTpl string) string {
	return pathTpl + "page-builder-components/_shared/img/"
}

// jsBase mirrors `maccms.path_tpl (default empty) + 'page-builder-components/pay_shell/assets/js/'`.
func jsBase(pathTpl string) string {
	return pathTpl + "page-builder-components/pay_shell/assets/js/"
}

// url resolves mac_url(action) via the resolver; a nil resolver falls back to
// DefaultURL.
func url(r *Resolvers, action string) string {
	if r != nil && r.URL != nil {
		return r.URL(action)
	}
	return DefaultURL(action)
}

// DefaultURL returns the kit default route URL, mirroring v11 mac_url for the
// user/* fixed routes (V10UrlBuilder table): "/user/login", "/user/upgrade",
// "/user/orders", "/user/cards", "/user/benefits".
func DefaultURL(action string) string {
	return "/" + strings.Trim(action, "/")
}

// panels returns the injected shared panels, or an empty Panels when there is
// no resolver (kit default: omit the shared pieces).
func panels(r *Resolvers) Panels {
	if r == nil {
		return Panels{}
	}
	return r.Panels
}
