// Package userplays renders the lulu (噜噜视频) theme member-center 播放历史
// (watch/play history) page — v11 GET /user/plays → UserRecords::plays(),
// theme/lulu/html/user/plays.twig — as a server-side, JavaScript-free first
// screen.
//
// This package is a self-contained feature slice: it owns the typed plays-page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/lulu/*), so the internal page API must render through this package
// directly — that wiring is pending integration (待联调). It does not touch any
// public template, registry, route, menu or shared model, and it reuses no
// shared page model because the plays rows carry more than page.Item.
//
// Faithful to v11 (theme/lulu/html/user/plays.twig, driven by
// app/web/controller/UserRecords.php::plays() with type=4 / PLAY and
// UserRecordMemberTwigService::mergeListTwigVars()): the page extends
// lulu/html/layout/base.twig with hide_tabbar=true / show_topnav=false /
// hide_site_ads=true / hide_site_footer=true, so the first screen is a compact
// member shell — the mine-shell-header compact bar (back-to-/user/index button,
// 观看记录 title, theme-toggle button), the HISTORY page header, and either the
// 继续观看 list (one <a> per merged record: clock icon + title + continue
// "继续观看" action) or the 暂无观看记录 empty state. The document title is
// "{member_plays} - {site}" (v11 block title, member_plays zh-Hans = 播放历史),
// and the page_css block emits the lulu-mine.css stylesheet. The theme toggle
// (data-k-theme-toggle) and the clear button (data-k-hist-clear="4") are
// progressive enhancement driven by JavaScript and are present only as the
// server-rendered markup they are in v11 — they are not functional here.
//
// Escaping contract (v11 plays.twig):
//
//   - `_d.link|default('#')` is the continue-watching URL. It is rendered in an
//     href attribute and therefore contextually URL-escaped by html/template
//     (unsafe schemes such as javascript: are neutralized to #ZgotmplZ),
//     matching v11's auto-escape. When empty it falls back to "#" exactly like
//     v11's |default filter (Twig default treats empty string as empty).
//   - `_d.name|default(T.t('hist_unknown', lang))` is plain text and is escaped
//     contextually by html/template; empty falls back to 未知影片 (hist_unknown
//     zh-Hans).
//   - `_ts|date('Y-m-d H:i')` renders row.ulog_time as a server-timezone
//     timestamp. v11's default timezone is Asia/Shanghai (config/app.php
//     default_timezone), which is fixed UTC+8 with no DST, so this package
//     formats with time.FixedZone("Asia/Shanghai", 8*3600) — deterministic and
//     free of the tzdata dependency. ulog_time <= 0 renders "—".
//
// Member-page structural guarantees, mirroring v11 exactly (08-member.md E +
// G08, app/web/controller/MemberPageController.php:39):
//
//  1. Member-center pages never emit <link rel="canonical"> and never enter the
//     url_rule engine, so this model has no Canonical field and no template
//     renders one — a canonical URL is structurally impossible.
//  2. Member-center pages never enter the page cache (MemberPageController and
//     its subclasses never call PageCacheGate), so render is stateless here.
//
// Out of scope / not wired here (待联调，未改动公共文件，需整合人串行接线):
//
//  1. Page guard: /user/plays is guest-reachable (issue #1300, v10
//     guestAllowedGetActions contains plays) and lulu has no guest-specific
//     branch in plays.twig — a guest simply renders the empty state because
//     UserRecords::plays() returns without a list. This slice renders whatever
//     List the internal page API supplies; the integrator maps the guest case
//     to an empty List.
//  2. The record list itself is produced by UserRecordService::listPlayMerged
//     (issue #1640 按片合并) and UserRecordMemberTwigService::buildUlogList
//     (row.data.link/name from the resolved vod/art/topic/manga + episodeLink,
//     row.ulog_time from created_at). This slice only re-declares the render
//     half (Data.Link/Name, UlogTime); the integrator maps the page API payload
//     straight into Page.List.
//  3. The theme toggle and 清空 (clear type=4 history) are JavaScript
//     progressive enhancement; the integrator wires them to the theme script
//     and the /api/user/records DELETE endpoint.
//  4. render.Render's embed glob does not recurse into templates/lulu/*.html;
//     this package's template is not in the shared trusted set, so the internal
//     page API must call Render directly (same as the sibling lulu user/artread/
//     mangachapter slices).
package userplays

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"time"
)

//go:embed plays.html
var playsFS embed.FS

// playsTmpl parses the embedded template. ParseFS names it by its base name
// ("plays.html"), the value the internal page API must dispatch to once the
// shared renderer learns to route per theme/page. The FuncMap provides the
// helpers v11 plays.twig needs that html/template does not have natively: the
// lulu inline SVG icon renderer (widget/icon.twig) for the compact-bar back and
// theme-toggle buttons.
var playsTmpl = template.Must(template.New("plays.html").Funcs(template.FuncMap{
	"svgIcon": svgIcon,
}).ParseFS(playsFS, "plays.html"))

// defaultAssetBase is the built-in lulu theme asset prefix: v11's asset() for
// the built-in pack resolves to /theme/{pack}/asset.
const defaultAssetBase = "/theme/lulu/asset"

// mineCSS is the v11 built-in lulu member-center stylesheet URL (plays.twig
// page_css block: asset('css/lulu-mine.css')?v=1794762903).
const mineCSS = defaultAssetBase + "/css/lulu-mine.css?v=1794762903"

// Default zh-Hans labels used by plays.twig. The document title uses the
// member_plays i18n key (播放历史), while the compact-bar heading and the page
// <h1> hardcode 观看记录 — a faithful reproduction of the v11 template's mixed
// copy (title block uses T.t('member_plays', lang), the fragment hardcodes
// 观看记录).
const (
	defaultLang   = "zh-Hans"
	defaultTitle  = "播放历史" // v11 member_plays (zh-Hans)
	headingLabel  = "观看记录" // v11 hardcoded compact title + <h1>
	histClear     = "清空"   // v11 hist_clear (zh-Hans)
	histUnknown   = "未知影片" // v11 hist_unknown (zh-Hans)
	emptyTitle    = "暂无观看记录"
	emptyDesc     = "播放视频后，记录会自动同步到当前账号。"
	continueLabel = "继续观看"
)

// iconBodies maps icon.twig names to their inner SVG path markup for the two
// icons plays.twig includes. These are static, trusted strings (never user
// input); svgIcon embeds them into the fixed inline-SVG shell of icon.twig.
var iconBodies = map[string]string{
	"chevronL": `<path d="m15 18-6-6 6-6"/>`,
	"moon":     `<path fill="currentColor" stroke="none" fill-rule="evenodd" d="M9.528 1.718a.75.75 0 0 1 .162.819A8.97 8.97 0 0 0 9 6a9 9 0 0 0 9 9 8.97 8.97 0 0 0 3.463-.69.75.75 0 0 1 .981.98 10.503 10.503 0 0 1-9.694 6.46c-5.799 0-10.5-4.7-10.5-10.5 0-4.368 2.667-8.112 6.46-9.694a.75.75 0 0 1 .818.162Z" clip-rule="evenodd"/>`,
}

// svgIcon renders the lulu icon.twig inline-SVG for the named icon at the given
// size. Unknown names render an empty, aria-hidden SVG body, mirroring the v11
// icon.twig fallback when an icon name is absent.
func svgIcon(name string, size int) template.HTML {
	if size <= 0 {
		size = 20
	}
	body := iconBodies[name]
	return template.HTML(fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">%s</svg>`,
		size, size, body))
}

// Page is the typed model for the lulu theme play-history first screen. It has
// no Canonical/Robots/alternates fields: member pages are outside url_rule and
// must never emit page.canonical (08-member.md E + G08). Every field that
// reaches the browser is escaped contextually by html/template.
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11
	// lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>. When empty, DocTitle falls back
	// to "{member_plays} - {SiteName}" (v11 block title).
	Title string `json:"title,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// List is the viewing history (v11 _list = list|default([])). Empty renders
	// the 暂无观看记录 empty state. The internal page API maps the merged
	// play-history payload (UserRecordService::listPlayMerged →
	// UserRecordMemberTwigService::buildUlogList) into these rows; a guest
	// (issue #1300) maps to an empty List.
	List []Row `json:"list,omitempty"`
}

// Row is one entry of the play history list (v11 _list item). Only the fields
// plays.twig actually reads are modelled: row.data (link/name) and
// row.ulog_time. The richer v11 row (ulog_id/ulog_mid/ulog_sid/ulog_nid/
// ulog_point/ulog_duration/ulog_watch_progress/episode/ulog_group_ids) is not
// rendered by this template and is left to the integrator.
type Row struct {
	// Data is the resolved content entry (v11 row.data).
	Data Data `json:"data,omitempty"`
	// UlogTime is the record timestamp in unix seconds (v11 row.ulog_time,
	// strtotime(created_at)); <= 0 renders "—".
	UlogTime int64 `json:"ulog_time,omitempty"`
}

// Data is the resolved content entry of a play-history row (v11 row.data,
// produced by UserRecordMemberTwigService::vodData/artData/topicData/mangaData).
type Data struct {
	// Link is the continue-watching URL (v11 row.data.link); empty falls back to
	// "#" like v11 `_d.link|default('#')`.
	Link string `json:"link,omitempty"`
	// Name is the title (v11 row.data.name); empty falls back to 未知影片 like
	// v11 `_d.name|default(T.t('hist_unknown', lang))`.
	Name string `json:"name,omitempty"`
}

// LangAttr returns the html lang attribute value, defaulting to zh-Hans.
func (p Page) LangAttr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// DocTitle builds the document <title> (v11 `_title ~ ' - ' ~ _doc_site`, with
// _title = T.t('member_plays', lang)). An explicit Title wins; otherwise
// "播放历史" is joined with SiteName when present.
func (p Page) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	if p.SiteName != "" {
		return defaultTitle + " - " + p.SiteName
	}
	return defaultTitle
}

// MineCSS returns the page_css stylesheet URL (v11 plays.twig page_css block).
func (Page) MineCSS() string { return mineCSS }

// HasList reports whether the history list (rather than the empty state)
// renders (v11 `_list|length`).
func (p Page) HasList() bool { return len(p.List) > 0 }

// Href returns the continue-watching URL, falling back to "#" (v11
// `_d.link|default('#')`).
func (r Row) Href() string {
	if r.Data.Link != "" {
		return r.Data.Link
	}
	return "#"
}

// Name returns the title, falling back to 未知影片 (v11
// `_d.name|default(T.t('hist_unknown', lang))`).
func (r Row) Name() string {
	if r.Data.Name != "" {
		return r.Data.Name
	}
	return histUnknown
}

// TimeLabel renders the record timestamp as v11 `_ts|date('Y-m-d H:i')` in the
// Asia/Shanghai (UTC+8) server timezone, or "—" when UlogTime <= 0 (v11
// `_ts > 0 ? _ts|date : '—'`).
func (r Row) TimeLabel() string {
	if r.UlogTime <= 0 {
		return "—"
	}
	return time.Unix(r.UlogTime, 0).In(shanghai).Format("2006-01-02 15:04")
}

// shanghai is the fixed v11 server timezone (config/app.php default_timezone =
// 'Asia/Shanghai'). It is UTC+8 with no DST, so a fixed zone reproduces PHP's
// date() exactly without requiring tzdata on the host.
var shanghai = time.FixedZone("Asia/Shanghai", 8*3600)

// Render executes the lulu theme play-history template into w.
func Render(w io.Writer, p Page) error {
	return playsTmpl.Execute(w, p)
}
