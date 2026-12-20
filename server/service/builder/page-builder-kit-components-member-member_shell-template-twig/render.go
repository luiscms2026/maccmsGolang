package membershell

import (
	"embed"
	"html/template"
	"io"
	"strconv"
	"strings"
	"time"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the member_shell template. Every dynamic value the component owns is
// escaped contextually by html/template (title / user name / group name / stat
// values in text context, home / upgrade / login / back URLs in href attribute
// context, the active member tab in attribute context), so a hostile title,
// name or URL cannot inject markup or an unsafe URL scheme. The injected
// avatar / hub-menu / profile-card / member-nav / slot-block / member-body HTML
// is already-escaped by its own producer (emitted as template.HTML), mirroring
// the v11 `|raw` of member_body and the verbatim sub-component includes.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// view is the fully-resolved template data model.
type view struct {
	// Shell wrapper.
	Guest  bool   // pb-member-shell--guest modifier
	Active string // data-member-active

	// Auth / branch state.
	LoggedIn bool // _logged (user.user_id != 0)
	// RequireLogin is the effective p.require_login|default(true); always true
	// (see effectiveRequireLogin), kept in the view for fidelity.
	RequireLogin bool

	// Header.
	ShowHub   bool   // member-hub vs back-to-profile header
	HomeURL   string // maccms.path (hub branch back link)
	BackURL   string // mac_url('user/index') (non-hub branch back link)
	Title     string // resolved title (non-hub branch)
	TitleLang string // data-lang key on the non-hub title; "" = none
	HasSearch bool   // mnav_action == "search"

	// Hub.
	UserName    string
	GroupName   string
	Points      int64
	HasExpiry   bool   // _end > now (show 到期时间)
	ExpiryDate  string // _end|date('Y-m-d')
	AvatarHTML  template.HTML
	HubMenuHTML template.HTML

	// Body.
	BodyHTML template.HTML

	// Side.
	ProfileCardHTML template.HTML
	MemberNavHTML   template.HTML
	UpgradeURL      string // mac_url('user/upgrade')

	// Guest redirect.
	LoginURL string // mac_url('user/login')
}

// Render executes the member_shell template into w for cfg. It mirrors the v11
// template: the props default chain and legacy aliases are applied, the guest
// class and branch are computed, the header / hub / body / side / guest
// sections are resolved, and every dynamic value the component owns is escaped
// by html/template. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	return tmpl.Execute(w, buildView(cfg))
}

// buildView resolves the whole render model.
func buildView(cfg Config) view {
	active := effectiveActive(cfg.Props, cfg.Legacy)
	title := effectiveTitle(cfg.Props, cfg.Legacy)
	titleLang := effectiveTitleLang(cfg.Props, cfg.Legacy)
	showHub := effectiveShowHub(cfg.Props, cfg.Legacy, active)
	requireLogin := effectiveRequireLogin(cfg.Props)
	mnavAction := effectiveMnavAction(cfg.Props, cfg.Legacy)
	loggedIn := cfg.User.UserID != 0

	now := cfg.Now
	if now == 0 {
		now = time.Now().Unix()
	}

	end := vipEndTime(cfg.User)
	hasExpiry := end > now

	return view{
		Guest:        !loggedIn && requireLogin,
		Active:       active,
		LoggedIn:     loggedIn,
		RequireLogin: requireLogin,

		ShowHub:   showHub,
		HomeURL:   pathOf(cfg),
		BackURL:   url(cfg.Resolvers, "user/index"),
		Title:     title,
		TitleLang: titleDataLang(cfg.Resolvers, title, titleLang),
		HasSearch: mnavAction == "search",

		UserName:    cfg.User.UserName,
		GroupName:   cfg.User.Group.GroupName,
		Points:      cfg.User.UserPoints,
		HasExpiry:   hasExpiry,
		ExpiryDate:  dateFmt(cfg.Resolvers, end),
		AvatarHTML:  template.HTML(avatarFor(cfg.Resolvers, cfg.User.UserID)),
		HubMenuHTML: template.HTML(hubMenuFor(cfg.Resolvers, active)),

		BodyHTML: bodyHTML(cfg),

		ProfileCardHTML: template.HTML(profileCardFor(cfg.Resolvers)),
		MemberNavHTML:   template.HTML(memberNavFor(cfg.Resolvers, active)),
		UpgradeURL:      url(cfg.Resolvers, "user/upgrade"),

		LoginURL: url(cfg.Resolvers, "user/login"),
	}
}

// effectiveActive mirrors p.active|default(active|default('index')).
func effectiveActive(p Props, l Legacy) string {
	if p.Active != nil && *p.Active != "" {
		return *p.Active
	}
	if l.Active != nil && *l.Active != "" {
		return *l.Active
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

// effectiveTitleLang mirrors p.title_lang|default(title_lang|default(…)).
// The template's third fallback `(p.title is defined or title is defined) ?
// "" : 'user_grzx'` is dead code: `title` was already assigned by the preceding
// `{% set title = … %}`, so `title is defined` is always true and the default
// is always "". Reproduced faithfully.
func effectiveTitleLang(p Props, l Legacy) string {
	if p.TitleLang != nil && *p.TitleLang != "" {
		return *p.TitleLang
	}
	if l.TitleLang != nil && *l.TitleLang != "" {
		return *l.TitleLang
	}
	return ""
}

// effectiveShowHub mirrors `p.show_hub is defined ? p.show_hub :
// (show_hub is defined ? show_hub : (active == 'index'))`.
func effectiveShowHub(p Props, l Legacy, active string) bool {
	if p.ShowHub != nil {
		return *p.ShowHub
	}
	if l.ShowHub != nil {
		return *l.ShowHub
	}
	return active == ActiveDefault
}

// effectiveRequireLogin mirrors p.require_login|default(true). Twig's `default`
// filter returns the default for any "empty" value and `false` is empty, so the
// effective value is always true — the prop cannot actually disable the login
// gate (reproduced faithfully; see doc.go).
func effectiveRequireLogin(p Props) bool {
	return true
}

// effectiveMnavAction mirrors p.mnav_action|default(mnav_action|default("")).
func effectiveMnavAction(p Props, l Legacy) string {
	if p.MnavAction != nil && *p.MnavAction != "" {
		return *p.MnavAction
	}
	if l.MnavAction != nil && *l.MnavAction != "" {
		return *l.MnavAction
	}
	return ""
}

// pathOf resolves maccms.path (Config.Path), defaulting to "/".
func pathOf(cfg Config) string {
	if cfg.Path == "" {
		return "/"
	}
	return cfg.Path
}

// url resolves mac_url(action) via the resolver; a nil resolver falls back to
// DefaultURL.
func url(r *Resolvers, action string) string {
	if r != nil && r.URL != nil {
		return r.URL(action)
	}
	return DefaultURL(action)
}

// dateFmt mirrors `_end|date('Y-m-d')`.
func dateFmt(r *Resolvers, unix int64) string {
	if r != nil && r.DateFmt != nil {
		return r.DateFmt(unix)
	}
	return time.Unix(unix, 0).UTC().Format("2006-01-02")
}

// titleDataLang emits the data-lang key on the non-hub title only when
// title_lang is set and mac_i18n_key(title, title_lang) still matches.
func titleDataLang(r *Resolvers, title, titleLang string) string {
	if titleLang == "" {
		return ""
	}
	key := DefaultI18nKey(title, titleLang)
	if r != nil && r.I18nKey != nil {
		key = r.I18nKey(title, titleLang)
	}
	if key == "" {
		return ""
	}
	return titleLang
}

// avatarFor resolves the shared user_avatar partial.
func avatarFor(r *Resolvers, uid int64) string {
	if r == nil || r.Avatar == nil {
		return ""
	}
	return r.Avatar(uid, "member-hub__avatar", 72)
}

// hubMenuFor resolves the member_hub_menu include.
func hubMenuFor(r *Resolvers, active string) string {
	if r == nil || r.HubMenu == nil {
		return ""
	}
	return r.HubMenu(active)
}

// profileCardFor resolves the member_profile_card include.
func profileCardFor(r *Resolvers) string {
	if r == nil || r.ProfileCard == nil {
		return ""
	}
	return r.ProfileCard()
}

// memberNavFor resolves the member_nav include.
func memberNavFor(r *Resolvers, active string) string {
	if r == nil || r.MemberNav == nil {
		return ""
	}
	return r.MemberNav(active)
}

// bodyHTML resolves the member-card body: the slots.body blocks (each rendered
// via Resolvers.Block at pb_path/body/j) or, when empty, the raw MemberBody.
func bodyHTML(cfg Config) template.HTML {
	if len(cfg.Slots) > 0 {
		var b strings.Builder
		for j, child := range cfg.Slots {
			if cfg.Resolvers == nil || cfg.Resolvers.Block == nil {
				continue
			}
			path := strings.TrimRight(cfg.PBPath, "/") + "/body/" + strconv.Itoa(j)
			b.WriteString(cfg.Resolvers.Block(child, path, cfg.Preview))
		}
		return template.HTML(b.String())
	}
	return cfg.MemberBody
}
