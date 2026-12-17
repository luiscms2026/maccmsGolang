package pagebuilder

import "strings"

// RegionNames is the fixed Page Builder region order, mirroring v11
// PageRegistry::REGION_NAMES. sanitizePbPage / sanitizeHomepagePage always emit
// these six regions in this order.
var RegionNames = []string{"site_header", "hero", "channel", "content", "sidebar", "footer"}

// AuthModalVirtualRoute is the virtual route for the site-wide login modal
// config (not a front-facing URL).
const AuthModalVirtualRoute = "__auth_modal__"

// AuthPageRoutes are the full-page auth routes (layout=auth, no header/footer).
var AuthPageRoutes = []string{"user/login", "user/findpass", "user/findpass_msg"}

// AuthPageConfigAliases maps an alias auth route to the route whose draft page
// it shares (v11 AUTH_PAGE_CONFIG_ALIASES).
var AuthPageConfigAliases = map[string]string{"user/findpass_msg": "user/findpass"}

// MemberDesignableRoutes are the member shell routes editable in Page Builder.
var MemberDesignableRoutes = []string{
	"user/index", "user/notify", "user/upgrade", "user/buy", "user/orders",
	"user/cards", "user/benefits", "user/favs", "user/plays", "user/info",
	"user/dynamics", "user/checkin", "user/invite", "user/plog", "user/mall",
	"user/mall_orders", "user/bind", "user/unbind", "user/cash", "user/login",
	"user/findpass",
}

// NonDesignablePageTypes are registered page types that Page Builder does not
// visually orchestrate (gate / map).
var NonDesignablePageTypes = map[string]struct{}{"gate": {}, "map": {}}

// NonDesignableRoutes are registered routes without a Page Builder entry.
var NonDesignableRoutes = map[string]struct{}{
	"vod/search_hub": {}, "art/search": {}, "user/popedom": {}, "vod/down": {},
	"comment/index": {}, "live/index": {}, "live/play": {}, "plot/index": {},
	"plot/detail": {}, "special/index": {}, "special/detail": {}, "role/show": {},
	"role/index": {}, "role/detail": {},
}

// RouteMeta is one PageRegistry row.
type RouteMeta struct {
	Route    string
	PageType string
	Group    string
	Module   string
	Action   string
}

// routeRows is the v11 PageRegistry::routes() table (route, page_type, group).
var routeRows = []RouteMeta{

	{Route: "index/index", PageType: "home", Group: "首页", Module: "index", Action: "index"},
	{Route: "vod/type", PageType: "list", Group: "视频", Module: "vod", Action: "type"},
	{Route: "vod/show", PageType: "list", Group: "视频", Module: "vod", Action: "show"},
	{Route: "vod/search", PageType: "list", Group: "视频", Module: "vod", Action: "search"},
	{Route: "vod/search_hub", PageType: "list", Group: "视频", Module: "vod", Action: "search_hub"},
	{Route: "vod/index", PageType: "list", Group: "视频", Module: "vod", Action: "index"},
	{Route: "vod/detail", PageType: "detail", Group: "视频", Module: "vod", Action: "detail"},
	{Route: "vod/down", PageType: "detail", Group: "视频", Module: "vod", Action: "down"},
	{Route: "vod/copyright", PageType: "gate", Group: "视频", Module: "vod", Action: "copyright"},
	{Route: "vod/play", PageType: "play", Group: "视频", Module: "vod", Action: "play"},
	{Route: "vod/confirm", PageType: "gate", Group: "视频", Module: "vod", Action: "confirm"},
	{Route: "vod/detail_pwd", PageType: "gate", Group: "视频", Module: "vod", Action: "detail_pwd"},
	{Route: "vod/player_pwd", PageType: "gate", Group: "视频", Module: "vod", Action: "player_pwd"},
	{Route: "art/type", PageType: "list", Group: "文章", Module: "art", Action: "type"},
	{Route: "art/show", PageType: "list", Group: "文章", Module: "art", Action: "show"},
	{Route: "art/index", PageType: "list", Group: "文章", Module: "art", Action: "index"},
	{Route: "art/search", PageType: "list", Group: "文章", Module: "art", Action: "search"},
	{Route: "art/detail", PageType: "detail", Group: "文章", Module: "art", Action: "detail"},
	{Route: "art/detail_pwd", PageType: "gate", Group: "文章", Module: "art", Action: "detail_pwd"},
	{Route: "art/read", PageType: "read", Group: "文章", Module: "art", Action: "read"},
	{Route: "art/confirm", PageType: "gate", Group: "文章", Module: "art", Action: "confirm"},
	{Route: "manga/type", PageType: "list", Group: "漫画", Module: "manga", Action: "type"},
	{Route: "manga/show", PageType: "list", Group: "漫画", Module: "manga", Action: "show"},
	{Route: "manga/index", PageType: "list", Group: "漫画", Module: "manga", Action: "index"},
	{Route: "manga/detail", PageType: "detail", Group: "漫画", Module: "manga", Action: "detail"},
	{Route: "manga/play", PageType: "play", Group: "漫画", Module: "manga", Action: "play"},
	{Route: "manga/detail_pwd", PageType: "gate", Group: "漫画", Module: "manga", Action: "detail_pwd"},
	{Route: "manga/confirm", PageType: "gate", Group: "漫画", Module: "manga", Action: "confirm"},
	{Route: "actor/type", PageType: "list", Group: "演员", Module: "actor", Action: "type"},
	{Route: "actor/show", PageType: "list", Group: "演员", Module: "actor", Action: "show"},
	{Route: "actor/index", PageType: "list", Group: "演员", Module: "actor", Action: "index"},
	{Route: "actor/detail", PageType: "detail", Group: "演员", Module: "actor", Action: "detail"},
	{Route: "role/show", PageType: "list", Group: "角色", Module: "role", Action: "show"},
	{Route: "role/index", PageType: "list", Group: "角色", Module: "role", Action: "index"},
	{Route: "role/detail", PageType: "detail", Group: "角色", Module: "role", Action: "detail"},
	{Route: "website/type", PageType: "list", Group: "网址", Module: "website", Action: "type"},
	{Route: "website/show", PageType: "list", Group: "网址", Module: "website", Action: "show"},
	{Route: "website/index", PageType: "list", Group: "网址", Module: "website", Action: "index"},
	{Route: "website/detail", PageType: "detail", Group: "网址", Module: "website", Action: "detail"},
	{Route: "topic/index", PageType: "list", Group: "专题", Module: "topic", Action: "index"},
	{Route: "topic/detail", PageType: "detail", Group: "专题", Module: "topic", Action: "detail"},
	{Route: "plot/index", PageType: "list", Group: "剧情", Module: "plot", Action: "index"},
	{Route: "plot/detail", PageType: "detail", Group: "剧情", Module: "plot", Action: "detail"},
	{Route: "live/show", PageType: "list", Group: "直播", Module: "live", Action: "show"},
	{Route: "live/index", PageType: "list", Group: "直播", Module: "live", Action: "index"},
	{Route: "live/play", PageType: "play", Group: "直播", Module: "live", Action: "play"},
	{Route: "special/index", PageType: "list", Group: "专题页", Module: "special", Action: "index"},
	{Route: "special/detail", PageType: "detail", Group: "专题页", Module: "special", Action: "detail"},
	{Route: "map/index", PageType: "map", Group: "地图", Module: "map", Action: "index"},
	{Route: "comment/index", PageType: "list", Group: "评论", Module: "comment", Action: "index"},
	{Route: "label/rank", PageType: "rank", Group: "排行", Module: "label", Action: "rank"},
	{Route: "gbook/index", PageType: "gbook", Group: "留言", Module: "gbook", Action: "index"},
	{Route: "user/index", PageType: "member", Group: "会员", Module: "user", Action: "index"},
	{Route: "user/info", PageType: "member", Group: "会员", Module: "user", Action: "info"},
	{Route: "user/login", PageType: "member", Group: "会员", Module: "user", Action: "login"},
	{Route: "user/reg", PageType: "member", Group: "会员", Module: "user", Action: "reg"},
	{Route: "user/findpass", PageType: "member", Group: "会员", Module: "user", Action: "findpass"},
	{Route: "user/findpass_msg", PageType: "member", Group: "会员", Module: "user", Action: "findpass_msg"},
	{Route: "user/favs", PageType: "member", Group: "会员", Module: "user", Action: "favs"},
	{Route: "user/plays", PageType: "member", Group: "会员", Module: "user", Action: "plays"},
	{Route: "user/plog", PageType: "member", Group: "会员", Module: "user", Action: "plog"},
	{Route: "user/downs", PageType: "member", Group: "会员", Module: "user", Action: "downs"},
	{Route: "user/upgrade", PageType: "member", Group: "会员", Module: "user", Action: "upgrade"},
	{Route: "user/buy", PageType: "member", Group: "会员", Module: "user", Action: "buy"},
	{Route: "user/pay", PageType: "member", Group: "会员", Module: "user", Action: "pay"},
	{Route: "user/payment_weixin", PageType: "member", Group: "会员", Module: "user", Action: "payment_weixin"},
	{Route: "user/orders", PageType: "member", Group: "会员", Module: "user", Action: "orders"},
	{Route: "user/benefits", PageType: "member", Group: "会员", Module: "user", Action: "benefits"},
	{Route: "user/popedom", PageType: "member", Group: "会员", Module: "user", Action: "popedom"},
	{Route: "user/checkin", PageType: "member", Group: "会员", Module: "user", Action: "checkin"},
	{Route: "user/invite", PageType: "member", Group: "会员", Module: "user", Action: "invite"},
	{Route: "user/cards", PageType: "member", Group: "会员", Module: "user", Action: "cards"},
	{Route: "user/cash", PageType: "member", Group: "会员", Module: "user", Action: "cash"},
	{Route: "user/reward", PageType: "member", Group: "会员", Module: "user", Action: "reward"},
	{Route: "user/bind", PageType: "member", Group: "会员", Module: "user", Action: "bind"},
	{Route: "user/unbind", PageType: "member", Group: "会员", Module: "user", Action: "unbind"},
	{Route: "user/mall", PageType: "member", Group: "会员", Module: "user", Action: "mall"},
	{Route: "user/mall_orders", PageType: "member", Group: "会员", Module: "user", Action: "mall_orders"},
	{Route: "user/notify", PageType: "member", Group: "会员", Module: "user", Action: "notify"},
	{Route: "user/dynamics", PageType: "member", Group: "会员", Module: "user", Action: "dynamics"},
}

var routeTable = buildRouteTable()

func buildRouteTable() map[string]RouteMeta {
	m := make(map[string]RouteMeta, len(routeRows))
	for _, r := range routeRows {
		m[r.Route] = r
	}
	return m
}

// NormalizeRoute mirrors v11 PageRegistry::normalizeRoute: trim, backslash ->
// slash, strip a trailing .twig / .draft suffix. It does NOT map ""/"index" to
// "index/index" (that is the page sanitizer's job, v11 PageBuilderHomepageSanitizer::normalizeRoute);
// registry lookups treat "" as an absent route.
func NormalizeRoute(route string) string {
	route = strings.Trim(strings.ReplaceAll(route, "\\", "/"), "/")
	route = strings.TrimSuffix(route, ".twig")
	route = strings.TrimSuffix(route, ".draft")
	return route
}

// Get returns the RouteMeta for a normalized route.
func Get(route string) (RouteMeta, bool) {
	m, ok := routeTable[NormalizeRoute(route)]
	return m, ok
}

// IsRegistered reports whether the route is in the registry.
func IsRegistered(route string) bool {
	_, ok := Get(route)
	return ok
}

// IsAuthPageRoute mirrors v11 PageRegistry::isAuthPageRoute.
func IsAuthPageRoute(route string) bool {
	r := NormalizeRoute(route)
	for _, a := range AuthPageRoutes {
		if a == r {
			return true
		}
	}
	return false
}

// AuthPageConfigRoute mirrors v11 PageRegistry::authPageConfigRoute.
func AuthPageConfigRoute(route string) string {
	r := NormalizeRoute(route)
	if base, ok := AuthPageConfigAliases[r]; ok {
		return base
	}
	return r
}

// AuthPagePanelForRoute mirrors v11 PageRegistry::authPagePanelForRoute.
func AuthPagePanelForRoute(route string) string {
	switch NormalizeRoute(route) {
	case "user/login":
		return "login"
	case "user/findpass":
		return "findpass"
	case "user/findpass_msg":
		return "findpass_msg"
	}
	return ""
}

// IsMemberShellRoute mirrors v11 PageRegistry::isMemberShellRoute.
func IsMemberShellRoute(route string) bool {
	r := NormalizeRoute(route)
	if IsAuthPageRoute(r) {
		return false
	}
	for _, m := range MemberDesignableRoutes {
		if m == r {
			return true
		}
	}
	return false
}

// IsImmersiveRoute mirrors v11 PageRegistry::isImmersiveRoute.
func IsImmersiveRoute(route string) bool {
	r := NormalizeRoute(route)
	return r == "art/read" || r == "manga/play"
}

// IsChannellessModuleHomeRoute mirrors v11 PageRegistry::isChannellessModuleHomeRoute.
func IsChannellessModuleHomeRoute(route string) bool {
	r := NormalizeRoute(route)
	return r == "art/index" || r == "manga/index"
}

// IsEditableRoute mirrors v11 PageRegistry::isEditableRoute / isDesignableRoute.
func IsEditableRoute(route string) bool {
	r := NormalizeRoute(route)
	if r == AuthModalVirtualRoute {
		return true
	}
	meta, ok := Get(r)
	if !ok {
		return false
	}
	if meta.PageType == "member" {
		if IsAuthPageRoute(r) {
			_, aliased := AuthPageConfigAliases[r]
			return !aliased
		}
		return contains(MemberDesignableRoutes, r)
	}
	if _, non := NonDesignablePageTypes[meta.PageType]; non {
		return false
	}
	if _, non := NonDesignableRoutes[r]; non {
		return false
	}
	return true
}

// PageBuilderMode mirrors v11 PageRegistry::pageBuilderMode.
func PageBuilderMode(route string) string {
	r := NormalizeRoute(route)
	if r == AuthModalVirtualRoute {
		return "auth_modal"
	}
	if IsAuthPageRoute(r) {
		return "auth"
	}
	if IsMemberShellRoute(r) {
		return "member"
	}
	return "build"
}

// ApplyImmersivePageRegions mirrors v11 PageRegistry::applyImmersivePageRegions:
// keep only the content region, clear the other five.
func ApplyImmersivePageRegions(regions map[string]any) map[string]any {
	out := make(map[string]any, len(RegionNames))
	content, _ := regions["content"]
	for _, name := range RegionNames {
		if name == "content" {
			out[name] = content
		} else {
			out[name] = []any{}
		}
	}
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
