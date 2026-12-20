package userinvitepanel

import "strings"

// Resolvers bundles the SSR/shared concerns the template delegates to (the v11
// mac_url helper). A nil Resolvers (or a nil field) means "shared data
// unavailable", in which case the component degrades exactly as the v11
// template does with the kit defaults: the fixed /user/* URLs.
type Resolvers struct {
	// URL resolves mac_url(model) (v11 mac_url). It receives the route model
	// (e.g. "user/reg", "user/notify"). nil = use DefaultURL.
	URL func(model string) string
}

// Config is the full render input for user_invite_panel: the designer props
// (empty), the site base path, the server-resolved invite data and the
// resolvers for the SSR/shared concerns. The v11 controller pre-fills the
// invite code / links / total server-side; script.js re-hydrates them from the
// user/get_invite_list API, so the fields below are the initial render values.
type Config struct {
	Props Props `json:"props"`

	// Path is maccms.path (the site base path). Empty defaults to "/" (v11
	// hardcodes maccms.path to "/"), so data-api-base is "/api.php"; a subdir
	// path like "/subdir/" yields "/subdir/api.php" (the v11 template
	// concatenates maccms.path ~ 'api.php' directly, without the trim+"/"
	// normalization order_list applies).
	Path string `json:"path,omitempty"`

	// InviteCode is invite_code|default("") — the member's own invite code,
	// rendered into the .mac-invite-code span. Empty renders the empty string
	// (script.js replaces it with the data-text-no-code fallback text).
	InviteCode string `json:"invite_code,omitempty"`

	// InviteLinkUID is invite_link_uid — the UID promotion link. The v11
	// template renders href as invite_link_uid|default('#') and text as
	// invite_link_uid|default(''), so an empty value yields href "#" and empty
	// text.
	InviteLinkUID string `json:"invite_link_uid,omitempty"`

	// InviteLinkCode is invite_link_code — the invite-code promotion link.
	// Same href/text default chain as InviteLinkUID; an empty value also hides
	// the whole code row (v11 `{% if not invite_link_code|default('') %}`).
	InviteLinkCode string `json:"invite_link_code,omitempty"`

	// Total is total|default(0) — the invitee count rendered into the
	// .mac-invite-total stat.
	Total int64 `json:"total,omitempty"`

	// Resolvers are the SSR/shared concerns; nil = degrade (see Resolvers).
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults: the component.json props (empty), the
// site base path "/", no invite data and nil resolvers.
func DefaultConfig() Config {
	return Config{Props: DefaultProps(), Path: "/"}
}

// DefaultURL returns the kit default href for a mac_url model, mirroring v11
// mac_url for the user/* fixed routes: "user/reg" → "/user/reg",
// "user/notify" → "/user/notify", etc.
func DefaultURL(model string) string {
	return "/" + strings.Trim(model, "/")
}
