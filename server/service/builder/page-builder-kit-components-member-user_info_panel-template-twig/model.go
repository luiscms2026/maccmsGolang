package userinfopaneltemplate

import (
	"html/template"
	"strings"
)

// User is the resolved `user` context object (u = user|default({})). It is
// self-contained: this package imports no domain model. The v11 template reads
// only the fields the component consumes; user_answer is deliberately not read
// (the security-answer input is always rendered empty, value="").
type User struct {
	// UserID is u.user_id (the avatar partial's uid; 0 = anonymous).
	UserID int64 `json:"user_id"`
	// UserEmail is u.user_email (the bound email value; empty = unbound).
	UserEmail string `json:"user_email"`
	// UserPhone is u.user_phone (the bound phone value; empty = unbound).
	UserPhone string `json:"user_phone"`
	// UserNickName is u.user_nick_name (the nickname input value and the
	// avatar alt's first default).
	UserNickName string `json:"user_nick_name"`
	// UserName is u.user_name (the static username and the avatar alt's
	// second default).
	UserName string `json:"user_name"`
	// UserQQ is u.user_qq (the QQ input value).
	UserQQ string `json:"user_qq"`
	// UserQuestion is u.user_question (the security-question input value).
	UserQuestion string `json:"user_question"`
}

// MsgChannels is the resolved msg_channels() result ({email, phone}). The v11
// template calls msg_channels() (PageBuilderMacTwigExtension → MsgChannels::
// current/from, reading site mail/sms configuration) and renders each bind
// row iff `msg_ch.<channel> or <bound value>`. This package receives the
// already-resolved booleans; the zero value means both channels disabled.
type MsgChannels struct {
	// Email is msg_ch.email (the site mail channel is configured).
	Email bool `json:"email"`
	// Phone is msg_ch.phone (the site sms channel is configured).
	Phone bool `json:"phone"`
}

// Resolvers bundles the SSR/shared concerns the template delegates to (the v11
// mac_url helper and the shared user_avatar.twig partial). A nil Resolvers (or
// a nil field) means "shared data unavailable", in which case the component
// degrades exactly as the v11 template does with the kit defaults: the fixed
// /user/* URLs and the avatar partial's fallback branch.
type Resolvers struct {
	// URL resolves mac_url(model) (v11 mac_url). It receives the route model
	// (e.g. "user/info", "user/unbind", "user/portrait", "user/bind"). nil =
	// use DefaultURL.
	URL func(model string) string
	// Avatar resolves the shared page-builder-kit/shared/user_avatar.twig
	// partial for the given uid/size/class/alt (mac_get_user_portrait /
	// mac_theme_design().default_avatar / mac_url_img). The user_info_panel
	// template always includes it with class "pb-user-info__avatar-img" and
	// size 96. nil = emit the partial's fallback branch (the inline
	// pb-avatar-fallback SVG), which is what user_avatar.twig renders when
	// there is no uploaded portrait and no theme default avatar.
	Avatar func(uid int64, size int, class, alt string) template.HTML
}

// Config is the full render input for user_info_panel: the designer props
// (empty), the resolved member object, the csrf token, the resolved message
// channels and the resolvers for the SSR/shared concerns.
type Config struct {
	Props Props `json:"props"`
	// User is the resolved member object (u = user|default({})). The zero
	// value renders exactly as an absent user.
	User User `json:"user"`
	// CSRFToken is csrf_token|default("") (the hidden __token__ field).
	CSRFToken string `json:"csrf_token,omitempty"`
	// Channels is the resolved msg_channels() result.
	Channels MsgChannels `json:"msg_channels,omitempty"`

	// Resolvers are the SSR/shared concerns; nil = degrade (see Resolvers).
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults: the component.json props (empty), an
// empty member, no csrf token, no message channels and nil resolvers.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}

// DefaultURL returns the kit default href for a mac_url model, mirroring v11
// mac_url for the user/* fixed routes: "user/info" → "/user/info", etc.
func DefaultURL(model string) string {
	return "/" + strings.Trim(model, "/")
}
