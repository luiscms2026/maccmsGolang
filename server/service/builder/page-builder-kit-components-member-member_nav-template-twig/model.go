package membernav

import "strings"

// MenuItem is one fixed member-nav entry. The eight entries are hardcoded in
// the v11 template.twig (not designer-configurable), so they are a compile-time
// table here rather than designer props.
type MenuItem struct {
	// Key is the stable entry id (template.twig `key`).
	Key string
	// Match are the active slugs that light this entry (template.twig
	// `active == 'x'` / `active in [...]`). The entry is "on" when the resolved
	// active equals one of these slugs (exact equality, not substring).
	Match []string
	// AriaMatch are the active slugs that add aria-current="page". In the v11
	// template this is a stricter subset than Match for two entries (播放记录
	// emits aria-current only for plays, not downs; 充值中心 only for
	// {upgrade, buy, pay}, not cards/benefits). nil means "same as Match".
	AriaMatch []string
	// URLModel is the mac_url model (template.twig `url`, e.g. "user/index").
	URLModel string
	// IconName is the component_icon name (template.twig `icon`).
	IconName string
	// Ico is the ico slug (template.twig `ico`), the member-nav__ico--<ico>
	// modifier. It differs from the icon name for the 资料修改 entry (ico
	// "profile", icon "icon-id-card").
	Ico string
	// Label is the visible text (template.twig `label`).
	Label string
	// Lang is the data-lang i18n key (template.twig `lang`).
	Lang string
	// VIP adds the member-nav__link--vip modifier (the 充值中心 entry).
	VIP bool
}

// Props is the typed props object (p = props|default({})). Active is a plain
// string: the template resolves it with the |default chain (p.active, then the
// legacy top-level active, then "index"), so an empty string is equivalent to
// "unset" (unlike member_filter_tabs, there is no `is defined` distinction
// here).
type Props struct {
	// Active is p.active (the current member page slug). "" means unset,
	// falling back to the legacy active then to "index".
	Active string `json:"active,omitempty"`
}

// Legacy mirrors the top-level `active` variable the v11 template reads as the
// fallback for the props.active chain (p.active → active → "index").
type Legacy struct {
	Active string `json:"active,omitempty"`
}

// Resolvers bundles the SSR/shared concern the template delegates to (the v11
// mac_url helper). A nil Resolvers (or a nil field) means "shared data
// unavailable", in which case the component degrades exactly as the v11
// template does with the kit defaults: the fixed user/* URLs.
type Resolvers struct {
	// URL resolves mac_url(model) (v11 mac_url). It receives the item URL
	// model (e.g. "user/index"). nil = use DefaultURL.
	URL func(model string) string
}

// Config is the full render input for member_nav: the nested designer props,
// the legacy top-level active alias and the shared URL resolver.
type Config struct {
	Props Props `json:"props"`
	// Legacy is the top-level active fallback.
	Legacy Legacy `json:"legacy,omitempty"`
	// Resolvers are the shared mac_url helper.
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults: empty props (active ""), no legacy
// alias and no resolvers. With those inputs effectiveActive resolves to
// "index", so the 会员中心 entry is highlighted by default (the component.json
// active default).
func DefaultConfig() Config {
	return Config{Props: Props{}}
}

// Items returns the eight fixed menu entries in template.twig declaration order
// (会员中心/资料修改/消息中心/我的圈子/我的收藏/播放记录/充值中心/充值记录).
func Items() []MenuItem {
	return []MenuItem{
		{Key: "index", Match: []string{"index"}, URLModel: "user/index", IconName: "icon-home", Ico: "home", Label: "会员中心", Lang: "string_mac_hyzx"},
		{Key: "info", Match: []string{"info"}, URLModel: "user/info", IconName: "icon-id-card", Ico: "profile", Label: "资料修改", Lang: "user_zlxg"},
		{Key: "notify", Match: []string{"notify"}, URLModel: "user/notify", IconName: "icon-bell", Ico: "bell", Label: "消息中心", Lang: "notify_title"},
		{Key: "dynamics", Match: []string{"dynamics"}, URLModel: "user/dynamics", IconName: "icon-users", Ico: "users", Label: "我的圈子", Lang: "social_circle"},
		{Key: "favs", Match: []string{"favs"}, URLModel: "user/favs", IconName: "icon-fav", Ico: "fav", Label: "我的收藏", Lang: "user_my_collection"},
		{Key: "plays", Match: []string{"plays", "downs"}, AriaMatch: []string{"plays"}, URLModel: "user/plays", IconName: "icon-history", Ico: "history", Label: "播放记录", Lang: "string_play_history"},
		{Key: "buy", Match: []string{"upgrade", "buy", "pay", "cards", "benefits"}, AriaMatch: []string{"upgrade", "buy", "pay"}, URLModel: "user/buy", IconName: "icon-wallet", Ico: "wallet", Label: "充值中心", Lang: "user_recharge", VIP: true},
		{Key: "orders", Match: []string{"orders"}, URLModel: "user/orders", IconName: "icon-receipt", Ico: "receipt", Label: "充值记录", Lang: "user_recharge_record"},
	}
}

// DefaultURL returns the kit default href for a mac_url model, mirroring v11
// mac_url for the user/* fixed routes (V10UrlBuilder FIXED table): "user/index"
// → "/user/index", "user/orders" → "/user/orders", etc.
func DefaultURL(model string) string {
	return "/" + strings.Trim(model, "/")
}
