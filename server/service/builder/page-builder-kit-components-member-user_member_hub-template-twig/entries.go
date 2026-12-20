package usermemberhub

// Entry is one hardcoded quick / tile item. The 4 quick entries and 7 more-
// services tiles are hardcoded in the v11 template.twig (not designer-
// configurable), so they are compile-time tables here rather than props.
type Entry struct {
	// URLModel is the mac_url model (e.g. "user/plays").
	URLModel string
	// IconName is the component_icon name (the ts-icon--<name> modifier and
	// the iconSVGBy lookup key).
	IconName string
	// Label is the visible text (data-lang + literal zh).
	Label string
	// Lang is the data-lang i18n key.
	Lang string
}

// QuickItems returns the four 快捷入口 entries in template.twig declaration
// order (播放记录/我的收藏/消息中心/充值中心). The leading icons use the
// member_hub_menu pack (icon-history/icon-fav) and the user_member_hub pack
// (bell/vip).
func QuickItems() []Entry {
	return []Entry{
		{URLModel: "user/plays", IconName: "icon-history", Label: "播放记录", Lang: "string_play_history"},
		{URLModel: "user/favs", IconName: "icon-fav", Label: "我的收藏", Lang: "user_my_collection"},
		{URLModel: "user/notify", IconName: "bell", Label: "消息中心", Lang: "notify_title"},
		{URLModel: "user/buy", IconName: "vip", Label: "充值中心", Lang: "user_recharge"},
	}
}

// TileItems returns the seven 更多服务 entries in template.twig declaration
// order (我的权益/充值记录/金币商城/每日签到/资料修改/金币记录/邀请好友). The
// leading icons use the user_member_hub pack (benefits/coins/checkin/profile/
// points/invite) and the member_hub_menu pack (icon-receipt).
func TileItems() []Entry {
	return []Entry{
		{URLModel: "user/benefits", IconName: "benefits", Label: "我的权益", Lang: "user_my_benefits"},
		{URLModel: "user/orders", IconName: "icon-receipt", Label: "充值记录", Lang: "user_recharge_record"},
		{URLModel: "user/mall", IconName: "coins", Label: "金币商城", Lang: "mall_title"},
		{URLModel: "user/checkin", IconName: "checkin", Label: "每日签到", Lang: "user_checkin_nav"},
		{URLModel: "user/info", IconName: "profile", Label: "资料修改", Lang: "user_zlxg"},
		{URLModel: "user/plog", IconName: "points", Label: "金币记录", Lang: "user_jfjl"},
		{URLModel: "user/invite", IconName: "invite", Label: "邀请好友", Lang: "string_user_invite"},
	}
}
