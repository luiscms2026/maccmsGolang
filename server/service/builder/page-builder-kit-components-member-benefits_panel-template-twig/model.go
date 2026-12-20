package benefitspanel

import (
	"strconv"
	"strings"
)

// Group mirrors user.group, the member's group object the v11 template reads.
type Group struct {
	// GroupName is user.group.group_name.
	GroupName string `json:"group_name,omitempty"`
	// GroupID is user.group.group_id. It may be a comma-separated list (e.g.
	// "1,3") when the member holds multiple groups; the template splits it and
	// treats any id > 2 as a VIP group.
	GroupID string `json:"group_id,omitempty"`
}

// User mirrors the member runtime object the v11 template reads.
type User struct {
	// UserID is user.user_id; 0 (falsy) selects the guest branch.
	UserID int64 `json:"user_id,omitempty"`
	// Group is user.group; nil when absent (guest / no group object).
	Group *Group `json:"group,omitempty"`
	// GroupID is the legacy user.group_id fallback, used only when
	// user.group.group_id is empty (the v11 chain falls back through
	// user.group.group_id to user.group_id to the empty string).
	GroupID string `json:"group_id,omitempty"`
	// UserPoints is user.user_points (the coins count).
	UserPoints int64 `json:"user_points,omitempty"`
	// UserEndTime is user.user_end_time (VIP expiry, unix seconds).
	UserEndTime int64 `json:"user_end_time,omitempty"`
}

// Routes are the resolved mac_url() link targets. The v11 macUrl() static table
// fixes these, so the kit defaults below are the production values; the SSR may
// override them.
type Routes struct {
	// Upgrade is mac_url('user/upgrade').
	Upgrade string `json:"upgrade"`
	// Login is mac_url('user/login').
	Login string `json:"login"`
}

// DefaultRoutes returns the kit default URLs, mirroring the v11 macUrl() table.
func DefaultRoutes() Routes {
	return Routes{Upgrade: "/user/upgrade", Login: "/user/login"}
}

// Config is the full render input: designer props plus the runtime member user,
// the resolved routes and the render-time "now" (unix seconds).
type Config struct {
	Props  Props  `json:"props"`
	User   User   `json:"user"`
	Routes Routes `json:"routes"`
	// Now is the render-time unix timestamp (seconds). 0 or negative means
	// "use time.Now().Unix()".
	Now int64 `json:"now,omitempty"`
}

// groupName mirrors the v11 empty-string default for user.group.group_name.
func (u User) groupName() string {
	if u.Group == nil {
		return ""
	}
	return u.Group.GroupName
}

// groupIDChain mirrors the v11 fallback chain: the nested group id
// user.group.group_id wins when non-empty, otherwise the legacy user.group_id,
// otherwise the empty string.
func (u User) groupIDChain() string {
	if u.Group != nil && u.Group.GroupID != "" {
		return u.Group.GroupID
	}
	return u.GroupID
}

// loggedIn mirrors `{% if user.user_id|default(0) %}`: non-zero is truthy.
func (u User) loggedIn() bool {
	return u.UserID != 0
}

// vipEndAt resolves the template's `_vip_end`: it starts at 0 and, for every
// comma-separated group id greater than 2, becomes user.user_end_time (0 when
// absent). A non-numeric token counts as 0 (PHP numeric coercion of
// `_g|default(0) + 0`). The result is 0 when no VIP group is held.
func (u User) vipEndAt() int64 {
	var end int64
	for _, g := range strings.Split(u.groupIDChain(), ",") {
		n, err := strconv.ParseInt(strings.TrimSpace(g), 10, 64)
		if err != nil {
			n = 0
		}
		if n > 2 {
			end = u.UserEndTime
		}
	}
	return end
}

// vipActive reports whether the VIP status cell shows the expiry date at the
// given now (unix seconds): some group id > 2 AND user_end_time > now.
func (u User) vipActive(now int64) bool {
	return u.vipEndAt() > now
}
