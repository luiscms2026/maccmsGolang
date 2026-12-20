package userbindpanel

import "strings"

// User mirrors the v11 `user` context object (MemberTwigUser::normalize), but
// only the two fields the template consumes: user.user_phone and
// user.user_email (both default empty in the template). This package imports no
// domain model; the SSR/theme bridge supplies the flattened values.
type User struct {
	// Phone is user.user_phone (the currently bound phone number).
	Phone string `json:"phone"`
	// Email is user.user_email (the currently bound email address).
	Email string `json:"email"`
}

// Channels mirrors v11 msg_channels() (MsgChannels::current), the site-config
// derived availability of the email/sms verification channels. The zero value
// (both false) is the faithful "no channel configured" default: MsgChannels
// only reports a channel as open when its driver (and, for email, host/user/
// password) is configured, so an empty config yields {email:false,phone:false}.
type Channels struct {
	// Email is msg_ch.email (the email verification channel is configured).
	Email bool `json:"email"`
	// Phone is msg_ch.phone (the sms verification channel is configured).
	Phone bool `json:"phone"`
}

// Resolvers bundles the SSR/shared concern the template delegates to (the v11
// mac_url helper). A nil Resolvers (or a nil field) means "shared data
// unavailable", in which case the component degrades exactly as the v11
// template does with the kit defaults: the fixed /user/info and /user/bind
// routes.
type Resolvers struct {
	// URL resolves mac_url(model) (v11 mac_url). It receives the URL model
	// ("user/info" or "user/bind"). nil = use DefaultURL.
	URL func(model string) string
}

// Config is the full render input for user_bind_panel: the designer props
// (empty), the controller/SSR-assigned bind state (ac / bind_readonly / user),
// the msg channel availability, the CSRF token and the mac_url resolver.
type Config struct {
	Props Props `json:"props"`

	// AC is the request bind channel (v11 `ac|default('email')`, normalized
	// upstream by UserBindPage to "phone" or "email").
	AC string `json:"ac"`
	// BindReadonly is v11 bind_readonly: whether the selected channel is
	// already bound (user.email/user.phone non-empty upstream).
	BindReadonly bool `json:"bind_readonly"`
	// User is the flattened current-user object (phone/email).
	User User `json:"user"`
	// Channels is msg_channels() (email/phone availability). Zero = both off.
	Channels Channels `json:"channels"`
	// CSRFToken is csrf_token|default('') (the hidden __token__ field value).
	CSRFToken string `json:"csrf_token,omitempty"`

	// Resolvers are the shared mac_url helper; nil = degrade (see Resolvers).
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults: the component.json props (empty),
// bind channel "email", not bound, no user, no channels (both off), no CSRF
// token and no resolvers.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}

// defaultAC is the v11 template's `ac|default('email')` fallback.
const defaultAC = "email"

// normalizeAC mirrors `{% set bind_ac = ac|default('email') %}`: an empty ac
// defaults to "email"; any non-empty value is kept verbatim. The upstream
// controller guarantees "phone" or "email", but the template itself does not
// re-normalize, so neither does this package.
func normalizeAC(ac string) string {
	if ac == "" {
		return defaultAC
	}
	return ac
}

// isPhoneAC mirrors `bind_ac == 'phone'`.
func isPhoneAC(ac string) bool { return ac == "phone" }

// channelOff mirrors `{% set _ch_off = (bind_ac == 'phone' and not msg_ch.phone)
// or (bind_ac != 'phone' and not msg_ch.email) %}`: the selected channel is off
// when its availability flag is false.
func channelOff(ac string, ch Channels) bool {
	if isPhoneAC(ac) {
		return !ch.Phone
	}
	return !ch.Email
}

// DefaultURL returns the kit default href for a mac_url model, mirroring v11
// mac_url for the user/* fixed routes (V10UrlBuilder FIXED table): "user/info"
// → "/user/info", "user/bind" → "/user/bind".
func DefaultURL(model string) string {
	return "/" + strings.Trim(model, "/")
}
