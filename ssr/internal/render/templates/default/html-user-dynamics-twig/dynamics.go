// Package userdynamics renders the default theme 会员中心「我的圈子 / 我的动态」
// page (GET /user/dynamics, v11 `UserDynamics::dynamics`,
// theme/default/html/user/dynamics.twig extending user/_user_layout.twig) as a
// server-side, JavaScript-free first screen, faithfully reproducing the twig's
// tag structure, attributes and escaping.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and a same-package Render entrypoint. It is not
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/user/dynamics.twig, driven by
// app/web/controller/UserDynamics.php:32 which renders FeedService::myTimeline
// — the same source as GET /api/feed/me): the first screen — the document
// shell, the member-center left nav, the mobile back-to-member-center bar, the
// 我的圈子 hero, the 关系/粉丝/私信 tab rail, the 我的动态 section head with the
// 好友动态/我的动态 subtabs, the server-side list of the member's own dynamics
// (author is always 我, the seven v11 type labels, the body text, the
// synthesized action text for the three body-less types fav/follow/share, the
// 查看内容 content link, and the created_at time), the infinite/loading/empty
// scaffolding, the cursor pager and the private-message composer — is fully
// server-rendered and readable without JavaScript.
//
// Progressive-enhancement behaviour driven by JavaScript is intentionally
// absent here so the first screen stays readable and navigable without JS: the
// tab rail (dynamics/following/fans/messages view switch), the subtab switch,
// the 好友动态 sub-view (a separate /api/feed/following fetch), the per-row
// profile cards, the message composer and the `user-dynamics-api.js` asset are
// rendered inert (buttons only, no <script>), matching the slice's no-JS
// contract. The v11 inline pager script is likewise absent; instead the
// 下一页 control is rendered as a real server-side link to
// `/user/dynamics?cursor=N` when a next cursor exists, while the twig's
// data-next-cursor/data-social-page/data-lang attributes are preserved so the
// progressive-enhancement script can still take over once the integrator
// re-attaches it.
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template; unsafe URL schemes are neutralized in
// href/src attributes (javascript: becomes #ZgotmplZ). Unlike v11
// comment.twig, dynamics.twig never uses |raw, so the body text and type
// labels render as plain escaped text nodes (no [em:NN] expansion, no raw
// HTML, no double escaping).
//
// URL generation is owned by the D05 url_rule service in the server module
// (server/service/ssr/urlrule), which this standalone ssr module cannot
// import: the 查看内容 content link (v11 dynamics.twig
// url_play/url_vod/url_art/url_manga) arrives pre-resolved
// (Item.ContentURL) and this slice only applies the v11 factory url_rule
// defaults when an item carries no pre-resolved URL (vod → /vod/{rid}.html,
// art → /art/{rid}.html, manga → /manga/{rid}.html, from
// ConfigService::factoryDefaults('url_rule'); the v11 playlink.btn=true →
// url_play(rid,1,1) case is left to the integrator to pre-resolve, since
// theme('playlink') is server-side config).
//
// Two structural guarantees, both mirroring v11 exactly:
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page, so this model has no Canonical field and the template renders none
//     — a canonical URL is structurally impossible.
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     and its subclasses never call PageCacheGate (opt-in), so the page is
//     per-user and structurally uncacheable. This package likewise performs no
//     cache read/write; the renderer is stateless.
//
// The model re-declares the render-half of the D11 feed read model
// (server/service/social/feed.Item — id/user_id/type/mid/rid/pid/text/
// created_at) because the SSR module and the server module are separate Go
// modules; the integrator maps GET /api/feed/me items (plus the pre-resolved
// ContentURL) straight into Item.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. 登录守卫：未登录访问 /user/dynamics 302 到 /user/login（v11
//     MemberPageGuard::LOGIN_PATH）—— 不在本切片，由整合人在 SSR 路由/守卫层
//     接线（依赖 08-member 身份）。
//  2. 数据源：本页首屏数据与 GET /api/feed/me 同源（FeedService::myTimeline），
//     由整合人把内部 feed 读模型映射进 Items/NextCursor，并预解析 ContentURL
//     （依赖 server 模块 D05 url_rule 与 theme('playlink') 配置）。
//  3. 左栏导航 Nav 是会员中心共享布局，由整合人统一供给（组件 ≠ 整站）。
//  4. render.Render 的 embed 通配不递归 templates/default/*，本包模板尚未进入
//     受信模板集，需整合人扩展 render 的 dispatch 或让内部页面 API 直接调用
//     本包的 Render。
package userdynamics

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"strings"
)

// v11 i18n 出厂文案（zh-Hans；theme_lang 回退值固定）。
const (
	// DefaultNavTitle is the document-title fragment, mobile nav title, hero h1,
	// section kicker and first tab label (v11 data-lang=social_circle and
	// title_user_dynamics, zh-Hans: 我的圈子).
	DefaultNavTitle = "我的圈子"
	// DefaultHeroCopy is the hero sub-copy (v11 data-lang=social_hero_copy,
	// zh-Hans: 分享近况，发现朋友的新动态).
	DefaultHeroCopy = "分享近况，发现朋友的新动态"
	// DefaultSectionTitle is the 我的动态 section heading (v11
	// data-lang=social_my_dynamics, zh-Hans: 我的动态).
	DefaultSectionTitle = "我的动态"
	// DefaultAuthor is the fixed author label for the member's own dynamics
	// (v11 `_author`, data-lang=ui_1681525453, zh-Hans: 我).
	DefaultAuthor = "我"
	// DefaultEmptyTitle is the empty-state title (v11 data-lang=social_empty,
	// zh-Hans: 暂无内容).
	DefaultEmptyTitle = "暂无内容"
	// DefaultEmptyCopy is the empty-state copy (v11 data-lang=ui_616a1122b4,
	// zh-Hans: 这里还没有新动态).
	DefaultEmptyCopy = "这里还没有新动态"
	// DefaultEndMarker is the end-of-stream marker (v11 data-lang=ui_1fe9009c96,
	// zh-Hans: 没有更多了).
	DefaultEndMarker = "没有更多了"
	// DefaultLoading is the loading placeholder (v11 data-lang=string_loading,
	// zh-Hans: 加载中~).
	DefaultLoading = "加载中~"
	// DefaultPageBase is the cursor-pager base URL (v11 inline script builds
	// window.location.pathname + '?cursor=N').
	DefaultPageBase = "/user/dynamics"
)

// v11 url_rule factory defaults (ConfigService::factoryDefaults('url_rule')),
// used only as the 查看内容 link fallback when the integrator supplies no
// pre-resolved Item.ContentURL.
const (
	// DefaultVodURLFmt is url_rule.vod factory default (`/vod/{id}.html`); used
	// for mid=1 when theme('playlink').btn is false (the factory default).
	DefaultVodURLFmt = "/vod/%d.html"
	// DefaultArtURLFmt is url_rule.art factory default (`/art/{id}.html`).
	DefaultArtURLFmt = "/art/%d.html"
	// DefaultMangaURLFmt is url_rule.manga factory default (`/manga/{id}.html`).
	DefaultMangaURLFmt = "/manga/%d.html"
)

// AvatarFallback is the v11 fixed member avatar fallback (v11 `_avatar_fallback`
// = _path_tpl ~ '/images/member/touxiang.png').
const AvatarFallback = "/theme/default/images/member/touxiang.png"

// v11 dynamics.twig `_type_text` / `_type_lang` (zh-Hans label + i18n key).
var typeText = map[string]string{
	"fav":     "收藏",
	"comment": "评论",
	"reply":   "回复",
	"follow":  "关注",
	"share":   "分享",
	"danmaku": "弹幕",
	"chat":    "聊天",
}

var typeLang = map[string]string{
	"fav":     "string_fav",
	"comment": "manga_comment",
	"reply":   "string_pinglun_huifu",
	"follow":  "notify_type_follow",
	"share":   "string_vod_share",
	"danmaku": "ui_a1728ac04a",
	"chat":    "ui_c0abbfb414",
}

// v11 dynamics.twig `_mid_label` / `_mid_lang` (content-module label + i18n key).
var midLabel = map[int64]string{
	1: "影片", 2: "文章", 3: "专题", 8: "演员", 9: "角色", 11: "网站", 12: "漫画",
}

var midLang = map[int64]string{
	1: "ui_f3b2dbff60", 2: "ui_c75625dccf", 3: "string_topic", 8: "ui_696204cd45",
	9: "string_role", 11: "ui_beb6c0bd8a", 12: "ui_fe14807693",
}

//go:embed dynamics.html
var dynamicsFS embed.FS

var dynamicsTmpl = template.Must(template.ParseFS(dynamicsFS, "dynamics.html"))

// DynamicsTitle builds the v11 html/user/dynamics.twig document <title>:
//
//	theme_lang('title_user_dynamics', '我的圈子') - site.name
//	→ 「我的圈子 - site.name」
//
// (dynamics.twig overrides the user_title block, so the member-center default
// 「{name}中心 / 会员中心」 is not used). The internal page API resolves
// Page.Title with this value before rendering.
func DynamicsTitle(siteName string) string {
	return DefaultNavTitle + " - " + siteName
}

// NavItem is one left member-navigation entry (v11 user/_user_layout.twig
// show-pc list). It is supplied by the integrator because the member-center
// left nav is a shared layout concern, not a per-template slice.
type NavItem struct {
	// Title is the nav label (v11 span data-lang text).
	Title string `json:"title"`
	// URL is the nav href (v11 <a href>).
	URL string `json:"url"`
}

// Item is one entry in the 我的动态 timeline, mirroring the D11 feed read
// model (server/service/social/feed.Item and GET /api/feed/me) exactly:
// id/user_id/type/mid/rid/pid/text/created_at, plus the SSR-only ContentURL
// enrichment for the 查看内容 link. Every field reaches the browser via
// html/template contextual escaping.
type Item struct {
	// ID is the dynamic row id (the cursor position).
	ID int64 `json:"id"`
	// UserID is the author id; for /user/dynamics it is always the current
	// member (the page renders the author as 我 regardless).
	UserID int64 `json:"user_id"`
	// Type is one of the seven registered dynamic types
	// (fav/comment/reply/follow/share/danmaku/chat).
	Type string `json:"type"`
	// MID is the content module id (1 vod / 2 art / 3 topic / 8 actor /
	// 9 role / 11 website / 12 manga).
	MID int64 `json:"mid"`
	// RID is the content id the dynamic points at (0 when none).
	RID int64 `json:"rid"`
	// PID is the related id (a parent comment id for reply, the followed user
	// id for follow).
	PID int64 `json:"pid"`
	// Text is the body text (may be empty for fav/follow/share dynamics).
	Text string `json:"text"`
	// CreatedAt is the v11 `date('Y-m-d H:i:s')` display time.
	CreatedAt string `json:"created_at"`
	// ContentURL is the pre-resolved 查看内容 link (v11 url_play/url_vod/
	// url_art/url_manga). Empty falls back to the url_rule factory default.
	ContentURL string `json:"content_url,omitempty"`
}

// Author returns the fixed author label rendered for every /user/dynamics row
// (v11 `_author = '我'`): this page always lists the member's own dynamics, so
// the author is always the current member regardless of UserID.
func (it Item) Author() string { return DefaultAuthor }

// TypeLabel returns the zh-Hans display label for the dynamic type, mirroring
// v11 dynamics.twig `_type_text[item.type]|default(item.type)`.
func (it Item) TypeLabel() string {
	if l, ok := typeText[it.Type]; ok {
		return l
	}
	return it.Type
}

// TypeLang returns the i18n key for the dynamic type's data-lang attribute, or
// "" for an unregistered type (v11 renders data-lang only when
// `_type_lang[item.type]` is defined).
func (it Item) TypeLang() string {
	return typeLang[it.Type]
}

// ContentLabel returns the zh-Hans label for the content module id, mirroring
// v11 dynamics.twig `_mid_label[item.mid]|default('内容')`.
func (it Item) ContentLabel() string {
	if l, ok := midLabel[it.MID]; ok {
		return l
	}
	return "内容"
}

// ContentLang returns the i18n key for the content-module label's data-lang
// attribute (v11 `_mid_lang[item.mid]|default('ui_2d711b09bd')`).
func (it Item) ContentLang() string {
	if l, ok := midLang[it.MID]; ok {
		return l
	}
	return "ui_2d711b09bd"
}

// Body returns the first-screen body text: the item's own text trimmed of
// surrounding whitespace (v11 `item.text|default("")|trim`). An empty body
// falls through to the synthesized action text via Action.
func (it Item) Body() string {
	return strings.TrimSpace(it.Text)
}

// Action returns the synthesized action type for a body-less dynamic, mirroring
// v11 `_act` (`(_body is empty and item.type in ['fav','follow','share']) ?
// item.type : ""`). comment/reply/danmaku/chat with empty text yield "" and the
// template omits the body row entirely.
func (it Item) Action() string {
	if it.Body() != "" {
		return ""
	}
	switch it.Type {
	case "follow", "fav", "share":
		return it.Type
	default:
		return ""
	}
}

// ActionText returns the zh-Hans action text for the body-less types, mirroring
// v11 dynamics.twig: follow → 关注了用户, fav → 收藏了, share → 分享了.
func (it Item) ActionText() string {
	switch it.Action() {
	case "follow":
		return "关注了用户"
	case "fav":
		return "收藏了"
	case "share":
		return "分享了"
	default:
		return ""
	}
}

// ActionLang returns the i18n key for the action text's data-lang attribute
// (v11 follow→ui_d35c4637ef, fav→ui_a5befcc790, share→ui_a9d83aa55a).
func (it Item) ActionLang() string {
	switch it.Action() {
	case "follow":
		return "ui_d35c4637ef"
	case "fav":
		return "ui_a5befcc790"
	case "share":
		return "ui_a9d83aa55a"
	default:
		return ""
	}
}

// HasContentLink reports whether the 查看内容 link renders (v11
// `item.rid > 0 and item.mid in [1, 2, 12]`).
func (it Item) HasContentLink() bool {
	return it.RID > 0 && (it.MID == 1 || it.MID == 2 || it.MID == 12)
}

// ContentHref returns the 查看内容 link target: the pre-resolved ContentURL
// when set, else the url_rule factory default for the content module
// (mid=1 → /vod/{rid}.html, mid=2 → /art/{rid}.html, mid=12 →
// /manga/{rid}.html). It returns "" when HasContentLink is false.
func (it Item) ContentHref() string {
	if it.ContentURL != "" {
		return it.ContentURL
	}
	switch it.MID {
	case 1:
		return fmt.Sprintf(DefaultVodURLFmt, it.RID)
	case 2:
		return fmt.Sprintf(DefaultArtURLFmt, it.RID)
	case 12:
		return fmt.Sprintf(DefaultMangaURLFmt, it.RID)
	default:
		return ""
	}
}

// Page renders GET /user/dynamics. It has no Canonical field — see the package
// doc. The page is login-gated; the integrator's page guard 302-redirects
// guests before this render runs.
type Page struct {
	// SiteName is site.name, the document <title> fallback when Title is empty.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11: 我的圈子 - site.name, the
	// internal page API resolves the full title).
	Title string `json:"title,omitempty"`
	// Robots is the robots meta directive (member pages have none by default).
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Nav is the left member navigation (我的资料/消息中心/我的圈子/…), supplied
	// by the integrator because it is shared across all member-center pages.
	Nav []NavItem `json:"nav,omitempty"`

	// Items is the first-screen list of the member's own dynamics (the GET
	// /api/feed/me items). It may be empty (renders the empty state).
	Items []Item `json:"items,omitempty"`

	// NextCursor is the feed page's next_cursor: the id of this page's last raw
	// row, or nil at the end of the stream. It is passed back as ?cursor=N for
	// the next page, mirroring the feed cursor pagination contract.
	NextCursor *int64 `json:"next_cursor,omitempty"`
}

// HasItems reports whether the timeline has any server-rendered item (drives
// the list vs empty-state branch).
func (p Page) HasItems() bool { return len(p.Items) > 0 }

// HasNext reports whether there is a next cursor page (NextCursor non-nil).
func (p Page) HasNext() bool { return p.NextCursor != nil }

// NextCursorValue returns the cursor as a string for the pager's
// data-next-cursor attribute, or "" when there is no next page (v11
// `_next|default("")`).
func (p Page) NextCursorValue() string {
	if p.NextCursor == nil {
		return ""
	}
	return strconv.FormatInt(*p.NextCursor, 10)
}

// NextHref returns the cursor-pager link to the next page, or "" when there is
// no next page (so the template renders a disabled 下一页 instead of a link).
func (p Page) NextHref() string {
	if p.NextCursor == nil {
		return ""
	}
	return DefaultPageBase + "?cursor=" + strconv.FormatInt(*p.NextCursor, 10)
}

// Render executes the default theme 我的圈子 template into w. Write errors
// propagate so the SSR handler can map a non-nil error to the controlled error
// page (错误态 contract) instead of swallowing it.
func Render(w io.Writer, p Page) error {
	return dynamicsTmpl.ExecuteTemplate(w, "dynamics.html", p)
}
