package memberhubmenu

import "strings"

// MenuItem is one fixed member-hub entry. The nine entries are hardcoded in
// the v11 template.twig (not designer-configurable), so they are a compile-time
// table here rather than designer props.
type MenuItem struct {
	// Key is the stable entry id (template.twig `key`).
	Key string
	// Match are the active slugs that light this entry (template.twig `match`).
	// The entry is "on" when the resolved active equals one of these slugs
	// (Twig `active in it.match`).
	Match []string
	// URLModel is the mac_url model (template.twig `url`, e.g. "user/buy").
	URLModel string
	// IconName is the component_icon name (template.twig `icon`).
	IconName string
	// Ico is the ico slug (template.twig `ico`), the
	// member-hub-menu__ico--<ico> modifier.
	Ico string
	// Label is the visible text (template.twig `label`).
	Label string
	// Lang is the data-lang i18n key (template.twig `lang`).
	Lang string
}

// Props is the typed props object (p = props|default({})). Active is a plain
// string: the template resolves it with the |default chain (p.active, then the
// legacy top-level active, then the empty string), so an empty string is
// equivalent to "unset" (unlike member_filter_tabs, there is no `is defined`
// distinction here).
type Props struct {
	// Active is p.active (the current member hub page slug). "" means unset,
	// falling back to the legacy active then to "".
	Active string `json:"active,omitempty"`
}

// Legacy mirrors the top-level `active` variable the v11 template reads as the
// fallback for the props.active chain (p.active → active → empty string).
type Legacy struct {
	Active string `json:"active,omitempty"`
}

// Resolvers bundles the SSR/shared concern the template delegates to (the v11
// mac_url helper). A nil Resolvers (or a nil field) means "shared data
// unavailable", in which case the component degrades exactly as the v11
// template does with the kit defaults: the fixed user/* URLs.
type Resolvers struct {
	// URL resolves mac_url(model) (v11 mac_url). It receives the item URL
	// model (e.g. "user/buy"). nil = use DefaultURL.
	URL func(model string) string
}

// Config is the full render input for member_hub_menu: the nested designer
// props, the legacy top-level active alias and the shared URL resolver.
type Config struct {
	Props Props `json:"props"`
	// Legacy is the top-level active fallback.
	Legacy Legacy `json:"legacy,omitempty"`
	// Resolvers are the shared mac_url helper.
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults: empty props (active ""), no legacy
// alias and no resolvers.
func DefaultConfig() Config {
	return Config{Props: Props{}}
}

// Items returns the nine fixed menu entries in template.twig declaration order
// (充值中心/充值记录/金币商城/每日签到/消息中心/我的收藏/播放记录/资料修改/
// 邀请好友).
func Items() []MenuItem {
	return []MenuItem{
		{Key: "upgrade", Match: []string{"upgrade", "buy", "pay", "cards", "benefits"}, URLModel: "user/buy", IconName: "icon-wallet", Ico: "wallet", Label: "充值中心", Lang: "user_recharge"},
		{Key: "orders", Match: []string{"orders"}, URLModel: "user/orders", IconName: "icon-receipt", Ico: "receipt", Label: "充值记录", Lang: "user_recharge_record"},
		{Key: "mall", Match: []string{"mall"}, URLModel: "user/mall", IconName: "icon-bag", Ico: "bag", Label: "金币商城", Lang: "mall_title"},
		{Key: "checkin", Match: []string{"checkin"}, URLModel: "user/checkin", IconName: "icon-calendar", Ico: "calendar", Label: "每日签到", Lang: "user_checkin_nav"},
		{Key: "notify", Match: []string{"notify"}, URLModel: "user/notify", IconName: "icon-bell", Ico: "bell", Label: "消息中心", Lang: "notify_title"},
		{Key: "favs", Match: []string{"favs"}, URLModel: "user/favs", IconName: "icon-fav", Ico: "fav", Label: "我的收藏", Lang: "user_my_collection"},
		{Key: "plays", Match: []string{"plays"}, URLModel: "user/plays", IconName: "icon-history", Ico: "history", Label: "播放记录", Lang: "string_play_history"},
		{Key: "info", Match: []string{"info"}, URLModel: "user/info", IconName: "icon-id-card", Ico: "profile", Label: "资料修改", Lang: "user_zlxg"},
		{Key: "invite", Match: []string{"invite"}, URLModel: "user/invite", IconName: "icon-user-plus", Ico: "invite", Label: "邀请好友", Lang: "string_user_invite"},
	}
}

// DefaultURL returns the kit default href for a mac_url model, mirroring v11
// mac_url for the user/* fixed routes (V10UrlBuilder FIXED table): "user/buy"
// → "/user/buy", "user/orders" → "/user/orders", etc.
func DefaultURL(model string) string {
	return "/" + strings.Trim(model, "/")
}
