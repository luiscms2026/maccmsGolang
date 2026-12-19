package sitefooter

// Context mirrors the maccms globals the v11 template reads (maccms.*).
type Context struct {
	// SiteName is maccms.site_name: the footer brand title/alt, the brand
	// lockup label and the "© " copyright fallback.
	SiteName string `json:"site_name,omitempty"`
	// SiteLogo is maccms.site_logo: the last logo fallback after the props
	// logo and the theme design logo.
	SiteLogo string `json:"site_logo,omitempty"`
	// SiteDescription is maccms.site_description: the tagline text; empty
	// falls back to the kit default 精选影视，随时开播 with data-lang.
	SiteDescription string `json:"site_description,omitempty"`
	// Path is maccms.path (the site base path, e.g. "/"), used as the brand
	// home href.
	Path string `json:"path,omitempty"`
	// PathTpl is maccms.path_tpl (the template asset base), prefixed to the
	// component stylesheet link "page-builder-components/site_footer/style.css".
	PathTpl string `json:"path_tpl,omitempty"`
	// UserAuthExternalURL is maccms.user_auth_external_url; when non-empty the
	// 会员中心 / 收藏 links point at it with target=_blank rel=noopener
	// noreferrer, otherwise at the internal user/index and user/favs routes.
	UserAuthExternalURL string `json:"user_auth_external_url,omitempty"`
}

// CustomLink is one theme design footer.links entry
// (ThemeDesignSanitizer::sanitizeDesignLinks shape: {text, url}).
type CustomLink struct {
	// Text is the link label; a row with an empty (trimmed) text is dropped by
	// the template.
	Text string `json:"text"`
	// URL is the link target.
	URL string `json:"url"`
}

// ThemeFooter is the theme design config footer step
// (ThemeDesignSanitizer::sanitize step "footer" shape).
type ThemeFooter struct {
	// TypeIDs is the footer's configured type id list (cross-module, issue
	// #1612). Empty means "fall back to the top-level vod categories".
	TypeIDs []int `json:"type_ids,omitempty"`
	// Links are the footer's custom links (快捷链接).
	Links []CustomLink `json:"links,omitempty"`
}

// ThemeDesign is the resolved mac_theme_design() shape the template reads
// (ThemeExtension::themeDesignShapeFromConfig subset: logo, footer_copyright,
// footer).
type ThemeDesign struct {
	// FooterCopyright is the theme design footer_copyright scalar.
	FooterCopyright string `json:"footer_copyright,omitempty"`
	// Logo is the theme design logo scalar.
	Logo string `json:"logo,omitempty"`
	// Footer is the theme design footer config (type_ids + links).
	Footer ThemeFooter `json:"footer,omitempty"`
}

// TypeRow is one resolved mac_type row the template renders, with its URL
// already resolved by the SSR/theme layer via mac_url_type(t).
type TypeRow struct {
	// TypeID is the type id (type_id).
	TypeID int `json:"type_id,omitempty"`
	// TypeName is the link text (type_name).
	TypeName string `json:"type_name"`
	// URL is the resolved mac_url_type(t) link target.
	URL string `json:"url"`
}

// FriendLink is one raw mac_link row (PageBuilderMacBridge::macLink list
// shape: link_name/link_url/link_logo/link_type).
type FriendLink struct {
	// LinkName is the link text (link_name); a non-logo link with an empty
	// name is dropped by the template.
	LinkName string `json:"link_name,omitempty"`
	// LinkURL is the link target (link_url); a row with an empty URL is
	// dropped.
	LinkURL string `json:"link_url,omitempty"`
	// LinkLogo is the image logo (link_logo); required for type-1 image links.
	LinkLogo string `json:"link_logo,omitempty"`
	// LinkType is 1 for an image link, anything else for a text link.
	LinkType int `json:"link_type,omitempty"`
}

// Routes are the resolved mac_url() URLs the template links to. In production
// the SSR theme resolver supplies these; DefaultRoutes provides the kit
// defaults for previews/tests.
type Routes struct {
	MapIndex   string `json:"map_index"`   // mac_url('map/index')
	GbookIndex string `json:"gbook_index"` // mac_url('gbook/index')
	RankIndex  string `json:"rank_index"`  // mac_url('label/rank')
	TopicIndex string `json:"topic_index"` // mac_url('topic/index')
	VodLast    string `json:"vod_last"`    // mac_url('vod/last')
	UserIndex  string `json:"user_index"`  // mac_url('user/index')
	UserFavs   string `json:"user_favs"`   // mac_url('user/favs')
}

// DefaultRoutes returns the kit default route URLs (plain v11 routes; the real
// URL shapes are an SSR concern).
func DefaultRoutes() Routes {
	return Routes{
		MapIndex:   "/map/index",
		GbookIndex: "/gbook/index",
		RankIndex:  "/label/rank",
		TopicIndex: "/topic/index",
		VodLast:    "/vod/last",
		UserIndex:  "/user/index",
		UserFavs:   "/user/favs",
	}
}

// Config is the full render input for site_footer: designer props plus the
// runtime maccms context, the resolved theme design config, the resolved type
// rows (mac_type result, in order), the raw friend links (mac_link result) and
// the resolved route URLs.
type Config struct {
	Props       Props        `json:"props"`
	Context     Context      `json:"context"`
	ThemeDesign ThemeDesign  `json:"theme_design"`
	Types       []TypeRow    `json:"types"`
	FriendLinks []FriendLink `json:"friend_links"`
	Routes      Routes       `json:"routes"`

	// ImgURL is the mac_url_img equivalent: the SSR/theme layer resolves a
	// relative image path (logo / friend-link logo) to a full URL. nil returns
	// a non-prefixed value unchanged. It is not part of the JSON contract.
	ImgURL func(string) string `json:"-"`
}

// DefaultConfig returns the kit defaults, mirroring the v11 fixture
// fixtures/default.json (props variant=default, copyright="", show_nav=true,
// show_friends=true, logo="") plus the component.json defaults for show_links
// (true) and type_limit (6), path "/", path_tpl "/" and the default routes.
func DefaultConfig() Config {
	return Config{
		Props:   DefaultProps(),
		Context: Context{Path: "/", PathTpl: "/"},
		Routes:  DefaultRoutes(),
	}
}
