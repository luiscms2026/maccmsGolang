package usermemberhub

import (
	"embed"
	"html/template"
	"io"
	"time"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the user_member_hub template. Every dynamic value the component owns
// is escaped contextually by html/template (hub name / group name / stat
// values in text context, info / buy / login / quick / tile URLs in href
// attribute context, lang keys and icon names in attribute context), so a
// hostile user name, group name or URL cannot inject markup or an unsafe URL
// scheme. The injected avatar HTML and the inline icon SVG bodies are
// already-escaped by their own producer (emitted as template.HTML), mirroring
// the v11 shared-partial includes.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// entryView is one resolved quick / tile item for the template.
type entryView struct {
	Href      string        // resolved mac_url(model) href (URL-escaped)
	IconName  string        // ts-icon--<name> modifier
	IconClass string        // pb-member-hub__quick-svg / pb-member-hub__menu-svg
	IconSVG   template.HTML // inline SVG body (constant)
	Label     string        // visible text (escaped by html/template)
	Lang      string        // data-lang i18n key
}

// view is the fully-resolved template data model.
type view struct {
	// Branch state.
	Guest bool // guest redirect (user.user_id == 0)

	// Hero.
	HubName       string
	AvatarHTML    template.HTML
	HasGroup      bool
	GroupName     string
	GroupIconHTML template.HTML

	// Stats.
	Points          int64
	GroupDisplay    string // 用户组 stat value (group_name or '—')
	HasExpiry       bool   // _end > now (show 到期时间)
	ExpiryDate      string // _end|date('Y-m-d')
	CoinsIconHTML   template.HTML
	VipIconHTML     template.HTML
	CheckinIconHTML template.HTML

	// URLs.
	InfoURL  string // mac_url('user/info')
	BuyURL   string // mac_url('user/buy')
	LoginURL string // mac_url('user/login')

	// Fixed profile-go chevron and the tile arrow chevron (same body).
	ProfileGoHTML template.HTML
	ArrowHTML     template.HTML

	// Loops.
	Quick []entryView
	Tiles []entryView
}

// Render executes the user_member_hub template into w for cfg. It mirrors the
// v11 template: the guest branch is computed from user.user_id, the display
// name default chain is applied (trim(user_nick_name) -> user_name), the
// VIP-expiry comparison is resolved, and every dynamic value the component
// owns is escaped by html/template. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	return tmpl.Execute(w, buildView(cfg))
}

// buildView resolves the whole render model.
func buildView(cfg Config) view {
	if cfg.User.UserID == 0 {
		return view{Guest: true, LoginURL: url(cfg.Resolvers, "user/login")}
	}

	name := hubName(cfg.User)
	now := cfg.Now
	if now == 0 {
		now = time.Now().Unix()
	}
	end := vipEndTime(cfg.User)
	hasExpiry := end > now
	groupName := cfg.User.Group.GroupName

	return view{
		HubName:       name,
		AvatarHTML:    template.HTML(avatarFor(cfg.Resolvers, cfg.User.UserID, name)),
		HasGroup:      groupName != "",
		GroupName:     groupName,
		GroupIconHTML: template.HTML(iconSVGBy["vip"]),

		Points:          cfg.User.UserPoints,
		GroupDisplay:    groupDisplay(groupName),
		HasExpiry:       hasExpiry,
		ExpiryDate:      dateFmt(cfg.Resolvers, end),
		CoinsIconHTML:   template.HTML(iconSVGBy["coins"]),
		VipIconHTML:     template.HTML(iconSVGBy["vip"]),
		CheckinIconHTML: template.HTML(iconSVGBy["checkin"]),

		InfoURL:  url(cfg.Resolvers, "user/info"),
		BuyURL:   url(cfg.Resolvers, "user/buy"),
		LoginURL: url(cfg.Resolvers, "user/login"),

		ProfileGoHTML: template.HTML(iconSVGBy["chevron-right"]),
		ArrowHTML:     template.HTML(iconSVGBy["chevron-right"]),

		Quick: buildEntries(QuickItems(), "pb-member-hub__quick-svg", cfg.Resolvers),
		Tiles: buildEntries(TileItems(), "pb-member-hub__menu-svg", cfg.Resolvers),
	}
}

// buildEntries resolves a fixed entry table into template views.
func buildEntries(items []Entry, iconClass string, r *Resolvers) []entryView {
	out := make([]entryView, 0, len(items))
	for _, it := range items {
		out = append(out, entryView{
			Href:      url(r, it.URLModel),
			IconName:  it.IconName,
			IconClass: iconClass,
			IconSVG:   template.HTML(iconSVGBy[it.IconName]),
			Label:     it.Label,
			Lang:      it.Lang,
		})
	}
	return out
}

// url resolves mac_url(action) via the resolver; a nil resolver falls back to
// DefaultURL.
func url(r *Resolvers, action string) string {
	if r != nil && r.URL != nil {
		return r.URL(action)
	}
	return DefaultURL(action)
}

// avatarFor resolves the shared user_avatar partial for the hero avatar.
func avatarFor(r *Resolvers, uid int64, alt string) string {
	if r == nil || r.Avatar == nil {
		return ""
	}
	return r.Avatar(uid, "pb-member-hub__avatar", 72, alt)
}

// dateFmt mirrors `_end|date('Y-m-d')`. The default is the UTC date; the
// timezone is a shared SSR concern, injected through Resolvers.DateFmt.
func dateFmt(r *Resolvers, unix int64) string {
	if r != nil && r.DateFmt != nil {
		return r.DateFmt(unix)
	}
	return time.Unix(unix, 0).UTC().Format("2006-01-02")
}
