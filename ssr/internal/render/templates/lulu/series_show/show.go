// Package series_show renders the lulu (噜噜视频) theme 剧集详情 (series detail)
// page (`GET /series/:id`, v11 `Series::show`,
// lulu/html/series/show.twig) as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. Like the
// sibling lulu surface packages (html-manga-chapter-twig, art_detail), it is
// not yet wired into the shared render package (render.Render drives the
// minimal page.Model against templates/*.html and its embed glob does not
// recurse into templates/lulu/*), so the internal page API must render this
// page through this package directly — that wiring is pending integration
// (待联调). It does not touch any public template, registry, route, menu or
// shared model.
//
// Faithful to v11 theme/lulu/html/series/show.twig and its component
// (_icon_ads.twig, widget/icon.twig): the compact section header (back to the
// series list, the "剧集详情" title, search + share actions), the armed video
// player shell (poster or empty poster, play hint, and — when the current
// episode resolves a playable URL — the artplayer mount carrying the
// `player_aaaa` / `player_config` / `play_sources` JSON islands), the
// server-rendered icon ads slot and the series detail section (back link,
// title, "已更新 x / y 集" + 已完结 badge, the 剧情介绍 intro, prev/next
// controls, the current episode title and the full 选集 episode grid with its
// "暂无选集" empty state) are all produced without JavaScript. The three
// inline <script> blocks in v11 (poster tap-to-play, same-page episode
// replace, back-to-list replace) are progressive enhancement and are
// intentionally absent here: every episode and prev/next control is a real
// `<a href="/series/:id?ep=n">` link, so the first screen stays navigable
// without JS.
//
// v11 归属（05-ssr.md 页面矩阵）: lulu 剧集型影片把 `/play/:id/:sid/:nid`
// 落到 `/series/:id?ep=`（Play::luluSeriesPlayRedirect），详情页由插件
// `plugin/lulutheme/controller/Series.php::show()` 渲染
// `series/show`。`series_*` 变量由该控制器组装：`series_title`（vod.name）、
// `series_blurb`（vod.blurb 回落 vod.content）、`series_updated`（集数）、
// `series_total_ep`（vod.total 回落集数）、`series_is_end`（vod.is_end）、
// `series_episodes`（[{nid,name,title,href,url}]）、`series_current`/`prev`/
// `next`、`series_nid`/`sid`、`player_aaaa`（buildPlayerAaaa，其 `url` 决定
// `_has_play`）、`player_config`（LegacyPlayList::macPlayerConfig）、
// `play_sources`（vod.play_sources）与 `lulu_series_ads.icons`。
//
// Two deliberate, documented divergences from v11:
//
//  1. v11 renders the poster through `img_url` and resolves the stylesheets
//     through `asset()` — both are owned by the D05/06 server-side services
//     this standalone ssr module cannot import. The render slice therefore
//     accepts the provider-resolved poster URL (Vod.Pic fallback Vod.PicThumb)
//     and does not emit the `<link rel="stylesheet">` blocks; it never invents
//     an image URL or asset path.
//
//  2. The `player_aaaa` / `player_config` / `play_sources` JSON islands are
//     marshalled with encoding/json's default HTML escaping (`< > &` become
//     `\u003c`/`\u003e`/`\u0026`) and then escaped as attribute values by
//     html/template, so no string value can break out of the single-quoted
//     data attributes.
//
// social_meta in v11 only emits Open Graph / Twitter / JSON-LD for the
// vod/art/topic/actor kinds (app/common/util/SocialMeta.php KINDS); `series`
// is not one of them, so this page renders no social cards or JSON-LD, only
// the document title, description/keywords/canonical/robots meta and the
// hreflang-free canonical — reproduced here exactly (B02 按 v11 现状复现).
//
// URL shapes follow v11's hardcoded `/series/:id?ep={nid}` scheme: the raw id
// and episode numbers are carried on the model and the renderer reproduces the
// hrefs verbatim; the provider is responsible for any url_rule normalization.
package series_show

import (
	"embed"
	"encoding/json"
	"html/template"
	"io"
	"strconv"
	"strings"
)

//go:embed show.html
var showFS embed.FS

// showTmpl parses the embedded template. ParseFS names it by the file's base
// name ("show.html"), the name the shared renderer must dispatch to once the
// embed glob includes templates/lulu/html-series-show-twig/*.
var showTmpl = template.Must(template.ParseFS(showFS, "show.html"))

// Defaults mirroring the v11 zh-Hans i18n labels and the factory url_rule
// shapes. The page matrix currently only enables zh-Hans, so the fixed labels
// are faithful; a Lang field is still carried for the <html lang> attribute.
const (
	// DefaultLang is the v11 lang.default factory value (zh-Hans first).
	DefaultLang = "zh-Hans"
	// defaultPageTitle is the fallback heading/title ("剧集详情") v11 uses when
	// series_title is empty (series/show.twig `series_title|default('剧集详情')`).
	defaultPageTitle = "剧集详情"
	// missingHeading is the v11 "剧集不存在或已下架" heading for the missing
	// state (series_missing).
	missingHeading = "剧集不存在或已下架"
	// backHref is the series-list link the compact back button and the
	// "返回剧集列表" link share (v11 hardcodes "/series").
	backHref = "/series"
	// danmakuAPI is the v11 artplayer danmaku endpoint
	// (`data-k-danmaku-api="/api/danmaku/dplayer"`).
	danmakuAPI = "/api/danmaku/dplayer"
	// noJSFallback is the v11 <noscript> player fallback text.
	noJSFallback = "播放器需要启用 JavaScript。"
	// emptyEpisodes is the v11 选集 empty-state text.
	emptyEpisodes = "暂无选集"
	// adLabelFallback is the v11 _icon_ads.twig aria-label fallback "广告".
	adLabelFallback = "广告"
)

// ShowPage is the typed model for the lulu theme 剧集详情 first screen. Every
// field that reaches the browser is escaped contextually by html/template; the
// three player JSON islands are marshalled with encoding/json's default HTML
// escaping so no string value can break out of the single-quoted data
// attributes.
type ShowPage struct {
	// SiteName is the brand/site name used as the <title> suffix
	// (v11: lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the document <title> (v11 seo_ai.title). When empty, DocTitle
	// composes "{series_title}[_play_name|_detail_name] - {site}".
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig _sm_des).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig _sm_key).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, /series/{id}).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// PlayName is the SEO title suffix when the player is armed (v11
	// theme('seos').play_name, appended without a separator).
	PlayName string `json:"play_name,omitempty"`
	// DetailName is the SEO title suffix when there is no playable URL (v11
	// theme('seos').detail_name, appended as "_detail_name").
	DetailName string `json:"detail_name,omitempty"`

	// SeriesID is the vod id (v11 series_id, used for the episode hrefs).
	SeriesID int64 `json:"series_id,omitempty"`
	// SeriesTitle is the series display name (v11 series_title = vod.name).
	SeriesTitle string `json:"series_title,omitempty"`
	// SeriesBlurb is the resolved 剧情介绍 (v11 series_blurb = vod.blurb
	// fallback vod.content, already stripped of tags by the provider).
	SeriesBlurb string `json:"series_blurb,omitempty"`
	// SeriesUpdated is the episode count (v11 series_updated).
	SeriesUpdated int `json:"series_updated,omitempty"`
	// SeriesTotalEp is the total episode count (v11 series_total_ep, vod.total
	// fallback episode count).
	SeriesTotalEp int `json:"series_total_ep,omitempty"`
	// SeriesIsEnd reports whether the series has finished (v11 series_is_end,
	// vod.is_end === 1).
	SeriesIsEnd bool `json:"series_is_end,omitempty"`
	// SeriesNID is the current episode number (v11 series_nid).
	SeriesNID int `json:"series_nid,omitempty"`
	// SeriesSID is the current 来源 id (v11 series_sid).
	SeriesSID int `json:"series_sid,omitempty"`
	// SeriesMissing reports the "剧集不存在或已下架" state (v11 series_missing,
	// set by Series::renderMissing).
	SeriesMissing bool `json:"series_missing,omitempty"`

	// Vod carries the vod poster fields (v11 vod; the template only reads
	// pic/pic_thumb). Name is carried for wire parity. Always present in the
	// wire shape, like the sibling vod_detail/art_detail entities.
	Vod Vod `json:"vod"`

	// Episodes is the 选集 grid (v11 series_episodes).
	Episodes []Episode `json:"series_episodes,omitempty"`
	// Current is the current episode (v11 series_current); nil renders no
	// episode-title line.
	Current *Episode `json:"series_current,omitempty"`
	// Prev is the previous episode (v11 series_prev); nil renders the disabled
	// 上一集 button.
	Prev *Episode `json:"series_prev,omitempty"`
	// Next is the next episode (v11 series_next); nil renders the disabled
	// 下一集 button.
	Next *Episode `json:"series_next,omitempty"`

	// PlaySources is the vod play source list (v11 play_sources), embedded as
	// the data-k-sources JSON island when the player is armed.
	PlaySources []PlaySource `json:"play_sources,omitempty"`
	// PlayerAaaa is the player payload (v11 player_aaaa); its URL decides
	// whether the artplayer mount renders.
	PlayerAaaa PlayerAaaa `json:"player_aaaa"`
	// PlayerConfig is the legacy player config (v11 player_config =
	// LegacyPlayList::macPlayerConfig), embedded as data-k-parse-config.
	PlayerConfig map[string]any `json:"player_config,omitempty"`

	// IconAds is the server-rendered 剧集 icon ads slot (v11
	// lulu_series_ads.icons). Rows without both an image and a link are
	// filtered out at render time, mirroring _icon_ads.twig.
	IconAds []AdItem `json:"icon_ads,omitempty"`
}

// Vod carries the vod poster fields the series show template reads. Name/ID are
// carried for provider-side wire parity.
type Vod struct {
	ID       int64  `json:"id,omitempty"`
	Name     string `json:"name,omitempty"`
	Pic      string `json:"pic,omitempty"`
	PicThumb string `json:"pic_thumb,omitempty"`
}

// Episode is one entry in the 选集 grid (v11 series_episodes entry).
type Episode struct {
	// NID is the episode number (v11 nid).
	NID int `json:"nid"`
	// Name is the episode name (v11 name).
	Name string `json:"name,omitempty"`
	// Title is the display title (v11 title, fallback name).
	Title string `json:"title,omitempty"`
	// Href is the episode link (v11 href, /series/{id}?ep={nid}).
	Href string `json:"href,omitempty"`
	// URL is the raw play URL (v11 url), carried for the player payload.
	URL string `json:"url,omitempty"`
}

// PlaySource is one vod play source (v11 play_sources entry).
type PlaySource struct {
	SID    int         `json:"sid,omitempty"`
	Flag   string      `json:"flag,omitempty"`
	Server string      `json:"server,omitempty"`
	Note   string      `json:"note,omitempty"`
	URLs   []SourceURL `json:"urls,omitempty"`
}

// SourceURL is one episode URL within a play source.
type SourceURL struct {
	NID  int    `json:"nid,omitempty"`
	Name string `json:"name,omitempty"`
	URL  string `json:"url,omitempty"`
}

// PlayerAaaa is the v11 buildPlayerAaaa payload. URL is the playable address
// (already PlayUrlEncoder-encoded) that decides `_has_play`.
type PlayerAaaa struct {
	Flag     string        `json:"flag,omitempty"`
	Encrypt  int           `json:"encrypt,omitempty"`
	Trysee   int           `json:"trysee,omitempty"`
	Points   int           `json:"points,omitempty"`
	Link     string        `json:"link,omitempty"`
	LinkNext string        `json:"link_next,omitempty"`
	LinkPre  string        `json:"link_pre,omitempty"`
	URL      string        `json:"url,omitempty"`
	URLNext  string        `json:"url_next,omitempty"`
	From     string        `json:"from,omitempty"`
	Server   string        `json:"server,omitempty"`
	Note     string        `json:"note,omitempty"`
	ID       int64         `json:"id,omitempty"`
	SID      int           `json:"sid,omitempty"`
	NID      int           `json:"nid,omitempty"`
	VodData  PlayerVodData `json:"vod_data"`
}

// PlayerVodData is the v11 player_aaaa.vod_data payload.
type PlayerVodData struct {
	VodName     string `json:"vod_name,omitempty"`
	VodActor    string `json:"vod_actor,omitempty"`
	VodDirector string `json:"vod_director,omitempty"`
	VodClass    string `json:"vod_class,omitempty"`
}

// AdItem is one server-rendered 剧集 icon ad row (v11 lulu_series_ads.icons).
type AdItem struct {
	URL   string `json:"url,omitempty"`
	Image string `json:"image,omitempty"`
	Label string `json:"label,omitempty"`
}

// TitleOr returns the series display title, falling back to "剧集详情" (v11
// `series_title|default('剧集详情')`).
func (p ShowPage) TitleOr() string {
	if p.SeriesTitle != "" {
		return p.SeriesTitle
	}
	return defaultPageTitle
}

// IsMissing reproduces v11's `{% if _missing or _title == "" %}` guard, where
// `_title` is `series_title|default('剧集详情')`. Because the default filter
// never yields an empty string, the `_title == ""` clause is effectively dead
// in v11; it is reproduced here against the raw SeriesTitle so a provider that
// omits both the title and the missing flag still renders the missing heading
// rather than an empty <h1>.
func (p ShowPage) IsMissing() bool {
	return p.SeriesMissing || p.SeriesTitle == ""
}

// HasPlay reports whether the current episode resolves a playable URL (v11
// `_has_play = player_aaaa.url|default("") != ""`), which arms the player and
// switches the SEO title suffix to play_name.
func (p ShowPage) HasPlay() bool {
	return p.PlayerAaaa.URL != ""
}

// NIDOr returns the resolved current episode number (v11
// `series_nid|default(1)`).
func (p ShowPage) NIDOr() int {
	if p.SeriesNID > 0 {
		return p.SeriesNID
	}
	return 1
}

// Blurb returns the 剧情介绍 with HTML tags stripped (v11
// `series_blurb|striptags`), so a stored-HTML blurb never injects markup into
// the no-JS first screen.
func (p ShowPage) Blurb() string {
	return stripTags(p.SeriesBlurb)
}

// stripTags removes `<...>` tag sequences, mirroring PHP's strip_tags (the v11
// `|striptags` filter) for the common case; html/template then escapes the
// remaining text.
func stripTags(s string) string {
	if !strings.ContainsAny(s, "<>") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	inTag := false
	for _, r := range s {
		switch r {
		case '<':
			inTag = true
		case '>':
			inTag = false
		default:
			if !inTag {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// Poster returns the player poster URL: pic, else pic_thumb, else "" (v11
// `vod.pic|default(vod.pic_thumb|default(""))`); the template renders the empty
// poster when it is empty.
func (p ShowPage) Poster() string {
	if p.Vod.Pic != "" {
		return p.Vod.Pic
	}
	return p.Vod.PicThumb
}

// DocTitle returns the document <title> (v11 title block): the explicit Title
// (seo_ai.title) when set, otherwise
// "{series_title|default('剧集详情')}[_play_name|_detail_name] - {site}", where
// the suffix is play_name (no separator) when the player is armed and
// "_detail_name" otherwise, and the site suffix is omitted when SiteName is
// empty.
func (p ShowPage) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	t := p.TitleOr()
	if p.HasPlay() {
		if p.PlayName != "" {
			t += p.PlayName
		}
	} else if p.DetailName != "" {
		t += "_" + p.DetailName
	}
	if p.SiteName != "" {
		t += " - " + p.SiteName
	}
	return t
}

// LangOr returns the html lang attribute, defaulting to DefaultLang.
func (p ShowPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// Label returns the episode display title: Title, else Name (v11
// `ep.title|default(ep.name)`).
func (e Episode) Label() string {
	if e.Title != "" {
		return e.Title
	}
	return e.Name
}

// IsCurrent reports whether the episode is the current one (v11
// `ep.nid == _nid`).
func (e Episode) IsCurrent(nid int) bool {
	return e.NID == nid
}

// EpisodeHref returns the episode link, falling back to the v11 scheme
// `/series/{id}?ep={nid}` when the provider did not resolve one.
func (p ShowPage) EpisodeHref(e Episode) string {
	if e.Href != "" {
		return e.Href
	}
	return p.fallbackHref(e.NID)
}

// PrevHref returns the previous episode link, or "" when there is no previous
// episode (v11 `_prev` guard).
func (p ShowPage) PrevHref() string {
	if p.Prev == nil {
		return ""
	}
	if p.Prev.Href != "" {
		return p.Prev.Href
	}
	return p.fallbackHref(p.Prev.NID)
}

// NextHref returns the next episode link, or "" when there is no next episode
// (v11 `_next` guard).
func (p ShowPage) NextHref() string {
	if p.Next == nil {
		return ""
	}
	if p.Next.Href != "" {
		return p.Next.Href
	}
	return p.fallbackHref(p.Next.NID)
}

// fallbackHref builds the v11 hardcoded `/series/{id}?ep={nid}` link, or "#"
// when the id is unknown.
func (p ShowPage) fallbackHref(nid int) string {
	if p.SeriesID > 0 {
		return "/series/" + strconv.FormatInt(p.SeriesID, 10) + "?ep=" + strconv.Itoa(nid)
	}
	return "#"
}

// CurrentLabel returns the current episode display title, or "" when there is
// no current episode (v11 `_cur.title|default(_cur.name)`).
func (p ShowPage) CurrentLabel() string {
	if p.Current == nil {
		return ""
	}
	return p.Current.Label()
}

// PlayerAaaaJSON marshals the player payload for the data-k-player-aaaa island.
func (p ShowPage) PlayerAaaaJSON() string {
	return marshalJSON(p.PlayerAaaa)
}

// PlayerConfigJSON marshals the legacy player config for the
// data-k-parse-config island, defaulting to "{}" (v11
// `player_config|default({})`).
func (p ShowPage) PlayerConfigJSON() string {
	b, err := json.Marshal(p.PlayerConfig)
	if err != nil || string(b) == "null" {
		return "{}"
	}
	return string(b)
}

// SourcesJSON marshals the play sources for the data-k-sources island,
// defaulting to "[]" (v11 `play_sources|default([])`).
func (p ShowPage) SourcesJSON() string {
	if p.PlaySources == nil {
		return "[]"
	}
	return marshalJSON(p.PlaySources)
}

// marshalJSON marshals v with encoding/json's default HTML escaping
// (`< > &` become `\u003c`/`\u003e`/`\u0026`); html/template then escapes the
// remaining `'`/`"` as attribute entities, so the JSON cannot break out of the
// single-quoted data attribute.
func marshalJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// VisibleIconAds returns the icon ads to render: rows with both an image and a
// link (v11 _icon_ads.twig `{% if _img != "" and _href != "" %}`).
func (p ShowPage) VisibleIconAds() []AdItem {
	if len(p.IconAds) == 0 {
		return nil
	}
	out := make([]AdItem, 0, len(p.IconAds))
	for _, a := range p.IconAds {
		if a.Image != "" && a.URL != "" {
			out = append(out, a)
		}
	}
	return out
}

// LabelOr returns the ad aria-label/alt text, defaulting to "广告" (v11
// `_label != "" ? _label : '广告'`).
func (a AdItem) LabelOr() string {
	if a.Label != "" {
		return a.Label
	}
	return adLabelFallback
}

// Render executes the lulu series detail template into w. The language default
// is applied to a local copy so the embedded template can read it directly.
func Render(w io.Writer, p ShowPage) error {
	if p.Lang == "" {
		p.Lang = DefaultLang
	}
	return showTmpl.Execute(w, p)
}
