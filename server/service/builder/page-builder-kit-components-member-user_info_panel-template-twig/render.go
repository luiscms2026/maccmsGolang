package userinfopaneltemplate

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the user_info_panel template. Every dynamic value the component owns
// is escaped contextually by html/template (username/nick/QQ/question/email/
// phone static text in text context, the hidden csrf token and the
// value="…" attributes in attribute context, and the data-url-*/action/href
// URLs in URL attribute context), so hostile member data cannot inject markup
// or an unsafe URL scheme. The only raw-HTML injection point is Resolvers.Avatar
// (template.HTML), which is the shared user_avatar.twig partial supplied by the
// SSR bridge; the built-in fallback branch is emitted through the template with
// contextual escaping.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// avatarClass / avatarSize are the fixed arguments the user_info_panel template
// passes to the shared user_avatar.twig partial (class 'pb-user-info__avatar-img',
// size 96).
const (
	avatarClass = "pb-user-info__avatar-img"
	avatarSize  = 96
)

// bindRowView is one resolved email/phone bind row.
type bindRowView struct {
	// Show is `msg_ch.<channel> or <bound value>` — the row renders iff true.
	Show bool
	// Bound is whether the member has a bound value (email/phone non-empty).
	Bound bool
	// Value is the bound static value (rendered only when Bound).
	Value string
	// BindHref is the 绑定 link (mac_url('user/bind')?ac=<channel>), rendered
	// only when unbound.
	BindHref string
}

// view is the fully-resolved template data model.
type view struct {
	URLInfo     string // data-url-info + both form actions (mac_url('user/info'))
	URLUnbind   string // data-url-unbind (mac_url('user/unbind'))
	URLPortrait string // data-url-portrait (mac_url('user/portrait'))
	CSRFToken   string // csrf_token|default("")

	AvatarHTML     template.HTML // shared user_avatar.twig output (when resolver present)
	AvatarFallback bool          // emit the partial's fallback branch
	AvatarClass    string        // fallback class ("pb-user-info__avatar-img")
	AvatarSize     int           // fallback size (96)
	AvatarAlt      string        // fallback aria-label (resolved nick/name alt)

	UserName string
	NickName string
	QQ       string
	Question string

	Email bindRowView
	Phone bindRowView
}

// Render executes the user_info_panel template into w for cfg. It mirrors the
// v11 template: props are (trivially) defaulted, the member values and the
// email/phone bind rows are resolved, the avatar is delegated to the shared
// partial (or its fallback), and every dynamic value is escaped by
// html/template. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	cfg = normalizeConfig(cfg)
	return tmpl.Execute(w, buildView(cfg))
}

// normalizeConfig fills empty render inputs with the kit defaults.
func normalizeConfig(cfg Config) Config {
	cfg.Props = cfg.Props.Normalize()
	return cfg
}

// buildView resolves the whole render model.
func buildView(cfg Config) view {
	user := cfg.User

	urlInfo := resolveURL(cfg.Resolvers, "user/info")
	urlUnbind := resolveURL(cfg.Resolvers, "user/unbind")
	urlPortrait := resolveURL(cfg.Resolvers, "user/portrait")
	urlBind := resolveURL(cfg.Resolvers, "user/bind")

	alt := effectiveAlt(user)

	v := view{
		URLInfo:     urlInfo,
		URLUnbind:   urlUnbind,
		URLPortrait: urlPortrait,
		CSRFToken:   cfg.CSRFToken,
		UserName:    user.UserName,
		NickName:    user.UserNickName,
		QQ:          user.UserQQ,
		Question:    user.UserQuestion,
	}

	if cfg.Resolvers != nil && cfg.Resolvers.Avatar != nil {
		v.AvatarHTML = cfg.Resolvers.Avatar(user.UserID, avatarSize, avatarClass, alt)
	} else {
		v.AvatarFallback = true
		v.AvatarClass = avatarClass
		v.AvatarSize = avatarSize
		v.AvatarAlt = alt
	}

	v.Email = buildBindRow(cfg.Channels.Email, user.UserEmail, urlBind, "email")
	v.Phone = buildBindRow(cfg.Channels.Phone, user.UserPhone, urlBind, "phone")

	return v
}

// buildBindRow mirrors the template's `{% if msg_ch.<ch> or <value> %}` row and
// the inner `{% if <value> %}` bound/unbound branches.
func buildBindRow(channelEnabled bool, value, urlBind, ac string) bindRowView {
	row := bindRowView{Value: value, Bound: value != ""}
	row.Show = channelEnabled || row.Bound
	if !row.Bound {
		row.BindHref = urlBind + "?ac=" + ac
	}
	return row
}

// effectiveAlt mirrors the avatar alt chain
// u.user_nick_name|default(u.user_name|default("")): nick, else name, else "".
func effectiveAlt(u User) string {
	if u.UserNickName != "" {
		return u.UserNickName
	}
	return u.UserName
}

// resolveURL resolves mac_url(model) via the resolver; a nil resolver falls
// back to DefaultURL.
func resolveURL(r *Resolvers, model string) string {
	if r != nil && r.URL != nil {
		return r.URL(model)
	}
	return DefaultURL(model)
}
