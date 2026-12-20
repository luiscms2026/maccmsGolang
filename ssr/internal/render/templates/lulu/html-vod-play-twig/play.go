// Package vodplay renders the lulu (噜噜视频) theme 播放页 (Play/show,
// GET /play/{id}/{sid}/{nid}) as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed play-page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html only, and its embed glob does not recurse into
// templates/lulu/*), so the internal page API must render through this package
// directly — that wiring is pending integration (待联调). It does not touch any
// public template, registry, route, menu or shared model.
//
// Faithful to v11 theme/lulu/html/vod/play.twig (+ widget/play_gate.twig,
// widget/icon.twig, vod/_play_icon_ads.twig and the layout/base.twig document
// shell essentials): the first screen — the document shell (title = `seo_ai.
// title ?: (vod.name ~ seos.play_name ~ " - " ~ site.name)`, SEO description/
// keywords, canonical, hreflang alternates, the video.other og/twitter social
// meta, the player-art.css + lulu-play.css page_css), the immersive top bar
// (back-to-detail link, "正在播放" title, share button), the NOW PLAYING header
// + h1 title, the trysee member hint, the player/gate shell, the episode nav,
// the icon ad strip and the "接着看" related grid — is fully server-rendered
// and readable/navigable without JavaScript. The artplayer player, the
// related-grid lazy fetch and the share/theme/popup scripts are progressive
// enhancement and are intentionally absent here (the related grid is already
// server-rendered from the resolved discover_related payload, exactly as v11
// emits it in the loop; the inline `<script>` that re-fetches `/api/vods` is
// JS-only and therefore omitted so the first screen stays readable without
// JavaScript).
//
// play_gate (VodPublicService::playPageGate) has four states — ok / locked /
// embed / closed — and this template mirrors v11 play.twig's `_show_gate`
// predicate verbatim: the gate renders for `locked`, `closed` and for `embed`
// with a reason other than `trysee`; every other state (including `ok`, and —
// unlike the default theme's deny-by-default play.twig — any unknown future
// state) renders the player panel. This permissive fallback is v11's actual
// current behaviour for the lulu theme (B02 按 v11 现状复现) and is documented
// as an intentional, theme-level difference from the default theme's
// `_play_allowed = state == 'ok'` (the default theme's deny-by-default was
// locked in by review r49-228; lulu never had that guard).
//
// The three artplayer JSON payloads (data-k-player-aaaa / data-k-sources /
// data-k-parse-config) are carried as resolved, opaque JSON on the model and
// are emitted contextually-escaped into double-quoted attributes (html/template
// entity-encodes `"`/`&`/`<`; the browser decodes them back into valid JSON,
// exactly the convention used by the manga-chapter data-lang-vars attribute).
// The SSR renderer never builds these payloads itself: they come from the
// internal page API, which is also responsible for blanking the media URLs
// (VodPublicService::blankSourceUrls) whenever the gate is not playable, so
// this slice never leaks a play URL for a restricted state on its own.
//
// Two deliberate, documented divergences from v11:
//
//  1. URL generation (url_vod / url_play / asset) is owned by the D05 url_rule
//     service in the server module, which this standalone ssr module cannot
//     import. BackHref and PlayHref therefore fall back to the v11 factory
//     default rules (/vod/{id}.html and /play/{id}/{sid}/{nid}.html); the
//     internal page API must pre-resolve them (and the placeholder/asset URLs)
//     when a site overrides url_rule.
//
//  2. The document <title> omits the trailing " - " separator when the site
//     name is empty (v11 emits `name ~ play_name ~ ' - ' ~ _doc_site` literally,
//     leaving a dangling separator). This matches the sibling lulu packages
//     (plotdetail / vod_detail).
//
// Out of scope / not wired here (progressive enhancement or sibling surface
// tasks): the artplayer bootstrap script and parse config are emitted as
// data attributes only; the related-grid lazy fetch script; the share overlay;
// the theme toggle and popup scripts; and the sibling routes vod/copyright.twig
// (copyright notice) and vod/player.twig + vod/player_pwd.twig (the standalone
// player page and its password gate), which are separate surface tasks.
package vodplay

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"strings"
)

//go:embed play.html
var playFS embed.FS

// playTmpl mirrors the future render.Render lookup: ParseFS names the template
// by the file's base name ("play.html"), the value the internal page API must
// put in page.Model.Template once the render embed glob includes
// templates/lulu/html-vod-play-twig/*.html. The FuncMap provides the lulu
// inline SVG icon renderer (widget/icon.twig), the only v11 helper play.twig
// needs that html/template does not have natively.
var playTmpl = template.Must(template.New("play.html").Funcs(template.FuncMap{
	"svgIcon": svgIcon,
}).ParseFS(playFS, "play.html"))

const (
	// defaultLang is the v11 lang.default factory value (zh-Hans first).
	defaultLang = "zh-Hans"
	// defaultAssetBase is the built-in lulu theme asset prefix: v11's asset()
	// for the built-in pack resolves to /theme/{pack}/asset.
	defaultAssetBase = "/theme/lulu/asset"
	// playerArtCSS is the v11 built-in lulu player-art stylesheet URL
	// (play.twig page_css block: asset('css/player-art.css')?v=1797695000).
	playerArtCSS = defaultAssetBase + "/css/player-art.css?v=1797695000"
	// luluPlayCSS is the v11 built-in lulu play stylesheet URL
	// (play.twig page_css block: asset('css/lulu-play.css')?v=1797694000).
	luluPlayCSS = defaultAssetBase + "/css/lulu-play.css?v=1797694000"
	// danmakuAPI is the fixed danmaku endpoint (v11 data-k-danmaku-api).
	danmakuAPI = "/api/danmaku/dplayer"
)

// Zh-Hans i18n labels used by the Go gate/title helpers (play_gate.twig). The
// page matrix currently only enables zh-Hans, so the fixed labels are faithful;
// Lang is still carried on the model for the <html lang> attribute. The
// remaining fixed labels (bar title, action buttons, trysee texts, ad badge)
// are emitted directly by play.html, except labelAdBadge which IconAd.Label
// also reproduces.
const (
	// fallbackTitle is v11 `_title = _v.name|default('视频播放')`.
	fallbackTitle = "视频播放"
	// labelAdBadge is the icon-ad badge fallback (v11 广告).
	labelAdBadge = "广告"

	gateCopyrightTitle = "版权内容"
	gatePasswordTitle  = "需要密码"
	gateUnlockTitle    = "解锁后即可观看完整内容"
	gateCopyrightHint  = "该内容已下线或受版权保护，暂不可播放。"
	gatePasswordHint   = "该内容设置了访问密码，请直接输入密码解锁。"
	gateVipOnly        = "会员专享"
	gateTryseeTitle    = "试看内容"
)

// iconBodies maps icon.twig names to their inner SVG markup. These are static,
// trusted strings (never user input); svgIcon embeds them into the fixed
// inline-SVG shell of icon.twig.
var iconBodies = map[string]string{
	"chevronL":   `<path d="m15 18-6-6 6-6"/>`,
	"crownSolid": `<path fill="currentColor" stroke="none" d="M12 2.25 8.8 7.1 3.25 5 4.9 16.5h14.2l1.65-11.5-5.55 2.1L12 2.25z"/><path fill="currentColor" stroke="none" d="M5.75 18.25h12.5v2.75H5.75v-2.75z"/>`,
	"lock":       `<rect width="16" height="11" x="4" y="11" rx="2"/><path d="M8 11V7a4 4 0 0 1 8 0v4"/>`,
	"key":        `<path d="m15.5 7.5 2.3 2.3a1 1 0 0 1 0 1.4l-.8.8a1 1 0 0 1-1.4 0L13 9.4"/><circle cx="8" cy="15" r="5"/><path d="M8 12v6"/>`,
	"tv":         `<path d="m17 2-5 5-5-5"/><rect width="20" height="15" x="2" y="7" rx="2"/>`,
	"sparkle":    `<path fill="currentColor" stroke="none" d="M12 2.5l1.2 3.6h3.8l-3 2.2 1.1 3.7L12 9.9 8.9 12l1.1-3.7-3-2.2h3.8L12 2.5z"/><path fill="currentColor" stroke="none" d="M6.2 14.2l.7 2.1H9l-1.7 1.2.6 2.1-1.7-1.2-1.7 1.2.6-2.1-1.7-1.2h2.1l.7-2.1z"/><path fill="currentColor" stroke="none" d="M17.8 14.2l.7 2.1H20.6l-1.7 1.2.6 2.1-1.7-1.2-1.7 1.2.6-2.1-1.7-1.2h2.1l.7-2.1z"/>`,
}

// svgIcon renders the lulu icon.twig inline-SVG for the named icon at the given
// size and stroke-width. Unknown names render an empty, aria-hidden SVG body,
// mirroring the v11 icon.twig fallback when an icon name is absent. crownSolid
// carries its own `stroke="none"` in the body, so the stroke-width is only
// honoured by the stroke icons (chevronL/lock/key/tv/sparkle).
func svgIcon(name string, size int, stroke string) template.HTML {
	if size <= 0 {
		size = 20
	}
	if stroke == "" {
		stroke = "1.8"
	}
	body := iconBodies[name]
	return template.HTML(fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="%s" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">%s</svg>`,
		size, size, stroke, body))
}

// Gate state constants mirroring VodPublicService's play page gate
// (docs/reference/domains/02-vod.md「播放页」 issue #805): ok / locked /
// embed / closed.
const (
	GateOK     = "ok"
	GateLocked = "locked"
	GateEmbed  = "embed"
	GateClosed = "closed"
)

// Page is the typed model for the lulu play page first screen. Every field
// that reaches the browser is escaped contextually by html/template, except
// the three artplayer JSON payloads (PlayerAAAA / SourcesJSON / PlayerConfig),
// which are already-resolved JSON emitted into attributes (see the package
// comment). The resolved SEO fields, the vod row, the current sid/nid, the
// episode list, the related cards, the icon ads, the gate and the JSON payloads
// are all produced by the internal page API before rendering (the SSR process
// never talks to business storage).
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix fallback
	// (v11 _doc_site: lulu_brand.name fallback site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11 seo_ai.title). When empty,
	// DocumentTitle falls back to "{name}{play_name} - {site}".
	Title string `json:"title,omitempty"`
	// PlayName is the SEO play_name suffix (v11 seos.play_name, e.g. "在线播放")
	// appended to the vod name in the fallback title.
	PlayName string `json:"play_name,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig _sm_des).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig _sm_key).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, pre-resolved by the
	// D05 url_rule service to /play/{id}/{sid}/{nid}).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive (optional; v11 lulu does not force
	// noindex on this page).
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`
	// Favicon is the optional <link rel="icon"> href (v11 base.twig _ficon).
	Favicon string `json:"favicon,omitempty"`

	// Vod is the film entity rendered on the play page.
	Vod Vod `json:"vod"`
	// TypeName is the resolved category display name (v11
	// type.name|default(vod.type_name)); used for the related card category
	// fallback and the data-type-name attribute.
	TypeName string `json:"type_name,omitempty"`

	// SID is the current 线路 (v11 player_aaaa.sid|default(1)).
	SID int `json:"sid,omitempty"`
	// NID is the current 集 (v11 player_aaaa.nid|default(1)).
	NID int `json:"nid,omitempty"`
	// Episodes is the current line's episode list (v11 `_cur_src.urls`,
	// already selected by the API). Each entry carries its nid, display name
	// and optional pre-resolved play href.
	Episodes []Episode `json:"episodes,omitempty"`

	// Related is the 接着看 related grid (v11 discover_related).
	Related []RelatedCard `json:"related,omitempty"`
	// Icons is the icon ad strip (v11 ad_slot_rows('icon1'), image-filtered).
	Icons []IconAd `json:"icons,omitempty"`

	// Gate is play_gate ({state, reason, code, points, trysee, player_url}).
	Gate Gate `json:"play_gate"`

	// PayEnabled controls the 去充值/升级会员 action rendering (v11
	// pay_enabled|default(true)); a nil pointer means "not configured" and
	// defaults to shown.
	PayEnabled *bool `json:"pay_enabled,omitempty"`

	// PlayerAAAA is the resolved player_aaaa JSON payload for the
	// data-k-player-aaaa attribute (v11 `player_aaaa|json_encode`).
	PlayerAAAA string `json:"player_aaaa_json,omitempty"`
	// SourcesJSON is the resolved play_sources JSON payload for the
	// data-k-sources attribute (v11 `_sources|json_encode`).
	SourcesJSON string `json:"sources_json,omitempty"`
	// PlayerConfig is the resolved player parse config JSON for the
	// data-k-parse-config attribute (v11 `player_config|json_encode`).
	PlayerConfig string `json:"player_config_json,omitempty"`

	// Error is an optional whole-page error state (role=alert) that replaces
	// the normal play shell. The shared SSR handler's own 4xx/5xx error page is
	// separate; this field is for a page the internal API resolves but cannot
	// render (for example a transient dependency failure).
	Error string `json:"error,omitempty"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Vod is the film entity rendered on the play page. Only the fields play.twig
// and play_gate.twig actually read are kept.
type Vod struct {
	// ID is the vod id (v11 vod.id); used for the back-to-detail link and the
	// episode/related link fallbacks.
	ID int64 `json:"id"`
	// Name is the vod display name (v11 _title); empty falls back to
	// "视频播放".
	Name string `json:"name,omitempty"`
	// Pic is the poster (v11 vod.pic), used for og:image / twitter:image.
	Pic string `json:"pic,omitempty"`
	// PicThumb is the thumbnail fallback (v11 vod.pic_thumb).
	PicThumb string `json:"pic_thumb,omitempty"`
	// TypeID is the vod type id (v11 vod.type_id), carried for the related
	// data-type-id attribute and contract completeness.
	TypeID int64 `json:"type_id,omitempty"`
	// TypeName is the vod's own category name (v11 vod.type_name), the
	// fallback source for Page.TypeName.
	TypeName string `json:"type_name,omitempty"`
	// Trysee is vod.try_see (试看分钟数) used by the ok-state member hint.
	Trysee int `json:"try_see,omitempty"`
	// PlayPoints is vod.purchase.play.points (按集/整片计价点数), the primary
	// gate-price fallback.
	PlayPoints int `json:"play_points,omitempty"`
	// PurchasePoints is vod.purchase.points, the secondary gate-price fallback.
	PurchasePoints int `json:"purchase_points,omitempty"`
}

// Episode is one play episode of the current line (v11 `_cur_src.urls[]`
// item {nid, name}). The media URL stays inside SourcesJSON (player-only data);
// only the nid, name and pre-resolved page href are rendered first-screen.
type Episode struct {
	NID  int    `json:"nid"`
	Name string `json:"name,omitempty"`
	// Href is the API-resolved 播放页 link (v11 url_play(id, sid, nid)); empty
	// falls back to the factory-default rule (see PlayHref).
	Href string `json:"href,omitempty"`
}

// RelatedCard is one card of the 接着看 grid (v11 discover_related item).
type RelatedCard struct {
	ID int64 `json:"id,omitempty"`
	// Name is the card title (v11 r.name).
	Name string `json:"name,omitempty"`
	// Href is the pre-resolved play link (v11 r.href); empty falls back to
	// url_play(id, 1, 1) when ID is positive, otherwise "#".
	Href string `json:"href,omitempty"`
	// Pic / PicThumb are the cover image (v11 r.pic|default(r.pic_thumb)).
	Pic      string `json:"pic,omitempty"`
	PicThumb string `json:"pic_thumb,omitempty"`
	// TypeName is the card's own category name (v11 r.type_name); empty falls
	// back to Page.TypeName.
	TypeName string `json:"type_name,omitempty"`
}

// IconAd is one icon-ad card (v11 _play_icon_ads.twig row).
type IconAd struct {
	// URL is the ad target (v11 ad.url); empty renders "#" without target.
	URL string `json:"url,omitempty"`
	// Text is the raw ad label source (v11 ad.text|default(ad.note)); Label
	// reproduces the v11 推广位/横幅 filtering.
	Text string `json:"text,omitempty"`
	// Image is the already img_url-resolved ad image (v11 ad.image|img_url).
	Image string `json:"image,omitempty"`
}

// Gate is play_gate ({state, reason, code, points, trysee, player_url}),
// mirroring VodPublicService's play page gate (issue #805).
type Gate struct {
	// State is ok / locked / embed / closed; empty renders as ok.
	State string `json:"state"`
	// Reason refines the state (group/points/mpt/copyright/detail_password/
	// play_password/trysee).
	Reason string `json:"reason,omitempty"`
	// Code mirrors v10 (会员组 3001 no_popedom、积分 3003、密码 1001).
	Code int `json:"code,omitempty"`
	// Points is the unlock price for the `points` reason / `locked` state.
	Points int `json:"points,omitempty"`
	// Trysee is the试看分钟数 for the `trysee` reason.
	Trysee int `json:"trysee,omitempty"`
	// PlayerURL is the standalone-player link for the `embed`+`copyright`
	// state (前往播放器).
	PlayerURL string `json:"player_url,omitempty"`
}

// StateOr returns the gate state, defaulting to ok (v11 gate.state|default('ok')).
func (g Gate) StateOr() string {
	if g.State == "" {
		return GateOK
	}
	return g.State
}

// HasError reports whether the whole-page error state should render instead of
// the normal play shell.
func (p Page) HasError() bool { return p.Error != "" }

// PlayerAAAAOr returns the data-k-player-aaaa payload, defaulting to "{}"
// (v11 `player_aaaa|default({})|json_encode`).
func (p Page) PlayerAAAAOr() string {
	if p.PlayerAAAA == "" {
		return "{}"
	}
	return p.PlayerAAAA
}

// SourcesJSONOr returns the data-k-sources payload, defaulting to "[]"
// (v11 `_sources|default([])|json_encode`).
func (p Page) SourcesJSONOr() string {
	if p.SourcesJSON == "" {
		return "[]"
	}
	return p.SourcesJSON
}

// PlayerConfigOr returns the data-k-parse-config payload, defaulting to "{}"
// (v11 `player_config|default({})|json_encode`).
func (p Page) PlayerConfigOr() string {
	if p.PlayerConfig == "" {
		return "{}"
	}
	return p.PlayerConfig
}

// SIDOr returns the current 线路, defaulting to 1 (v11 player_aaaa.sid|default(1)).
func (p Page) SIDOr() int {
	if p.SID > 0 {
		return p.SID
	}
	return 1
}

// NIDOr returns the current 集, defaulting to 1 (v11 player_aaaa.nid|default(1)).
func (p Page) NIDOr() int {
	if p.NID > 0 {
		return p.NID
	}
	return 1
}

// DocumentTitle returns the document <title> (v11 title block): the explicit
// Title (seo_ai.title) when set, otherwise "{name}{play_name} - {site}" with
// the site suffix omitted when SiteName is empty (see the package comment for
// this deliberate divergence).
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	name := p.Vod.Name
	if name == "" {
		name = fallbackTitle
	}
	head := name + p.PlayName
	if p.SiteName != "" {
		return head + " - " + p.SiteName
	}
	return head
}

// DisplayTitle returns the h1 title (v11 _title), defaulting to "视频播放".
func (p Page) DisplayTitle() string {
	if p.Vod.Name != "" {
		return p.Vod.Name
	}
	return fallbackTitle
}

// LangOr returns the html lang attribute, defaulting to "zh-Hans".
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// PlayerArtCSS returns the player-art.css asset URL (v11 play.twig page_css).
func (Page) PlayerArtCSS() string { return playerArtCSS }

// LuluPlayCSS returns the lulu-play.css asset URL (v11 play.twig page_css).
func (Page) LuluPlayCSS() string { return luluPlayCSS }

// DanmakuAPI returns the fixed danmaku endpoint (v11 data-k-danmaku-api).
func (Page) DanmakuAPI() string { return danmakuAPI }

// BackHref returns the back-to-detail link target (v11 `url_vod(id)` fallback
// "/"): the factory-default /vod/{id}.html when the vod id is positive, else
// "/". The internal page API must pre-resolve this when a site overrides
// url_rule (see the package comment).
func (p Page) BackHref() string {
	if p.Vod.ID > 0 {
		return "/vod/" + strconv.FormatInt(p.Vod.ID, 10) + ".html"
	}
	return "/"
}

// PlayHref returns the episode page link (v11 url_play(id, sid, nid)): the
// pre-resolved Episode.Href when set, else the factory-default rule
// /play/{id}/{sid}/{nid}.html.
func (p Page) PlayHref(e Episode) string {
	if e.Href != "" {
		return e.Href
	}
	return "/play/" + strconv.FormatInt(p.Vod.ID, 10) + "/" +
		strconv.Itoa(p.SIDOr()) + "/" + strconv.Itoa(e.NID) + ".html"
}

// EpisodeName returns the episode link text (v11 `ep.name|default('第{nid}集')`).
func (e Episode) EpisodeName() string {
	if e.Name != "" {
		return e.Name
	}
	return "第" + strconv.Itoa(e.NID) + "集"
}

// HasEpisodes reports whether the episode nav renders (v11 `_eps|length > 1`).
func (p Page) HasEpisodes() bool { return len(p.Episodes) > 1 }

// IsPayEnabled reports whether the 去充值/升级会员 actions render. A nil
// PayEnabled means "not configured" and defaults to true (v11 pay_enabled
// default true).
func (p Page) IsPayEnabled() bool {
	return p.PayEnabled == nil || *p.PayEnabled
}

// ShowGate reproduces v11 play.twig `_show_gate`: true for locked/closed and
// for embed with a reason other than trysee. Every other state (ok, embed+
// trysee, and any unknown future state) renders the player panel — v11's
// actual permissive behaviour for the lulu theme (see the package comment).
func (p Page) ShowGate() bool {
	s, r := p.Gate.StateOr(), p.Gate.Reason
	if s == GateLocked || s == GateClosed {
		return true
	}
	return s == GateEmbed && r != "trysee"
}

// TryseeMin returns the试看分钟数 for the player trysee overlay (v11
// `_try_min`): the gate trysee minutes when the state is embed+trysee, else 0.
func (p Page) TryseeMin() int {
	if p.Gate.StateOr() == GateEmbed && p.Gate.Reason == "trysee" {
		return p.Gate.Trysee
	}
	return 0
}

// ShowMemberTryseeHint reports the ok-state member notice (v11
// `_gate_state == 'ok' and _v.try_see > 0`).
func (p Page) ShowMemberTryseeHint() bool {
	return p.Gate.StateOr() == GateOK && p.Vod.Trysee > 0
}

// GatePoints returns the effective unlock price (v11 play_gate.twig
// `_pts = gate.points ?: purchase_points`): the gate price when positive, else
// the vod purchase.play.points, else the vod purchase.points.
func (p Page) GatePoints() int {
	if p.Gate.Points > 0 {
		return p.Gate.Points
	}
	if p.Vod.PlayPoints > 0 {
		return p.Vod.PlayPoints
	}
	return p.Vod.PurchasePoints
}

// GateIsPoints reproduces v11 play_gate.twig `_is_points` (reason == 'points'
// or a locked state with a positive price).
func (p Page) GateIsPoints() bool {
	return p.Gate.Reason == "points" ||
		(p.Gate.StateOr() == GateLocked && p.GatePoints() > 0)
}

// GateIsPassword reports the password-form branch (v11
// `_gate_state == 'embed' and _gate_reason in [detail_password, play_password]`).
func (p Page) GateIsPassword() bool {
	return p.Gate.StateOr() == GateEmbed &&
		(p.Gate.Reason == "detail_password" || p.Gate.Reason == "play_password")
}

// GateHasPlayerLink reports the 前往播放器 link (v11 embed+copyright with a
// non-empty player_url).
func (p Page) GateHasPlayerLink() bool {
	return p.Gate.StateOr() == GateEmbed &&
		p.Gate.Reason == "copyright" && p.Gate.PlayerURL != ""
}

// GateIcon returns the gate icon name (v11 play_gate.twig icon selection).
func (p Page) GateIcon() string {
	s, r := p.Gate.StateOr(), p.Gate.Reason
	switch {
	case s == GateEmbed && r == "copyright":
		return "tv"
	case s == GateEmbed && (r == "detail_password" || r == "play_password"):
		return "key"
	case s == GateClosed:
		return "tv"
	case p.GateIsPoints():
		return "sparkle"
	case s == GateLocked:
		return "crownSolid"
	default:
		return "lock"
	}
}

// GateIconTone returns the gate icon tone (v11 play_gate.twig _icon_tone).
func (p Page) GateIconTone() string {
	s, r := p.Gate.StateOr(), p.Gate.Reason
	switch {
	case s == GateEmbed && r == "copyright":
		return "notice"
	case s == GateEmbed && (r == "detail_password" || r == "play_password"):
		return "secure"
	case s == GateClosed:
		return "notice"
	case p.GateIsPoints():
		return "points"
	case s == GateLocked:
		return "vip"
	default:
		return "secure"
	}
}

// GateIconSize returns the gate icon size (v11 `_icon == 'crownSolid' ? 26 : 28`).
func (p Page) GateIconSize() int {
	if p.GateIcon() == "crownSolid" {
		return 26
	}
	return 28
}

// GateIconStroke returns the gate icon stroke-width (v11 crownSolid → "0",
// else "1.8").
func (p Page) GateIconStroke() string {
	if p.GateIcon() == "crownSolid" {
		return "0"
	}
	return "1.8"
}

// GateTitle returns the gate title (v11 play_gate.twig title branch).
func (p Page) GateTitle() string {
	s, r := p.Gate.StateOr(), p.Gate.Reason
	switch {
	case s == GateClosed || (s == GateEmbed && r == "copyright"):
		return gateCopyrightTitle
	case s == GateEmbed && r == "trysee":
		return gateTryseeTitle
	case s == GateEmbed:
		return gatePasswordTitle
	default:
		return gateUnlockTitle
	}
}

// GateHint returns the gate hint (v11 play_gate.twig hint branch).
func (p Page) GateHint() string {
	s, r := p.Gate.StateOr(), p.Gate.Reason
	switch {
	case s == GateClosed || (s == GateEmbed && r == "copyright"):
		return gateCopyrightHint
	case s == GateEmbed && r == "trysee":
		return fmt.Sprintf("试看 %d 分钟，到时暂停。", p.Gate.Trysee)
	case s == GateEmbed:
		return gatePasswordHint
	case p.GateIsPoints():
		return fmt.Sprintf("单次购买需 %d 积分", p.GatePoints())
	default:
		return gateVipOnly
	}
}

// TryseeHint returns the trysee-live hint (v11 `gate_trysee_hint` with {n}
// replaced by the trysee minutes).
func (p Page) TryseeHint() string {
	return fmt.Sprintf("试看 %d 分钟，到时暂停。", p.TryseeMin())
}

// Poster returns the vod poster URL for the social meta: pic, else pic_thumb
// (v11 seo_meta.twig reads pic).
func (v Vod) Poster() string {
	if v.Pic != "" {
		return v.Pic
	}
	return v.PicThumb
}

// Link returns the related card link (v11 `r.href|default(url_play(_rid, 1, 1))`):
// a resolved Href wins, otherwise an id links to the factory-default
// /play/{id}/1/1.html, otherwise "#".
func (r RelatedCard) Link() string {
	if r.Href != "" {
		return r.Href
	}
	if r.ID > 0 {
		return "/play/" + strconv.FormatInt(r.ID, 10) + "/1/1.html"
	}
	return "#"
}

// Poster returns the related card image: pic, else pic_thumb, else "" (the
// template then renders the placeholder).
func (r RelatedCard) Poster() string {
	if r.Pic != "" {
		return r.Pic
	}
	return r.PicThumb
}

// Category returns the related card category (v11 r.type_name, falling back to
// the page type name when empty).
func (p Page) Category(r RelatedCard) string {
	if r.TypeName != "" {
		return r.TypeName
	}
	return p.TypeName
}

// PlaceholderPoster returns the index-dependent placeholder poster (v11
// `asset('images/placeholder/poster-' ~ (i%8+1) ~ '.svg')`), i 0-based.
func (Page) PlaceholderPoster(i int) string {
	n := (i % 8) + 1
	return defaultAssetBase + "/images/placeholder/poster-" + strconv.Itoa(n) + ".svg"
}

// Href returns the icon-ad link (v11 renders "#" when the URL is empty).
func (a IconAd) Href() string {
	if a.URL != "" {
		return a.URL
	}
	return "#"
}

// External reports whether the icon-ad link opens in a new tab (v11 target/
// rel only when the href is non-empty).
func (a IconAd) External() bool { return a.URL != "" }

// Label returns the icon-ad label (v11 `_label`): the raw text when non-empty
// and free of the 推广位/横幅 sentinels, else "广告".
func (a IconAd) Label() string {
	raw := a.Text
	if raw != "" && !strings.Contains(raw, "推广位") && !strings.Contains(raw, "横幅") {
		return raw
	}
	return labelAdBadge
}

// VisibleIcons returns only the icon-ad rows that carry a non-empty image
// (v11 _icon_ads image filter).
func (p Page) VisibleIcons() []IconAd {
	if len(p.Icons) == 0 {
		return nil
	}
	out := make([]IconAd, 0, len(p.Icons))
	for _, a := range p.Icons {
		if a.Image != "" {
			out = append(out, a)
		}
	}
	return out
}

// Render executes the lulu theme play template into w. The language default is
// applied to a local copy so the embedded template can read it directly.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	return playTmpl.Execute(w, p)
}
