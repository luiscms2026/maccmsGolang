package assetmatrix

import "strings"

// pageKind distinguishes a page-matrix candidate's classification bucket.
type pageKind int

const (
	// kindRenderPage is an HTML template page: it maps to a page-type and is
	// classified against the real SSR render entries.
	kindRenderPage pageKind = iota
	// kindEndpoint is a non-HTML endpoint (feed/302/preview/health/js-asset)
	// that is not a three-theme SSR render page and is deliberately excluded.
	kindEndpoint
)

// templateKind distinguishes a templates.tsv candidate's classification bucket.
type templateKind int

const (
	// kindPage is a renderable page template: classified against the SSR.
	kindPage templateKind = iota
	// kindSharedPartial is a shared fragment (layout/widget/_generic/`_`-prefixed)
	// folded into page templates in the Go rewrite, never a standalone render.
	kindSharedPartial
	// kindFeed is an RSS/feed template, not an HTML page.
	kindFeed
)

// langVariantReason is the honest annotation for a :lang-prefixed route: the
// SSR renders zh-Hans only and has no language dispatch, so the variant must
// not be silently marked rendered (缺译/禁用语言不得静默标已渲染).
const langVariantReason = "语言前缀变体（:lang），SSR 仅 zh-Hans、未实现多语言派发（禁用语言/缺译不得静默标已渲染）"

// htmlWithoutEntryReason is the honest annotation for a page-type whose .html
// template exists but is not wired to a render entry (待联调).
const htmlWithoutEntryReason = "html 模板存在但未接渲染入口（待联调，不能静默标已渲染）"

// sharedPartialReason is the negative example for shared partials (layout/
// widget/_generic/`_`-prefixed) that are folded into page templates in the Go
// rewrite and are never standalone render targets.
const sharedPartialReason = "共享片段/布局/组件宏模板（layout/widget/_generic/`_`前缀），非独立页面，Go 重写时并入页面模板（负例）"

// feedTemplateReason is the negative example for RSS/feed templates.
const feedTemplateReason = "RSS/feed 模板（非 HTML 页面，产出 urlset/rss 而非三主题页面壳）"

// componentUncoveredReason is the honest annotation for page-builder-kit twig
// files: the PageBuilder component system is in scope (confirmed.md B04, issues
// D06) but the Go-native component/builder implementation has not landed at this
// baseline, so they are 未覆盖 rather than excluded. 组件不等于整站: the Go
// rewrite does not execute Twig, and the builder implementation stays with D06.
const componentUncoveredReason = "PageBuilder 组件在范围内但 Go 原生组件/搭建器尚未落地（D06 未实现，未覆盖）；三主题 SSR 不执行 Twig，组件不等于整站（如实标注未覆盖）"

// endpointReasons maps a non-page endpoint page-type to its negative example.
var endpointReasons = map[string]string{
	"rss":         "RSS/feed 输出端点（非 HTML 模板页，不属三主题 SSR 页面渲染范围）",
	"content_rss": "内容 RSS/feed 输出端点（非 HTML 模板页）",
	"ad":          "广告点击 302 跳转端点（AdClickService，非 HTML 模板页）",
	"pwa":         "PWA manifest/sw/offline 资源端点（非 HTML 模板页）",
	"healthz":     "健康检查端点（非 HTML 模板页）",
	"theme_asset": "模板包静态资源预览端点（td-pkg-asset，非 HTML 模板页）",
	"player_js":   "播放器静态 JS 端点（/player/:file、/static/player/doudou.js，非 HTML 模板页）",
}

// endpointReason returns the negative example for a non-page endpoint page-type.
func endpointReason(pageType string) string {
	if r, ok := endpointReasons[pageType]; ok {
		return r
	}
	return "非 HTML 模板页/动态或转发端点（不属三主题 SSR 页面渲染范围）"
}

// isLangVariant reports whether a route carries the :lang multi-language prefix.
func isLangVariant(route string) bool {
	return strings.HasPrefix(route, "/:lang")
}

// pageTypeOf maps a page-matrix action (Controller/action) to a canonical page
// type and its classification kind. The page type is the SSR render directory
// name for the page types the SSR can render, and a canonical v11 page-type
// name otherwise. Actions mapping to non-HTML endpoints return kindEndpoint.
func pageTypeOf(action string) (pageType string, kind pageKind) {
	return PageTypeOf(action)
}

// PageTypeOf returns the canonical page-type directory name for an action
// (e.g. "Vod/show" -> "vod_detail"), and whether it is a render page. It is
// the exported form of the action->page-type mapping shared with the backlog
// dumper and the feature-surface dispatcher.
func PageTypeOf(action string) (pageType string, kind pageKind) {
	switch action {
	// --- homepage and site-publish gate / language switch ---
	case "Index/index":
		return "home", kindRenderPage
	case "Index/enter", "Index/publishGroup":
		return "publish_gate", kindRenderPage
	case "Index/switchLang":
		return "lang_switch", kindRenderPage

	// --- vod and its sub-features ---
	case "Vod/index":
		return "vod_index", kindRenderPage
	case "Vod/show":
		return "vod_detail", kindRenderPage
	case "Vod/last":
		return "vod_last", kindRenderPage
	case "Vod/copyright":
		return "vod_copyright", kindRenderPage
	case "VodRole/show":
		return "vod_role", kindRenderPage
	case "ModuleShow/vod":
		return "vod_show", kindRenderPage
	case "ModuleShow/art":
		return "art", kindRenderPage
	case "ModuleShow/manga":
		return "manga", kindRenderPage

	// --- type / search ---
	case "Type/show":
		return "type_index", kindRenderPage
	case "Search/show":
		return "vod_search", kindRenderPage
	case "Search/hub":
		return "search_hub", kindRenderPage

	// --- content pages ---
	case "Art/index", "Art/show", "Art/page":
		return "art", kindRenderPage
	case "Manga/index", "Manga/show", "Manga/chapter":
		return "manga", kindRenderPage
	case "Actor/index", "Actor/show":
		return "actor", kindRenderPage
	case "Role/index", "Role/show":
		return "role", kindRenderPage
	case "Topic/index", "Topic/show":
		return "topic", kindRenderPage
	case "Website/index", "Website/show":
		return "website", kindRenderPage
	case "Plot/index", "Plot/show", "Plot/search":
		return "plot", kindRenderPage

	// --- live ---
	case "Live/index":
		return "live_index", kindRenderPage
	case "Live/show":
		return "live_detail", kindRenderPage

	// --- map / gbook / comment / label ---
	case "Map/index":
		return "map", kindRenderPage
	case "Gbook/index":
		return "gbook", kindRenderPage
	case "CommentPage/index":
		return "comment", kindRenderPage
	case "Label/rank", "Label/show":
		return "label", kindRenderPage

	// --- play / down / player js asset ---
	case "Play/show", "Play/player":
		return "play", kindRenderPage
	case "Down/show", "Down/downer":
		return "down", kindRenderPage
	case "Player/js":
		// /player/:file and /static/player/doudou.js are JS asset endpoints, not
		// HTML template pages.
		return "player_js", kindEndpoint

	// --- AI chat / AI generation / AI search ---
	case "AiChat/show":
		return "ai_chat", kindRenderPage
	case "AiChat/thread":
		// GET /ai-chat/:id and /:lang/ai-chat/:id are the per-thread/session
		// page (AiChat::thread, route.php:364-365). The SSR renders only
		// AiChat::show (GET /ai-chat) — the default theme's ai_chat package
		// declares a single Render entry for index.html; there is no thread/
		// session render entry in any theme (kanju's ai_chat/session template
		// has no Go render entry either). Mapping thread to ai_chat would
		// silently mark an unimplemented page as implemented, so it gets its
		// own page type and stays honestly Uncovered.
		return "ai_chat_thread", kindRenderPage
	case "Ai/index", "Ai/create", "Ai/cases":
		return "ai", kindRenderPage
	case "AiSearch/index", "AiSearch/today":
		return "ai_search", kindRenderPage

	// --- theme-plugin-only pages ---
	case "ShortDrama/index", "ShortDrama/show":
		return "short_drama", kindRenderPage
	case "Playlist/explore", "Playlist/mine", "Playlist/shareCode", "Playlist/show":
		return "playlists", kindRenderPage
	case "Calendar/index":
		return "calendar", kindRenderPage
	case "Midnight/index", "Midnight/catalog":
		return "midnight", kindRenderPage
	case "Entry/download", "Entry/home":
		return "download", kindRenderPage
	case "Series/index", "Series/show":
		return "series", kindRenderPage
	case "Recommended/index":
		return "recommended", kindRenderPage

	// --- verify (captcha) ---
	case "Verify/index":
		return "verify", kindRenderPage

	// --- member center shell (the three pages the SSR user package renders) ---
	case "UserInfo/index", "UserAuthPage/login", "UserInfo/info":
		return "user", kindRenderPage

	// --- member center sub-pages / ajax / legacy POST (not yet rendered) ---
	case "User/inviteVisit", "User/visit",
		"UserAuthPage/ajaxLogin", "UserAuthPage/findpass", "UserAuthPage/findpassMsg",
		"UserAuthPage/logout", "UserAuthPage/reg",
		"UserBindPage/bind", "UserBindPage/unbind",
		"UserCards/cards",
		"UserCenterPages/plog", "UserCenterPages/portrait", "UserCenterPages/ulog", "UserCenterPages/ulogDel",
		"UserCheckin/checkin", "UserDynamics/dynamics",
		"UserGroupPage/ajaxUpgrade", "UserGroupPage/benefits", "UserGroupPage/popedom", "UserGroupPage/upgrade",
		"UserInfo/ajaxInfo",
		"UserInvitePage/invite", "UserInvitePage/reward",
		"UserLegacyAjax/ajaxBuyPopedom", "UserLegacyAjax/ajaxUlog", "UserLegacyPost/handle",
		"UserMall/ajaxMallGoods", "UserMall/ajaxMallOrders", "UserMall/mall", "UserMall/mallOrders",
		"UserNotify/notify",
		"UserOAuthPage/loginCallback", "UserOAuthPage/oauth",
		"UserPayPages/buy", "UserPayPages/buySubmit", "UserPayPages/gopay", "UserPayPages/pay",
		"UserRecords/downs", "UserRecords/favs", "UserRecords/plays",
		"UserSocialPage/comment", "UserSocialPage/gbook",
		"UserTrade/cash", "UserTrade/orderInfo", "UserTrade/orderInfoById", "UserTrade/orders":
		return "user_sub", kindRenderPage

	// --- non-HTML endpoints ---
	case "Rss/index":
		return "rss", kindEndpoint
	case "ContentRss/show":
		return "content_rss", kindEndpoint
	case "Ad/click":
		return "ad", kindEndpoint
	case "Pwa/manifest", "Pwa/sw", "Pwa/offline":
		return "pwa", kindEndpoint
	case "Healthz/index":
		return "healthz", kindEndpoint
	case "ThemePackAsset/serve":
		return "theme_asset", kindEndpoint

	default:
		// Unknown action: still a render-page candidate so it is never silently
		// dropped; it falls through to uncovered with the action as page-type.
		return action, kindRenderPage
	}
}

// templatePageTypeOf maps a templates.tsv path to a canonical page type and its
// classification kind. Root fragments (no slash) and `_`-prefixed files are
// shared partials; rss.twig files are feeds; the rest map through their
// html/<dir>/<file> layout, with file-level refinement for the vod/live/index/
// user/public directories.
func templatePageTypeOf(path string) (pageType string, kind templateKind) {
	if !strings.Contains(path, "/") {
		// Root fragment such as "close.twig" (global iframe close).
		return "close", kindSharedPartial
	}
	parts := strings.Split(path, "/")
	if len(parts) < 3 {
		return "root", kindSharedPartial
	}
	dir := parts[1]  // e.g. "vod"
	file := parts[2] // e.g. "index.twig"
	base := strings.TrimSuffix(file, ".twig")

	if base == "rss" {
		return "rss", kindFeed
	}
	if base == "" || strings.HasPrefix(base, "_") {
		return dir, kindSharedPartial
	}
	switch dir {
	case "_generic", "layout", "widget":
		return dir, kindSharedPartial

	case "vod":
		switch base {
		case "index":
			return "vod_index", kindPage
		case "show":
			return "vod_show", kindPage
		case "detail":
			return "vod_detail", kindPage
		case "detail_pwd":
			// detail_pwd.twig is the password-gate page (v11 introduces
			// widget/vod_pwd_gate.twig with the unlock form + POST endpoint),
			// not the plain detail page. The Go vod_detail render entry embeds
			// only detail.html (default shows a restricted notice; kanju/lulu
			// carry no password/restricted/popedom fields or template logic),
			// so folding detail_pwd into vod_detail would silently mark an
			// unimplemented gate page as implemented. It stays its own page
			// type and is honestly Uncovered.
			return "vod_detail_pwd", kindPage
		case "search":
			return "vod_search", kindPage
		case "search_hub":
			return "search_hub", kindPage
		case "play", "player", "player_pwd":
			return "play", kindPage
		case "down", "downer", "downer_pwd":
			return "down", kindPage
		case "last":
			return "vod_last", kindPage
		case "copyright":
			return "vod_copyright", kindPage
		case "role":
			return "vod_role", kindPage
		default:
			return "vod", kindPage
		}

	case "live":
		if base == "detail" {
			return "live_detail", kindPage
		}
		return "live_index", kindPage

	case "index":
		switch base {
		case "publish_gate", "publish_group":
			return "publish_gate", kindPage
		default:
			return "home", kindPage
		}

	case "user":
		switch base {
		case "index", "login", "info":
			return "user", kindPage
		default:
			return "user_sub", kindPage
		}

	case "type":
		return "type_index", kindPage
	case "map":
		return "map", kindPage
	case "ai_chat":
		return "ai_chat", kindPage

	case "public":
		switch base {
		case "download":
			return "download", kindPage
		case "verify":
			return "verify", kindPage
		default:
			// 404.twig / jump.twig — utility error/redirect pages.
			return "public_" + base, kindPage
		}

	case "updates":
		return "calendar", kindPage
	case "midnight":
		return "midnight", kindPage
	case "art":
		return "art", kindPage
	case "manga":
		return "manga", kindPage
	case "actor":
		return "actor", kindPage
	case "role":
		return "role", kindPage
	case "topic":
		return "topic", kindPage
	case "website":
		return "website", kindPage
	case "plot":
		return "plot", kindPage
	case "gbook":
		return "gbook", kindPage
	case "comment":
		return "comment", kindPage
	case "label":
		// label/recommended.twig is lulu's 推荐 page; the rest (rank and the
		// _rank_card/_rank_inserted_ad partials) are the label/rank page.
		if base == "recommended" {
			return "recommended", kindPage
		}
		return "label", kindPage
	case "ai":
		return "ai", kindPage
	case "ai_search":
		return "ai_search", kindPage
	case "short_drama":
		return "short_drama", kindPage
	case "playlists":
		return "playlists", kindPage
	case "series":
		return "series", kindPage

	default:
		return dir, kindPage
	}
}
