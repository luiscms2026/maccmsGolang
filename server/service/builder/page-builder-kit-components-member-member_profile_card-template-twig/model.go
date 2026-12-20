package memberprofilecard

import "strings"

// Group mirrors user.group (the flattened member group object the template
// reads). Only group_name is consumed; the v11 template reads
// user.group.group_name with the empty-string default for the group label.
type Group struct {
	// GroupName is user.group.group_name; empty renders an empty label (the
	// template's `|default('')`).
	GroupName string `json:"group_name,omitempty"`
}

// User is the runtime member object (user.*) the template reads. A zero UserID
// means "not logged in" and renders the guest branch.
type User struct {
	// UserID is user.user_id (the `user.user_id|default(0)` guard, also the
	// avatar uid). Non-zero renders the logged-in branch.
	UserID int64 `json:"user_id,omitempty"`
	// UserName is user.user_name (the display name).
	UserName string `json:"user_name,omitempty"`
	// Group is user.group (group_name).
	Group Group `json:"group,omitempty"`
}

// Resolvers bundles the SSR/shared concerns the template delegates to (the v11
// mac_url helper and the shared user_avatar partial). A nil Resolvers (or a nil
// field) means "shared data unavailable", in which case the component degrades
// exactly as the v11 template does with an empty bridge: the kit default URL
// ("/user/info") and no avatar markup. This mirrors the member_shell sibling
// component's resolver contract.
type Resolvers struct {
	// URL resolves mac_url(action) (v11 mac_url). It receives the fixed action
	// string "user/info". nil = use DefaultURL.
	URL func(action string) string
	// Avatar renders the shared user_avatar.twig partial for
	// (uid, class, size); nil = no avatar markup. The component always calls it
	// with class "member-profile__avatar" and size 44 (the fixed include args).
	Avatar func(uid int64, class string, size int) string
}

// Config is the full render input for member_profile_card: the designer props
// (empty), the controller-assigned user object, and the shared resolvers.
type Config struct {
	Props Props `json:"props"`
	User  User  `json:"user,omitempty"`
	// Resolvers are the shared mac_url / user_avatar helpers.
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults: the component.json props (empty), a
// guest user (zero UserID) and no resolvers.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}

// DefaultURL returns the kit default href for a mac_url action, mirroring v11
// mac_url for the fixed user/* routes: "user/info" -> "/user/info".
func DefaultURL(action string) string {
	return "/" + strings.Trim(action, "/")
}
