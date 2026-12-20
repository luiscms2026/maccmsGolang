package usermemberhub

import "strconv"
import "strings"

// Props is the typed nested props object. The v11 component.json declares an
// empty props object — user_member_hub has no designer-configurable props; it
// renders the fixed member dashboard driven solely by the runtime user object.
type Props struct{}

// Group is user.group (the flattened member group object the template reads).
type Group struct {
	// GroupName is user.group.group_name (the hero badge text and the 用户组
	// stat value).
	GroupName string `json:"group_name,omitempty"`
	// GroupID is user.group.group_id (a comma-separated member group id list,
	// e.g. "1,3,7"); an id > 2 marks a paid/VIP group and drives the 到期时间
	// stat.
	GroupID string `json:"group_id,omitempty"`
}

// User is the runtime member object (user.*) the template reads. A zero UserID
// means "not logged in" and renders the guest branch.
type User struct {
	// UserID is user.user_id (the `_logged` guard).
	UserID int64 `json:"user_id,omitempty"`
	// UserNickName is user.user_nick_name (the preferred display name, trimmed).
	UserNickName string `json:"user_nick_name,omitempty"`
	// UserName is user.user_name (the fallback display name, untrimmed).
	UserName string `json:"user_name,omitempty"`
	// Group is user.group (group_name / group_id).
	Group Group `json:"group,omitempty"`
	// GroupID is the legacy top-level user.group_id fallback, read when
	// user.group.group_id is empty.
	GroupID string `json:"group_id,omitempty"`
	// UserPoints is user.user_points (the 金币 stat value).
	UserPoints int64 `json:"user_points,omitempty"`
	// UserEndTime is user.user_end_time (unix seconds; the 到期时间 date when
	// the member is a paid group still in the future).
	UserEndTime int64 `json:"user_end_time,omitempty"`
}

// Resolvers bundles the SSR/shared concerns the template delegates to (the v11
// mac_url helper, the shared user_avatar partial and the Twig |date filter). A
// nil Resolvers (or a nil field) means "shared data unavailable", in which case
// the component degrades exactly as the v11 template does with an empty
// bridge: the kit default user/* URLs, no avatar markup and the UTC default
// date format.
type Resolvers struct {
	// URL resolves mac_url(action) (v11 mac_url). It receives the action string
	// (e.g. "user/info", "user/buy", "user/login"). nil = use DefaultURL.
	URL func(action string) string
	// Avatar renders the shared user_avatar.twig partial for
	// (uid, class, size, alt) — the hero avatar at
	// {uid: user.user_id, class: 'pb-member-hub__avatar', size: 72,
	// alt: _hub_name}. nil = no avatar markup.
	Avatar func(uid int64, class string, size int, alt string) string
	// DateFmt mirrors the Twig `|date('Y-m-d')` filter on a unix timestamp
	// (the 到期时间 stat). nil = the UTC default.
	DateFmt func(unix int64) string
}

// Config is the full render input for user_member_hub: the (empty) designer
// props, the runtime user object, the "now" timestamp for the VIP-expiry
// comparison, and the resolvers for the SSR/shared concerns.
type Config struct {
	Props Props `json:"props"`
	User  User  `json:"user,omitempty"`

	// Now is the "now" unix timestamp for the 到期时间 comparison
	// (v11 'now'|date('U')); 0 means time.Now().Unix().
	Now int64 `json:"now,omitempty"`

	// Resolvers are the SSR/shared concerns; nil = degrade (see Resolvers).
	Resolvers *Resolvers `json:"-"`
}

// DefaultProps returns the component.json props defaults — an empty object.
func DefaultProps() Props { return Props{} }

// DefaultConfig returns the kit defaults: empty props, a zero user (guest), no
// fixed "now" and no resolvers.
func DefaultConfig() Config {
	return Config{Props: Props{}}
}

// DefaultURL returns the kit default href for mac_url(action), mirroring v11
// mac_url for the fixed user/* routes: "/" + action with the surrounding
// slashes trimmed (e.g. "user/info" -> "/user/info").
func DefaultURL(action string) string {
	return "/" + strings.Trim(action, "/")
}

// hubName mirrors the v11 _hub_name resolution: trim(user.user_nick_name);
// when that is empty, fall back to user.user_name (untrimmed).
func hubName(u User) string {
	name := strings.TrimSpace(u.UserNickName)
	if name != "" {
		return name
	}
	return u.UserName
}

// groupDisplay mirrors `user.group.group_name|default('—')` for the 用户组
// stat value.
func groupDisplay(name string) string {
	if name == "" {
		return "—"
	}
	return name
}

// groupIDs resolves the member group id source and splits it on commas,
// mirroring `(user.group.group_id|default(user.group_id|default("")) ~ "")
// |split(',')`.
func groupIDs(u User) []string {
	src := u.Group.GroupID
	if src == "" {
		src = u.GroupID
	}
	if src == "" {
		return nil
	}
	parts := strings.Split(src, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, p)
	}
	return out
}

// leadingInt mirrors PHP's `_g + 0` numeric-string coercion: the leading run of
// [+-]?digits, else 0 ("3" -> 3, "3abc" -> 3, "" -> 0, "abc" -> 0).
func leadingInt(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	i := 0
	if s[0] == '+' || s[0] == '-' {
		i++
	}
	start := i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == start {
		return 0
	}
	n, err := strconv.Atoi(s[start:i])
	if err != nil {
		return 0
	}
	return n
}

// vipEndTime mirrors the v11 `_end` computation: 0 unless some member group id
// exceeds 2, in which case it is the coerced user.user_end_time.
func vipEndTime(u User) int64 {
	for _, g := range groupIDs(u) {
		if leadingInt(g) > 2 {
			return u.UserEndTime
		}
	}
	return 0
}
