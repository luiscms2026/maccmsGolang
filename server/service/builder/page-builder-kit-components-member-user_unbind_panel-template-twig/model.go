package userunbindpanel

// Props is the typed v11 component.json "props" schema for user_unbind_panel.
// The v11 component.json declares no designer props ("props": {}): the panel
// has no configuration — the email/phone rows and their bound/unbound state
// are derived entirely from the runtime user and the msg_channels() flags.
type Props struct{}

// DefaultProps returns the v11 component.json default props (none).
func DefaultProps() Props { return Props{} }

// Validate performs a strict schema check. There are no props and no
// constraints, so any Props is valid.
func (p Props) Validate() error { return nil }

// User is the runtime member object (user.*) the template reads. The v11
// template only consumes the two bound-value fields; everything else the member
// hub provides is irrelevant to this panel.
type User struct {
	// Email is user.user_email (the bound email address). Empty means "not
	// bound". It is trimmed at render time, exactly like the v11
	// `user.user_email|default('')|trim`.
	Email string `json:"user_email,omitempty"`
	// Phone is user.user_phone (the bound phone number). Empty means "not
	// bound". Trimmed at render time like Email.
	Phone string `json:"user_phone,omitempty"`
}

// Channels mirrors the msg_channels() result the v11 template reads: which
// verification channels (email / sms) are configured on the site. A row is
// shown when its channel flag is true OR the corresponding user value is bound
// — see the row-visibility rule in render.go.
type Channels struct {
	// Email is msg_channels().email: the mail channel is configured.
	Email bool `json:"email,omitempty"`
	// Phone is msg_channels().phone: the sms channel is configured.
	Phone bool `json:"phone,omitempty"`
}

// Resolvers bundles the SSR/shared concerns the template delegates to (the v11
// mac_url helper). A nil Resolvers (or a nil URL) means "shared data
// unavailable", in which case the component degrades exactly as the v11
// template does with the kit defaults: the fixed /user/* URLs.
type Resolvers struct {
	// URL resolves mac_url(action, params) for the fixed user/* routes
	// (user/unbind, and user/bind with ac=email|phone). nil = use DefaultURL.
	URL func(action string, params map[string]string) string
}

// Config is the full render input for user_unbind_panel: the (empty) designer
// props, the runtime user, the verification-channel flags, and the resolvers
// for the SSR/shared concerns.
type Config struct {
	Props Props `json:"props"`

	// User is the runtime member object (user.user_email / user.user_phone).
	User User `json:"user,omitempty"`
	// Channels is the msg_channels() result (email / sms channel availability).
	Channels Channels `json:"channels,omitempty"`

	// Resolvers are the SSR/shared concerns; nil = degrade (see Resolvers).
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults: empty props, a zero user (nothing
// bound), no verification channels (both rows hidden) and no resolvers.
func DefaultConfig() Config {
	return Config{
		Props: DefaultProps(),
	}
}
