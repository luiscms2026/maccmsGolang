package memberprofilecard

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the member_profile_card template. Every dynamic value the component
// owns is escaped contextually by html/template (user name and group name in
// text context, the href in URL attribute context), so a hostile name, group
// name or URL cannot inject markup or an unsafe URL scheme. The avatar HTML is
// already-escaped by its own producer (the shared user_avatar partial, a
// separate SSR concern) and is emitted as template.HTML, mirroring the v11
// `{% include ... user_avatar.twig %}` verbatim include.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// view is the fully-resolved template data model.
type view struct {
	LoggedIn bool
	// Href is mac_url('user/info') (URL-escaped by html/template).
	Href string
	// UserName is <strong class="member-profile__name"> (text-escaped).
	UserName string
	// GroupName is <span class="member-profile__group"> (text-escaped).
	GroupName string
	// AvatarHTML is the shared user_avatar partial output (already-escaped,
	// emitted verbatim like the v11 include).
	AvatarHTML template.HTML
}

// Render executes the member_profile_card template into w for cfg. It mirrors
// the v11 template: the login guard (user.user_id|default(0)) selects the
// logged-in <a> or the guest <div>, the href is resolved via mac_url (or
// DefaultURL), and the avatar is resolved via the shared partial (or left
// empty). It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	return tmpl.Execute(w, buildView(cfg))
}

// buildView resolves the whole render model.
func buildView(cfg Config) view {
	user := cfg.User
	if user.UserID == 0 {
		// Guest branch: only the static prompt renders; href/name/avatar are
		// not resolved (the v11 template never evaluates them in the else
		// branch).
		return view{LoggedIn: false}
	}
	return view{
		LoggedIn:   true,
		Href:       url(cfg.Resolvers, "user/info"),
		UserName:   user.UserName,
		GroupName:  user.Group.GroupName,
		AvatarHTML: template.HTML(avatarFor(cfg.Resolvers, user.UserID)),
	}
}

// url resolves mac_url(action) via the resolver; a nil resolver falls back to
// DefaultURL.
func url(r *Resolvers, action string) string {
	if r != nil && r.URL != nil {
		return r.URL(action)
	}
	return DefaultURL(action)
}

// avatarFor resolves the shared user_avatar partial for the fixed include args
// {uid, class: "member-profile__avatar", size: 44}. nil = no avatar markup.
func avatarFor(r *Resolvers, uid int64) string {
	if r == nil || r.Avatar == nil {
		return ""
	}
	return r.Avatar(uid, "member-profile__avatar", 44)
}
