package membershell

import (
	"html/template"
	"strconv"
	"strings"
)

// Props is the typed nested props object (p = props|default({})). Title,
// TitleLang, ShowHub, RequireLogin, Active and MnavAction are pointers so that
// an explicit value (even false or "") is distinguished from "unset": the v11
// template checks `p.show_hub is defined` (so false is meaningful) while other
// props go through `|default` (so an empty value falls through to the legacy
// alias chain).
type Props struct {
	// Title is p.title (default "个人中心"). Only the non-hub branch renders it.
	Title *string `json:"title,omitempty"`
	// TitleLang is p.title_lang (the i18n key attached to the non-hub title
	// when mac_i18n_key(title, title_lang) still matches). nil = unset.
	TitleLang *string `json:"title_lang,omitempty"`
	// ShowHub is p.show_hub; the template checks `is defined`, so false is
	// honored (drops the member-hub section and switches to the back-to-profile
	// header). nil = unset (falls back to the legacy show_hub, then active).
	ShowHub *bool `json:"show_hub,omitempty"`
	// RequireLogin is p.require_login. The template uses `|default(true)`, so
	// the effective value is always true (see effectiveRequireLogin) — the prop
	// is kept for schema fidelity but cannot actually gate off the redirect.
	RequireLogin *bool `json:"require_login,omitempty"`
	// Active is p.active (default "index"). It drives data-member-active and,
	// when show_hub is unset, whether the hub section renders.
	Active *string `json:"active,omitempty"`
	// MnavAction is p.mnav_action; "search" renders the plays-search toggle.
	MnavAction *string `json:"mnav_action,omitempty"`
}

// Legacy mirrors the legacy top-level `with` variables the v11 template reads
// for backward compatibility (active / title / title_lang / show_hub /
// mnav_action). Each field is consulted only when the corresponding nested
// Props field is unset (or empty, for the `|default` chain fields).
type Legacy struct {
	Active     *string `json:"active,omitempty"`
	Title      *string `json:"title,omitempty"`
	TitleLang  *string `json:"title_lang,omitempty"`
	ShowHub    *bool   `json:"show_hub,omitempty"`
	MnavAction *string `json:"mnav_action,omitempty"`
}

// Group is user.group (the flattened member group object the template reads).
type Group struct {
	// GroupName is user.group.group_name.
	GroupName string `json:"group_name,omitempty"`
	// GroupID is user.group.group_id (a comma-separated member group id list,
	// e.g. "1,3,7"); an id > 2 marks a paid/VIP group.
	GroupID string `json:"group_id,omitempty"`
}

// User is the runtime member object (user.*) the template reads. A zero UserID
// means "not logged in" and renders the guest branch.
type User struct {
	// UserID is user.user_id (the `_logged` guard).
	UserID int64 `json:"user_id,omitempty"`
	// UserName is user.user_name (the member-hub display name).
	UserName string `json:"user_name,omitempty"`
	// Group is user.group (group_name / group_id).
	Group Group `json:"group,omitempty"`
	// GroupID is the legacy top-level user.group_id fallback, read when
	// user.group.group_id is empty.
	GroupID string `json:"group_id,omitempty"`
	// UserPoints is user.user_points (the 金币 stat).
	UserPoints int64 `json:"user_points,omitempty"`
	// UserEndTime is user.user_end_time (unix seconds; the 到期时间 date when
	// the member is a paid group still in the future).
	UserEndTime int64 `json:"user_end_time,omitempty"`
}

// Resolvers bundles the SSR/shared concerns the template delegates to (the v11
// mac_* helpers and shared partials). A nil Resolvers (or a nil field) means
// "shared data unavailable", in which case the component degrades exactly as
// the v11 template does with an empty bridge: the kit default URLs, no
// data-lang on the sub-page title, and empty avatar / hub-menu / profile-card
// / member-nav / slot-block output.
type Resolvers struct {
	// URL resolves mac_url(action) (v11 mac_url). It receives the action string
	// (e.g. "user/index", "user/upgrade", "user/login"). nil = use DefaultURL.
	URL func(action string) string
	// DateFmt mirrors the Twig `|date('Y-m-d')` filter on a unix timestamp
	// (the 到期时间 stat). nil = the UTC default.
	DateFmt func(unix int64) string
	// I18nKey resolves mac_i18n_key(text, key) (v11 PageBuilderMacBridge): it
	// returns key when the default zh text for key still matches text, else "".
	// It gates the data-lang on the non-hub title. nil = use DefaultI18nKey.
	I18nKey func(text, key string) string
	// Avatar renders the shared user_avatar.twig partial for (uid, class, size).
	// nil = no avatar markup.
	Avatar func(uid int64, class string, size int) string
	// HubMenu renders the member_hub_menu component for the active tab.
	// nil = empty hub menu.
	HubMenu func(active string) string
	// ProfileCard renders the member_profile_card component. nil = empty.
	ProfileCard func() string
	// MemberNav renders the member_nav component for the active tab. nil = empty.
	MemberNav func(active string) string
	// Block renders one slots.body child (the page_builder/block.twig include)
	// at the given pb_path with the preview flag. nil = empty body.
	Block func(block any, path string, preview bool) string
}

// Config is the full render input for member_shell: the designer props, the
// legacy aliases, the runtime user, the body slot children (or the raw legacy
// member body), the home path, the "now" timestamp for the VIP-expiry
// comparison, and the resolvers for the SSR/shared concerns.
type Config struct {
	Props  Props  `json:"props"`
	Legacy Legacy `json:"legacy,omitempty"`
	User   User   `json:"user,omitempty"`

	// Slots is slots.body: the designer-placed body blocks. A non-empty list is
	// rendered block-by-block through Resolvers.Block; otherwise MemberBody is
	// emitted raw (the v11 `{{ member_body|raw }}` fallback).
	Slots []any `json:"slots,omitempty"`
	// MemberBody is the legacy raw member body HTML ({{ member_body|raw }}),
	// used only when Slots is empty.
	MemberBody template.HTML `json:"member_body,omitempty"`
	// PBPath is the pb_path prefix for the slot block paths (v11 pb_path ~
	// '/body/' ~ j). Empty = "" (the block resolver appends /body/j).
	PBPath string `json:"pb_path,omitempty"`
	// Preview is pb_preview, handed to the block resolver.
	Preview bool `json:"preview,omitempty"`

	// Path is maccms.path (the back-to-home href); empty defaults to "/".
	Path string `json:"path,omitempty"`
	// Now is the "now" unix timestamp for the 到期时间 comparison
	// (v11 'now'|date('U')); 0 means time.Now().Unix().
	Now int64 `json:"now,omitempty"`

	// Resolvers are the SSR/shared concerns; nil = degrade (see Resolvers).
	Resolvers *Resolvers `json:"-"`
}

// DefaultProps returns the component.json props defaults, mirroring
// fixtures/default.json {title: "个人中心", show_hub: true, require_login:
// true, active: "index"}. TitleLang and MnavAction are left unset.
func DefaultProps() Props {
	title := TitleDefault
	showHub := ShowHubDefault
	requireLogin := RequireLoginDefault
	active := ActiveDefault
	return Props{
		Title:        &title,
		ShowHub:      &showHub,
		RequireLogin: &requireLogin,
		Active:       &active,
	}
}

// DefaultConfig returns the kit defaults: the component.json props, no legacy
// aliases, a zero user (guest), no body slots, path "/" and no resolvers.
func DefaultConfig() Config {
	return Config{
		Props: DefaultProps(),
		Path:  "/",
	}
}

// Validate performs a strict schema check on the designer-facing props. The
// member_shell schema (kitdata.go componentSchemas["member_shell"]) declares
// only string (title / active) and boolean (show_hub / require_login) props
// with no enum, min or max, so at the typed-Props level there is no
// out-of-range value to drop; the sanitizer's FilterXss / 200-rune truncation
// is applied at the pagebuilder sanitizer layer (out of this package's scope).
// It always returns nil and is kept for the uniform component API.
func (p Props) Validate() error { return nil }

// boolPtr / strPtr build explicit-value pointers.

func boolPtr(v bool) *bool { return &v }

func strPtr(v string) *string { return &v }

// DefaultURL returns the kit default href for mac_url(action), mirroring v11
// mac_url for the fixed user/* routes: "/" + action with the surrounding
// slashes trimmed (e.g. "user/index" -> "/user/index").
func DefaultURL(action string) string {
	return "/" + strings.Trim(action, "/")
}

// DefaultI18nKey mirrors v11 PageBuilderMacBridge::macI18nKey for the zh keys
// this component can reference. The full strings_zh.properties lookup is a
// shared SSR concern, injected through Resolvers.I18nKey.
func DefaultI18nKey(text, key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return key
	}
	zh, known := pbZhString(key)
	if !known {
		if text == key {
			return key
		}
		return ""
	}
	if text == zh {
		return key
	}
	return ""
}

// pbZhString is the minimal mac_i18n_key zh lookup for the keys this component
// can reference. The full strings_zh.properties map is a shared SSR concern.
func pbZhString(key string) (string, bool) {
	switch key {
	case "user_grzx":
		return "个人中心", true
	default:
		return "", false
	}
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
