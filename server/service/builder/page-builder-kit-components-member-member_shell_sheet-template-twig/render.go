package membershellsheet

import (
	"bytes"
	"embed"
	"html/template"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the member_shell_sheet template. Dynamic text (title, user name,
// group) is escaped contextually by html/template; href/src URLs pass the
// html/template URL-scheme filter; the injected sub-block HTML is template.HTML
// and is emitted verbatim (the v11 safe-Markup capture contract).
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// view is the fully-resolved template data model.
type view struct {
	Guest    bool // pb-member-shell--guest modifier
	Active   string
	LoggedIn bool

	HeaderBackHref string
	ShowHub        bool
	Title          string
	TitleLang      string // "" = no data-lang on the h1 title
	MnavSearch     bool

	Avatar     template.HTML
	UserName   string
	GroupName  string
	UserPoints int
	VipExpiry  bool
	ExpiryDate string
	HubMenu    template.HTML

	Body template.HTML

	ProfileCard template.HTML
	Nav         template.HTML
	PromoHref   string

	Redirect bool
	CrownSrc string
	AuthExt  string
}

// Render executes the member_shell_sheet template into w for cfg. It mirrors
// the v11 template: the props default chains and legacy aliases are applied,
// the logged-in shell / guest-redirect branch is selected, the sub-blocks are
// rendered through the injected renderers, and every dynamic text/URL value is
// escaped by html/template. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	return tmpl.Execute(w, buildView(cfg))
}

func buildView(cfg Config) view {
	active := effectiveActive(cfg.Props, cfg.Legacy)
	requireLogin := effectiveRequireLogin(cfg.Props)
	logged := cfg.User.UserID != 0
	showHub := effectiveShowHub(cfg.Props, cfg.Legacy, active)
	title := effectiveTitle(cfg.Props, cfg.Legacy)
	mnavSearch := effectiveMnavAction(cfg.Props, cfg.Legacy) == "search"
	routes := normalizeRoutes(cfg.Routes)

	headerBackHref := routes.Path
	if !showHub {
		headerBackHref = routes.UserIndex
	}

	// The h1 data-lang is emitted only when title_lang is non-empty AND
	// mac_i18n_key(title, title_lang) is non-empty (template.twig: `{% if
	// title_lang and mac_i18n_key(title, title_lang) %} data-lang=...`).
	titleLang := effectiveTitleLang(cfg.Props, cfg.Legacy)
	if titleLang == "" || i18nKey(cfg, title, titleLang) == "" {
		titleLang = ""
	}

	endTime := cfg.User.UserEndTime
	now := cfg.Now
	if now.IsZero() {
		now = time.Now()
	}
	vipExpiry := endTime > now.Unix()
	expiryDate := ""
	if vipExpiry {
		expiryDate = time.Unix(endTime, 0).Format("2006-01-02")
	}

	return view{
		Guest:    !logged && requireLogin,
		Active:   active,
		LoggedIn: logged,

		HeaderBackHref: headerBackHref,
		ShowHub:        showHub,
		Title:          title,
		TitleLang:      titleLang,
		MnavSearch:     mnavSearch,

		Avatar:     renderAvatar(cfg),
		UserName:   cfg.User.UserName,
		GroupName:  cfg.User.GroupName,
		UserPoints: cfg.User.UserPoints,
		VipExpiry:  vipExpiry,
		ExpiryDate: expiryDate,
		HubMenu:    renderHubMenu(cfg, active),

		Body: renderBody(cfg),

		ProfileCard: renderProfileCard(cfg),
		Nav:         renderNav(cfg, active),
		PromoHref:   routes.UserUpgrade,

		Redirect: requireLogin,
		CrownSrc: routes.PathTpl + "asset/img/dialogs/crown.webp",
		AuthExt:  strings.TrimSpace(routes.UserAuthExternalURL),
	}
}

// effectiveActive mirrors p.active|default(active|default('index')).
func effectiveActive(p Props, l Legacy) string {
	if p.Active != "" {
		return p.Active
	}
	if l.Active != "" {
		return l.Active
	}
	return ActiveDefault
}

// effectiveTitle mirrors p.title|default(title|default('个人中心')).
func effectiveTitle(p Props, l Legacy) string {
	if p.Title != nil && *p.Title != "" {
		return *p.Title
	}
	if l.Title != nil && *l.Title != "" {
		return *l.Title
	}
	return TitleDefault
}

// effectiveTitleLang mirrors
// p.title_lang|default(title_lang|default((p.title is defined or title is
// defined) ? empty-string : "user_grzx")).
func effectiveTitleLang(p Props, l Legacy) string {
	if p.TitleLang != nil && *p.TitleLang != "" {
		return *p.TitleLang
	}
	if l.TitleLang != nil && *l.TitleLang != "" {
		return *l.TitleLang
	}
	if p.Title != nil || l.Title != nil {
		return ""
	}
	return TitleLangKey
}

// effectiveShowHub mirrors
// p.show_hub is defined ? p.show_hub : (show_hub is defined ? show_hub :
// (active == 'index')).
func effectiveShowHub(p Props, l Legacy, active string) bool {
	if p.ShowHub != nil {
		return *p.ShowHub
	}
	if l.ShowHub != nil {
		return *l.ShowHub
	}
	return active == ActiveDefault
}

// effectiveRequireLogin mirrors p.require_login|default(true) with the
// documented deviation: an explicit false is honored (nil → true).
func effectiveRequireLogin(p Props) bool {
	if p.RequireLogin == nil {
		return true
	}
	return *p.RequireLogin
}

// effectiveMnavAction mirrors p.mnav_action|default(mnav_action|default(empty)).
func effectiveMnavAction(p Props, l Legacy) string {
	if p.MnavAction != "" {
		return p.MnavAction
	}
	if l.MnavAction != "" {
		return l.MnavAction
	}
	return ""
}

// normalizeRoutes fills empty route fields with the kit defaults.
func normalizeRoutes(r Routes) Routes {
	if r.Path == "" {
		r.Path = "/"
	}
	if r.UserIndex == "" {
		r.UserIndex = "/user/index"
	}
	if r.UserUpgrade == "" {
		r.UserUpgrade = "/user/upgrade"
	}
	return r
}

// renderBody mirrors the v11 member-card body: a non-empty slots.body list is
// rendered through the Block renderer (pb_path = path/body/j); otherwise the
// member_body raw fallback is injected verbatim; otherwise empty. A nil Block
// (or a renderer error) contributes no children, mirroring the columns/role
// degradation.
func renderBody(cfg Config) template.HTML {
	if len(cfg.Slots) > 0 {
		var buf bytes.Buffer
		for j, block := range cfg.Slots {
			if cfg.Block == nil {
				continue
			}
			path := cfg.Path + "/body/" + strconv.Itoa(j)
			if err := cfg.Block(&buf, block, path, cfg.Preview); err != nil {
				continue
			}
		}
		return template.HTML(buf.String())
	}
	if cfg.MemberBody != "" {
		return cfg.MemberBody
	}
	return ""
}

// renderAvatar renders the user_avatar.twig shared partial for the hub hero
// (class member-hub__avatar, size 72, no alt). A nil renderer (or a renderer
// error) falls back to the v11 default fallback SVG span (no uploaded
// portrait), so the hub hero always carries an avatar node.
func renderAvatar(cfg Config) template.HTML {
	if cfg.Avatar != nil {
		var buf bytes.Buffer
		if err := cfg.Avatar(&buf, cfg.User.UserID, "member-hub__avatar", 72, ""); err == nil {
			return template.HTML(buf.String())
		}
	}
	return avatarFallbackHTML(72)
}

// renderHubMenu renders the member_hub_menu sub-block; nil (or error) renders
// nothing.
func renderHubMenu(cfg Config, active string) template.HTML {
	if cfg.HubMenu == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := cfg.HubMenu(&buf, active); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}

// renderProfileCard renders the member_profile_card sub-block; nil (or error)
// renders nothing.
func renderProfileCard(cfg Config) template.HTML {
	if cfg.ProfileCard == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := cfg.ProfileCard(&buf, cfg.User); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}

// renderNav renders the member_nav sub-block; nil (or error) renders nothing.
func renderNav(cfg Config, active string) template.HTML {
	if cfg.Nav == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := cfg.Nav(&buf, active); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}

// avatarFallbackHTML is the kit default for a user with no uploaded portrait,
// mirroring the v11 shared user_avatar.twig final `{% else %}` branch for
// class=member-hub__avatar, size=72, alt="". The only dynamic parts are the
// fixed size int and the fixed class, so it is safe to build as a string.
func avatarFallbackHTML(size int) template.HTML {
	s := strconv.Itoa(size)
	return template.HTML(`<span class="member-hub__avatar pb-avatar-fallback" style="width:` + s + `px;height:` + s + `px;" role="img" aria-label="" data-pb-avatar-fallback="1">` +
		`<svg viewBox="0 0 96 96" width="` + s + `" height="` + s + `" aria-hidden="true" focusable="false">` +
		`<circle cx="48" cy="48" r="48" fill="color-mix(in srgb, var(--c-accent) 55%, #ffffff)"/>` +
		`<circle cx="48" cy="36" r="16" fill="#ffffff"/>` +
		`<path d="M16 84c6-18 20-28 32-28s26 10 32 28" fill="#ffffff"/>` +
		`</svg></span>`)
}

// i18nKey resolves mac_i18n_key(text, key) via the resolver; a nil resolver
// falls back to DefaultI18nKey.
func i18nKey(cfg Config, text, key string) string {
	if cfg.I18nKey != nil {
		return cfg.I18nKey(text, key)
	}
	return DefaultI18nKey(text, key)
}

// DefaultI18nKey mirrors v11 PageBuilderMacBridge::macI18nKey for the zh
// strings known to this component (user_grzx → 个人中心). The full
// strings_zh.properties lookup is a shared SSR concern, injected through
// Config.I18nKey.
func DefaultI18nKey(text, key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return key
	}
	zh, known := pbZhString(key)
	if !known {
		if text == key {
			return key
		}
		return ""
	}
	if text == zh {
		return key
	}
	if strings.Contains(zh, "%s") {
		re := "^" + strings.ReplaceAll(regexp.QuoteMeta(zh), "%s", ".*") + "$"
		if regexp.MustCompile(re).MatchString(text) {
			return key
		}
	}
	return ""
}

// pbZhString is the minimal mac_i18n_key zh lookup for the keys this component
// can reference. The full strings_zh.properties map is a shared SSR concern.
func pbZhString(key string) (string, bool) {
	switch key {
	case TitleLangKey:
		return "个人中心", true
	default:
		return "", false
	}
}
