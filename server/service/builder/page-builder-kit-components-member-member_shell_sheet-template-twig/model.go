package membershellsheet

import (
	"html/template"
	"io"
	"time"
)

func boolPtr(v bool) *bool    { return &v }
func strPtr(v string) *string { return &v }

// Props is the typed nested props object (p = props|default({})). Title,
// TitleLang, ShowHub and RequireLogin are pointers so an explicit value (even
// "" or false) is distinguished from "unset": the v11 template reads
// `p.title is defined` / `p.show_hub is defined` for the title_lang default and
// the show_hub toggle, so the "key present" state matters independently of the
// value. Active and MnavAction use `|default`, so an empty string is the unset
// state.
type Props struct {
	// Title is p.title; nil means unset (falls back to the legacy title, then
	// "个人中心"). An empty non-nil title still counts as "defined" for the
	// title_lang default but falls back to "个人中心" for the visible text.
	Title *string `json:"title,omitempty"`
	// TitleLang is p.title_lang (runtime/legacy, not in component.json); nil or
	// "" means unset (falls back to the legacy title_lang, then the computed
	// default).
	TitleLang *string `json:"title_lang,omitempty"`
	// ShowHub is p.show_hub; nil means unset (is defined semantics: an explicit
	// false is honored and hides the hub).
	ShowHub *bool `json:"show_hub,omitempty"`
	// RequireLogin is p.require_login; nil means unset (default true). An
	// explicit false is honored (see the package doc for the Twig `|default`
	// coercion note).
	RequireLogin *bool `json:"require_login,omitempty"`
	// Active is p.active; empty falls back to the legacy active, then "index".
	Active string `json:"active,omitempty"`
	// MnavAction is p.mnav_action (runtime/legacy); empty falls back to the
	// legacy mnav_action, then "" (no header action).
	MnavAction string `json:"mnav_action,omitempty"`
}

// Legacy mirrors the legacy top-level `with` variables the v11 template reads
// for backward compatibility (active / title / title_lang / show_hub /
// mnav_action). Each field is consulted only when the corresponding nested
// Props field is unset.
type Legacy struct {
	Title      *string `json:"title,omitempty"`
	TitleLang  *string `json:"title_lang,omitempty"`
	ShowHub    *bool   `json:"show_hub,omitempty"`
	Active     string  `json:"active,omitempty"`
	MnavAction string  `json:"mnav_action,omitempty"`
}

// User is the logged-in user context the template reads (user.*). GroupName is
// user.group.group_name flattened for the Go model; UserEndTime is
// user.user_end_time (Unix seconds) for the membership-expiry stat.
type User struct {
	// UserID is user.user_id; 0 means not logged in (the `_logged` gate).
	UserID int `json:"user_id,omitempty"`
	// UserName is user.user_name (the hub name text).
	UserName string `json:"user_name,omitempty"`
	// GroupName is user.group.group_name|default('') (the hub group text).
	GroupName string `json:"group_name,omitempty"`
	// UserPoints is user.user_points|default(0) (the 金币 stat value).
	UserPoints int `json:"user_points,omitempty"`
	// UserEndTime is user.user_end_time|default(0) (Unix seconds).
	UserEndTime int64 `json:"user_end_time,omitempty"`
}

// Routes are the resolved mac_url()/maccms values the template links to or
// reads. They are shared/SSR concerns with kit defaults (the v11 macUrl()
// fixed route table and the bare maccms globals).
type Routes struct {
	// Path is maccms.path (the back-link href when show_hub is true).
	Path string `json:"path"`
	// PathTpl is maccms.path_tpl (the crown image base URL).
	PathTpl string `json:"path_tpl"`
	// UserIndex is mac_url("user/index") (the back-link href when show_hub is
	// false).
	UserIndex string `json:"user_index"`
	// UserUpgrade is mac_url("user/upgrade") (the VIP promo href).
	UserUpgrade string `json:"user_upgrade"`
	// UserAuthExternalURL is maccms.user_auth_external_url (trimmed; non-empty
	// switches the guest CTA to external links).
	UserAuthExternalURL string `json:"user_auth_external_url"`
}

// DefaultProps returns the render defaults: title "个人中心" (defined),
// require_login true, active "index". ShowHub is left nil because its effective
// default is dynamic — the v11 template defaults an unset show_hub to
// (active == "index"), not to the constant component.json true (that constant
// is reported by Schema, the designer palette default). TitleLang and
// MnavAction are left unset.
func DefaultProps() Props {
	return Props{
		Title:        strPtr(TitleDefault),
		RequireLogin: boolPtr(RequireLoginDefault),
		Active:       ActiveDefault,
	}
}

// DefaultRoutes returns the kit defaults, mirroring the v11 macUrl() fixed
// route table (user/index → /user/index, user/upgrade → /user/upgrade) and the
// bare maccms globals (path "/", empty path_tpl, no external auth URL).
func DefaultRoutes() Routes {
	return Routes{
		Path:        "/",
		UserIndex:   "/user/index",
		UserUpgrade: "/user/upgrade",
	}
}

// Block is one child block datum passed opaquely to the BlockRenderer (the
// slots.body children).
type Block = any

// BlockRenderer renders one child block (the page_builder/block.twig include
// equivalent). It receives the block datum, the pb_path for the slot position
// (path/body/j) and whether preview is on, and must write already-escaped HTML.
type BlockRenderer func(w io.Writer, block Block, path string, preview bool) error

// AvatarRenderer renders the shared user_avatar.twig partial for the logged-in
// user (uid, class, size, alt) and must write already-escaped HTML.
type AvatarRenderer func(w io.Writer, uid int, class string, size int, alt string) error

// HubMenuRenderer renders the member_hub_menu/template.twig sub-block for the
// active key and must write already-escaped HTML.
type HubMenuRenderer func(w io.Writer, active string) error

// ProfileCardRenderer renders the member_profile_card/template.twig sub-block
// for the logged-in user and must write already-escaped HTML.
type ProfileCardRenderer func(w io.Writer, user User) error

// NavRenderer renders the member_nav/template.twig sub-block for the active key
// and must write already-escaped HTML.
type NavRenderer func(w io.Writer, active string) error

// I18nKey resolves mac_i18n_key(text, key); nil uses DefaultI18nKey.
type I18nKey func(text, key string) string

// Config is the full render input for member_shell_sheet: the nested designer
// props, the legacy top-level aliases, the logged-in user, the resolved routes,
// the injected clock, the slot children / member_body fallback and the
// sub-block renderers.
type Config struct {
	Props  Props  `json:"props"`
	Legacy Legacy `json:"legacy,omitempty"`
	User   User   `json:"user,omitempty"`
	Routes Routes `json:"routes,omitempty"`
	// Now is the clock for the membership-expiry comparison; the zero value
	// means time.Now().
	Now time.Time `json:"-"`

	// Slots is slots.body (the positional body children). A non-empty list is
	// rendered through Block; otherwise MemberBody is used.
	Slots []Block `json:"slots,omitempty"`
	// MemberBody is the member_body raw fallback (the v11 `member_body|raw`
	// contract), injected verbatim when Slots is empty.
	MemberBody template.HTML `json:"-"`
	// Path is the pb_path prefix (v11 pb_path ~ '/body/' ~ j).
	Path string `json:"path,omitempty"`
	// Preview is passed through to the Block renderer.
	Preview bool `json:"preview,omitempty"`

	Block       BlockRenderer       `json:"-"`
	Avatar      AvatarRenderer      `json:"-"`
	HubMenu     HubMenuRenderer     `json:"-"`
	ProfileCard ProfileCardRenderer `json:"-"`
	Nav         NavRenderer         `json:"-"`
	I18nKey     I18nKey             `json:"-"`
}

// DefaultConfig returns the kit defaults: the component.json props, the default
// routes, no user (not logged in), no slot children and no renderers.
func DefaultConfig() Config {
	return Config{
		Props:  DefaultProps(),
		Routes: DefaultRoutes(),
	}
}
