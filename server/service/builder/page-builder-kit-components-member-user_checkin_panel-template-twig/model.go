package usercheckinpaneltemplate

// The v11 user_checkin_panel template reads exactly two things from the shared
// Twig context: maccms.path_tpl (the theme asset base URL, used to build the
// two asset-path prefixes) and user.user_id (the avatar uid, passed to the
// shared page-builder-components/_shared/user_avatar.twig include). Everything
// else — the cumulative coin total, the streak days, the milestones grid, the
// rules list and the CTA — is populated client-side by script.js against
// #mac-user-checkin-root, so the server template is a static shell whose "0"
// totals and empty hint/milestone/rules/CTA containers are the v11 server-side
// placeholders. The component therefore has no designer props (component.json
// declares "props": {}) and no list/paging object; its only dynamic inputs are
// the asset base and the avatar.

// Resolvers bundles the SSR/shared concerns the template delegates to (the v11
// mac_* helpers). A nil Resolvers (or a nil field) means "shared data
// unavailable", in which case the component degrades exactly as the v11
// template does with an empty bridge: no portrait src (the inline SVG
// avatar-fallback is rendered), no theme-design default avatar, and image URLs
// unchanged.
type Resolvers struct {
	// Portrait mirrors mac_get_user_portrait(uid). It returns the resolved
	// portrait URL for a user id (0 = the site default portrait). nil returns
	// "" for every uid.
	Portrait func(uid int64) string
	// ThemeAvatar mirrors mac_theme_design().default_avatar (the theme-design
	// default avatar). nil returns "".
	ThemeAvatar func() string
	// ImgURL mirrors mac_url_img. nil returns the value unchanged.
	ImgURL func(string) string
}

// Config is the full render input for user_checkin_panel: the designer props
// (empty), the controller-assigned user.user_id, the theme template base URL
// (maccms.path_tpl) and the resolvers for the SSR/shared concerns.
type Config struct {
	Props Props `json:"props"`
	// UserID is user.user_id (the avatar uid). 0 = guest.
	UserID int64 `json:"user_id"`
	// PathTpl is maccms.path_tpl. Empty = "" (the v11 template applies
	// |default(''), so the asset URLs are page-builder-components/…-relative).
	PathTpl string `json:"path_tpl,omitempty"`

	// Resolvers are the SSR/shared concerns; nil = degrade (see Resolvers).
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults: the component.json props (empty), no
// user (guest), empty path_tpl and nil resolvers.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}
