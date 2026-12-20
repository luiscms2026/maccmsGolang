// Package homeindex renders the default theme homepage (首页, GET / and
// GET /:lang, v11 Index::index → theme/default/html/index/index.twig) as a
// server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed homepage
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/index/index.twig + widget/home_focus.twig
// + widget/vod_box.twig + widget/tagwall.twig + widget/poster_type_slot.twig):
// the first screen — the document title (seo_ai.index_name, else site.name),
// the SEO description/keywords (seo_ai.index_des/index_key, else the
// site-config fallback), the canonical + hreflang alternates, the
// `home-index-body` body class, the 轮播 banner (hero) with its interleaved
// vod/ad slides, the 热门推荐 hot-vod focus block (poster cards + hover
// overlay + text list + per-category tab labels), the tagwall hot-word shell
// and the ordered home sections (topic_list / vod_latest / manga_list /
// art_list / actor / live_list / rank_modules) with their v11-distinct ids,
// data-* fetch hooks, default icons/titles and skeleton placeholders — is
// fully server-rendered and readable without JavaScript. Executable JavaScript
// (the swiper carousel, the mouseover tab switch, every JS-lazy list fetch,
// the continue-watch rail, the ads and the friend-link widgets) is progressive
// enhancement and intentionally absent here; the only `<script>` emitted is the
// topic-list `application/json` data island that v11 also emits server-side.
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template; unsafe URL schemes are neutralized in
// href/src attributes (javascript: becomes #ZgotmplZ). The v11 `javascript:;`
// no-op links (swiper arrows) are rendered as "#" in this no-JS slice. The
// admin-configured CSS values — the banner bgstyle (v11 `_bn.bgstyle`) and the
// per-category poster styles (v11 poster_type_slot.poster_style) — are
// rendered through the template.CSS trusted type (BGStyleCSS /
// PosterStyleCSS), so html/template emits them verbatim instead of filtering
// the bare style attribute value to ZgotmplZ. They are admin-only settings
// (not user content), and the integrator must supply them already sanitized
// exactly like v11's admin-side validation.
//
// URL generation is owned by the D05 url_rule service in the server module
// (server/service/ssr/urlrule), which this standalone ssr module cannot
// import: the banner/focus links arrive pre-resolved (slide.Href / item.Href =
// url_play(id,1,1) or url_vod(id) per the theme playlink toggle) and this
// slice only applies the v11 factory default (url_vod → /vod/{id}.html, because
// v11 `theme('playlink').btn` is factory `false` — ThemeDisplayConfigService
// `playlink => ['btn' => false]`) when a card carries no URL. The poster
// class/style (mac_type_cover → poster_type_slot) and the section headings/
// links are likewise pre-resolved by the integrator.
//
// The model re-declares the render-half of the server-side home data because
// the SSR module and the server module are separate Go modules; the integrator
// maps the internal home-page output straight into Page. This slice does not
// replace the older minimal `templates/default/home.html` (package
// defaulttheme) — wiring/de-duplication is the integrator's job.
package homeindex

import (
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"strings"
)

// Factory defaults mirroring v11 zh-Hans constants.
const (
	// defaultLang is the v11 lang.default factory value (base layout
	// `lang|default(site.default_lang)` fallback).
	defaultLang = "zh-Hans"
	// DefaultLazyImage is the v11 default lazy placeholder
	// (`theme('lazy')|default('/theme/default/images/load.gif')`).
	DefaultLazyImage = "/theme/default/images/load.gif"
	// DefaultVodURLFmt is the v11 url_rule.vod factory template
	// (`/vod/{id}.html`). v11 `theme('playlink').btn` is factory `false`, so
	// every unresolved home card link falls back to url_vod(id), NOT url_play.
	DefaultVodURLFmt = "/vod/%d.html"
	// DefaultPlayURLFmt is the v11 url_rule.play factory template
	// (`/play/{id}/{sid}/{nid}.html`); url_play(id,1,1) is used only when the
	// theme playlink toggle is on (integrator resolves it into Href).
	DefaultPlayURLFmt = "/play/%d/1/1.html"
)

// v11 default section icons (poster_type_slot / index.twig defaults). The
// light icons live under /theme/default/images/la/, the dark ones under
// /theme/default/images/black/.
const (
	iconLightVod   = "/theme/default/images/la/home-icon10.png"
	iconLightManga = "/theme/default/images/la/home-icon5.png"
	iconLightArt   = "/theme/default/images/la/home-icon8.png"
	iconLightActor = "/theme/default/images/la/home-icon6.png"
	iconLightLive  = "/theme/default/images/la/home_ic_Live_nor_2x.png"
	iconLightRank  = "/theme/default/images/la/home-icon9.png"

	iconBlackVod   = "/theme/default/images/black/home-icon10.png"
	iconBlackManga = "/theme/default/images/black/home-icon5.png"
	iconBlackArt   = "/theme/default/images/black/home-icon8.png"
	iconBlackActor = "/theme/default/images/black/home-icon6.png"
	iconBlackLive  = "/theme/default/images/black/home_ic_Live_nor_2x.png"
	iconBlackRank  = "/theme/default/images/black/home-icon9.png"
)

// v11 default section titles (zh-Hans) and their i18n data-lang keys.
const (
	defaultMangaTitle = "漫画"
	defaultArtTitle   = "小说"
	defaultActorTitle = "推荐明星"
	defaultLiveTitle  = "直播"
	defaultRankTitle  = "热播排行榜"
)

//go:embed index.html
var indexFS embed.FS

// tabIndex returns the v11 loop.index + 1 for the additional hot-vod tabs
// (the first tab is latest1, so the first additional tab is latest2).
func tabIndex(i int) int { return i + 2 }

// until returns [0, 1, ..., n-1] to repeat the skeleton placeholder n times.
func until(n int) []int {
	if n < 0 {
		n = 0
	}
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

// topicCardsJSON marshals the topic-list cards into the v11
// `json_encode|raw` data island. encoding/json escapes `<`, `>`, `&` (and
// U+2028/U+2029), so the result can never close the surrounding <script> or
// inject markup; the value is marked template.JS (the trusted type for
// <script> content) so html/template inserts it verbatim instead of
// JavaScript-string-escaping the JSON.
func topicCardsJSON(cards []TopicCard) template.JS {
	if cards == nil {
		cards = []TopicCard{}
	}
	b, err := json.Marshal(cards)
	if err != nil {
		// TopicCard fields are int64/string; marshal cannot fail.
		return template.JS("[]")
	}
	return template.JS(b)
}

var indexTmpl = template.Must(template.New("index.html").Funcs(template.FuncMap{
	"tabIndex":  tabIndex,
	"until":     until,
	"topicJSON": topicCardsJSON,
}).ParseFS(indexFS, "index.html"))

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Page is the typed model for the default theme homepage first screen. Every
// field that reaches the browser is escaped contextually by html/template.
//
// The resolved SEO fields (title/description/keywords/canonical/robots/
// alternates) are produced by the internal page API before rendering (the SSR
// process never talks to business storage). The content blocks (Banner, HotVod,
// HotWords, Sections) mirror the v11 Index::index data payload.
type Page struct {
	// SiteName is site.name, the document <title> fallback (v11 title block
	// index_name when non-empty, else site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11 seo_ai.index_name). When
	// empty, TitleOr falls back to SiteName.
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_ai.index_des, else the
	// site-config description fallback — resolved by the integrator).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_ai.index_key, else the
	// site-config keywords fallback — resolved by the integrator).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive. The v11 home page renders none (its
	// meta block sets only keywords/description), so this is normally empty; it
	// is carried for wire parity with the sibling slices and rendered only when
	// non-empty.
	Robots string `json:"robots,omitempty"`
	// Lang is the active URL language (v11 $activeLang). Empty means the
	// default language; a non-empty Lang drives data-lang-routed.
	Lang string `json:"lang,omitempty"`
	// DefaultLang is site.default_lang, the <html lang> fallback when Lang is
	// empty (v11 base layout `lang|default(site.default_lang)`).
	DefaultLang string `json:"default_lang,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates, built by
	// Index::index from the enabled languages).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Banner is the 轮播 hero block (v11 `_hs.hero` + `_bn` + banner_vods +
	// banner_swiper ad slot). It renders only when Enabled is true.
	Banner Banner `json:"banner,omitempty"`

	// HotVod is the 热门推荐 block (v11 `_sec == 'vod_hot'` + `_hv` +
	// focus_vods/focus_text_vods). It renders only when Enabled is true.
	HotVod HotVod `json:"hot_vod,omitempty"`

	// HotWords is the tagwall hot-word string (v11 `hot_words`). When non-empty
	// the tagwall section shell renders with its data-hot/search-url hooks; the
	// lanes themselves are JS-filled and remain empty here.
	HotWords string `json:"hot_words,omitempty"`

	// Sections is the ordered home section list (v11 `_hs.order`). Each entry
	// is a single rendered block of its own kind; vod_latest expands into one
	// `#js-home-type-sections` wrapper carrying one block per home category.
	Sections []Section `json:"sections,omitempty"`

	// Error is the optional server-side error state. When non-empty the page
	// renders a friendly error notice instead of the content blocks (the SSR
	// must not leak internal failure details to the browser).
	Error string `json:"error,omitempty"`
}

// TitleOr returns the resolved document <title>: Title when set, else SiteName
// (v11 title block: index_name when non-empty, else site.name).
func (p Page) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return p.SiteName
}

// LangOr returns the <html lang>, falling back to DefaultLang and then the v11
// default "zh-Hans" (v11 base layout `lang|default(site.default_lang)`).
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	if p.DefaultLang != "" {
		return p.DefaultLang
	}
	return defaultLang
}

// HasLangRouted reports whether the page is language-prefix routed (v11 base
// layout renders data-lang-routed="1" when lang is non-empty).
func (p Page) HasLangRouted() bool { return p.Lang != "" }

// HasContent reports whether any content block renders (banner, hot vod, a
// section or hot words), driving the server-rendered empty state.
func (p Page) HasContent() bool {
	return p.Banner.Enabled || p.HotVod.Enabled || len(p.Sections) > 0 || p.HotWords != ""
}

// HasError reports whether the page must render the error state.
func (p Page) HasError() bool { return p.Error != "" }

// Banner is the 轮播 hero block configuration + slides (v11 `_bn` + the
// ad_interleave(banner_vods, ad_slot_rows('banner_swiper')) slide list).
type Banner struct {
	// Enabled reports whether the hero renders (v11 `_hs.hero` and
	// `_bn.btn is not same as(false)`).
	Enabled bool `json:"enabled,omitempty"`
	// MS is the banner size key (v11 `_bn.ms|default('small')`).
	MS string `json:"ms,omitempty"`
	// StylePC is the desktop style key (v11 `_bn.style_pc|default('1')`).
	StylePC string `json:"style_pc,omitempty"`
	// StyleH5 is the mobile style key (v11 `_bn.style_h5|default('1')`).
	StyleH5 string `json:"style_h5,omitempty"`
	// SMBg is the small-banner background flag (v11 `_bn.smbg`).
	SMBg bool `json:"smbg,omitempty"`
	// BGStyle is the admin-configured banner background CSS image value (v11
	// `_bn.bgstyle`). When non-empty it wins over BGPic and is emitted as both
	// the data-bgstyle hook and the span background-image. It is emitted
	// verbatim as trusted CSS via BGStyleCSS (see the package escaping
	// contract); it is an admin-only setting supplied already sanitized.
	BGStyle string `json:"bg_style,omitempty"`
	// BGPic is the first banner vod poster (v11 `_bg = _banner[0].pic`), used
	// as the span background-image when BGStyle is empty.
	BGPic string `json:"bg_pic,omitempty"`
	// Slides is the interleaved slide list (v11 ad_interleave result).
	Slides []BannerSlide `json:"slides,omitempty"`
}

// MSOr returns the banner size key, defaulting to "small".
func (b Banner) MSOr() string {
	if b.MS != "" {
		return b.MS
	}
	return "small"
}

// StylePCOr returns the desktop style key, defaulting to "1".
func (b Banner) StylePCOr() string {
	if b.StylePC != "" {
		return b.StylePC
	}
	return "1"
}

// StyleH5Or returns the mobile style key, defaulting to "1".
func (b Banner) StyleH5Or() string {
	if b.StyleH5 != "" {
		return b.StyleH5
	}
	return "1"
}

// HasBGStyle reports whether the admin bgstyle is set (v11 `_bn.bgstyle`
// non-empty).
func (b Banner) HasBGStyle() bool { return b.BGStyle != "" }

// HasBGPic reports whether a poster background is available (v11 `_bg`).
func (b Banner) HasBGPic() bool { return b.BGPic != "" }

// BGStyleCSS returns the admin-configured banner background CSS value as a
// trusted template.CSS so html/template emits it verbatim in the style
// attribute (a bare string would be filtered to ZgotmplZ because of the
// url(...)/calc(...) CSS it legitimately contains). The value is an
// admin-only setting supplied already sanitized by the integrator.
func (b Banner) BGStyleCSS() template.CSS { return template.CSS(b.BGStyle) }

// BannerSlide is one banner slide (v11 ad_interleave item). Kind is either
// "ad" (a banner_swiper ad row) or "vod" (a banner_vods entry).
type BannerSlide struct {
	// Kind is "ad" or "vod" (v11 slide.kind).
	Kind string `json:"kind"`
	// Ad fields (Kind == "ad").
	URL   string `json:"url,omitempty"`
	Note  string `json:"note,omitempty"`
	Image string `json:"image,omitempty"`
	Text  string `json:"text,omitempty"`
	// Vod fields (Kind == "vod").
	ID      int64  `json:"id,omitempty"`
	Name    string `json:"name,omitempty"`
	Score   string `json:"score,omitempty"`
	Sub     string `json:"sub,omitempty"`
	Remarks string `json:"remarks,omitempty"`
	Pic     string `json:"pic,omitempty"`
	// Href is the pre-resolved link (url_play(id,1,1) or url_vod(id)). Empty
	// falls back to the v11 factory default /vod/{ID}.html.
	Href string `json:"href,omitempty"`
}

// IsAd reports whether the slide is a banner ad (v11 slide.kind == 'ad').
func (s BannerSlide) IsAd() bool { return s.Kind == "ad" }

// NoteOr returns the ad title, defaulting to "轮播广告" (v11 `_ad.note ?:
// '轮播广告'`).
func (s BannerSlide) NoteOr() string {
	if s.Note != "" {
		return s.Note
	}
	return "轮播广告"
}

// HrefOr resolves the vod slide link: the explicit Href wins, then the v11
// factory default url_vod(id) (/vod/{ID}.html), then "#".
func (s BannerSlide) HrefOr() string {
	if s.Href != "" {
		return s.Href
	}
	if s.ID != 0 {
		return fmt.Sprintf(DefaultVodURLFmt, s.ID)
	}
	return "#"
}

// ScoreOr returns the vod score display, defaulting to "7.0". v11 is a numeric
// comparison (`_score > 0 ? _score : '7.0'`), so any non-positive or
// non-numeric score ("0", "0.0", "-1", "") falls back to "7.0".
func (s BannerSlide) ScoreOr() string {
	if s.Score == "" {
		return "7.0"
	}
	if f, err := strconv.ParseFloat(strings.TrimSpace(s.Score), 64); err != nil || f <= 0 {
		return "7.0"
	}
	return s.Score
}

// DescOr returns the vod description (v11 `sub ? sub : (remarks ? remarks :
// '暂无简介')`). Twig truthiness is non-empty-string (whitespace-only strings
// are truthy), so no trimming is applied.
func (s BannerSlide) DescOr() string {
	if s.Sub != "" {
		return s.Sub
	}
	if s.Remarks != "" {
		return s.Remarks
	}
	return "暂无简介"
}

// DescLang returns the data-lang key for the 暂无简介 placeholder (v11
// `_desc_lang`), empty when sub/remarks produced the description.
func (s BannerSlide) DescLang() string {
	if s.Sub != "" || s.Remarks != "" {
		return ""
	}
	return "no_string_vod_jj"
}

// HotVod is the 热门推荐 block (v11 `_hv` + home_focus.twig + vod_box.twig).
type HotVod struct {
	// Enabled reports whether the block renders (v11
	// `_hv.btn is not same as(false)`).
	Enabled bool `json:"enabled,omitempty"`
	// Title is the hot-vod tab title (v11 `_hv.title|default('热门推荐')`).
	Title string `json:"title,omitempty"`
	// Tabs is the additional category tab list (v11 `_hv.tabs`), rendered after
	// the first 热门推荐 tab; each tab's content is JS-fetched.
	Tabs []HotVodTab `json:"tabs,omitempty"`
	// FocusVods is the poster-card list (v11 focus_vods → home_focus.twig →
	// vod_box.twig).
	FocusVods []FocusVod `json:"focus_vods,omitempty"`
	// FocusTextVods is the text list (v11 focus_text_vods → home_focus.twig).
	FocusTextVods []FocusTextVod `json:"focus_text_vods,omitempty"`
	// SerialBadge overrides the poster serial badge visibility
	// (v11 theme('badge').serial_btn, factory true). nil → true.
	SerialBadge *bool `json:"serial_badge,omitempty"`
	// CoverSub overrides the poster subtitle visibility
	// (v11 theme('badge').cover_sub_btn, factory true). nil → true.
	CoverSub *bool `json:"cover_sub,omitempty"`
}

// TitleOr returns the hot-vod title, defaulting to "热门推荐".
func (h HotVod) TitleOr() string {
	if h.Title != "" {
		return h.Title
	}
	return "热门推荐"
}

// TitleLang returns the data-lang key for the default title (v11
// `_hv.title` empty or '热门推荐' → data-lang="string_hot_tj"), empty for a
// custom title.
func (h HotVod) TitleLang() string {
	if h.Title == "" || h.Title == "热门推荐" {
		return "string_hot_tj"
	}
	return ""
}

// SerialBadgeOn reports whether the serial badge renders (v11
// theme('badge').serial_btn, factory true).
func (h HotVod) SerialBadgeOn() bool { return h.SerialBadge == nil || *h.SerialBadge }

// CoverSubOn reports whether the poster subtitle renders (v11
// theme('badge').cover_sub_btn, factory true).
func (h HotVod) CoverSubOn() bool { return h.CoverSub == nil || *h.CoverSub }

// HotVodTab is one additional 热门推荐 tab (v11 `_hv.tabs` item).
type HotVodTab struct {
	// ID is the category id (v11 row.id).
	ID int64 `json:"id,omitempty"`
	// Name is the resolved tab label (v11 row.name or the category tree name).
	Name string `json:"name,omitempty"`
	// IconL is the light-mode tab icon (v11 row.icon_l).
	IconL string `json:"icon_l,omitempty"`
	// IconB is the dark-mode tab icon (v11 row.icon_b).
	IconB string `json:"icon_b,omitempty"`
}

// FocusVod is one poster card (v11 vod_box.twig item in the focus rail, mid=1),
// including the server-rendered `vod_info` hover overlay.
type FocusVod struct {
	ID      int64  `json:"id,omitempty"`
	Name    string `json:"name"`
	Sub     string `json:"sub,omitempty"`
	Remarks string `json:"remarks,omitempty"`
	// Pic is the resolved poster URL (v11 `_thumb = pic_thumb|default(pic)|
	// img_url`, supplied already processed by the integrator).
	Pic   string   `json:"pic,omitempty"`
	IsEnd bool     `json:"is_end,omitempty"`
	Tags  []string `json:"tags,omitempty"`
	Actor string   `json:"actor,omitempty"`
	// Href is the pre-resolved link (url_play(id,1,1) or url_vod(id)). Empty
	// falls back to the v11 factory default /vod/{ID}.html.
	Href string `json:"href,omitempty"`
}

// HrefOr resolves the poster link (v11 vod_box.twig): the explicit Href wins,
// then the v11 factory default url_vod(id) (/vod/{ID}.html), then "#".
func (f FocusVod) HrefOr() string {
	if f.Href != "" {
		return f.Href
	}
	if f.ID != 0 {
		return fmt.Sprintf(DefaultVodURLFmt, f.ID)
	}
	return "#"
}

// SubOr returns the card subtitle (v11 `item.sub ? item.sub : (item.remarks ?
// item.remarks : '暂无')`); Twig truthiness is non-empty-string, no trimming.
func (f FocusVod) SubOr() string {
	if f.Sub != "" {
		return f.Sub
	}
	if f.Remarks != "" {
		return f.Remarks
	}
	return ""
}

// HasSubText reports whether sub or remarks produced a subtitle (v11
// `item.sub|default(”) or item.remarks|default(”)`), driving the
// `data-lang="string_type_no_data"` 暂无 span when both are empty.
func (f FocusVod) HasSubText() bool { return f.Sub != "" || f.Remarks != "" }

// FocusTextVod is one text-list entry (v11 home_focus.twig text rail item).
type FocusTextVod struct {
	ID   int64  `json:"id,omitempty"`
	Name string `json:"name"`
	// Date is the pre-formatted m-d date (v11 `updated_at|date('m-d')`, "--").
	Date string `json:"date,omitempty"`
	// Remarks is the status text (v11 vod.remarks).
	Remarks string `json:"remarks,omitempty"`
	// Href is the pre-resolved link (url_play/url_vod). Empty falls back to
	// the v11 factory default url_vod(id) (/vod/{ID}.html).
	Href string `json:"href,omitempty"`
}

// DateOr returns the date, defaulting to "--" (v11 `updated_at ? ... : '--'`).
func (f FocusTextVod) DateOr() string {
	if f.Date != "" {
		return f.Date
	}
	return "--"
}

// HrefOr resolves the text link: explicit Href, then the v11 factory default
// url_vod(id) (/vod/{ID}.html), then "#".
func (f FocusTextVod) HrefOr() string {
	if f.Href != "" {
		return f.Href
	}
	if f.ID != 0 {
		return fmt.Sprintf(DefaultVodURLFmt, f.ID)
	}
	return "#"
}

// SectionKind identifies a home section block (v11 `_hs.order` entry).
type SectionKind string

// The v11 home section order keys that this slice renders server-side (the
// ad slots and `vod_hot` are handled separately).
const (
	SectionTopic     SectionKind = "topic_list"
	SectionVodLatest SectionKind = "vod_latest"
	SectionManga     SectionKind = "manga_list"
	SectionArt       SectionKind = "art_list"
	SectionActor     SectionKind = "actor"
	SectionLive      SectionKind = "live_list"
	SectionRank      SectionKind = "rank_modules"
)

// TopicCard is one topic-list cell rendered into the v11
// `js-home-topic-cards-json` data island (v11 `theme('topic').cells`).
type TopicCard struct {
	TopicID int64  `json:"topic_id"`
	Title   string `json:"title"`
	Sub     string `json:"sub"`
}

// VodLatestCat is one home video category block inside the v11
// `#js-home-type-sections` wrapper (v11 `_homCats` entry).
type VodLatestCat struct {
	ID int64 `json:"id"`
	// Name is the resolved category name (v11 cat.name).
	Name string `json:"name,omitempty"`
	// HomName is the configured block title (v11 `_hom_name`); when non-empty
	// it wins over Name.
	HomName string `json:"hom_name,omitempty"`
	// MoreHref is the 更多 link (v11 `url_type({en: cat.en})`, pre-resolved).
	MoreHref string `json:"more_href,omitempty"`
	// IconL/IconB are the heading icons; empty falls back to the v11
	// home-icon10 defaults.
	IconL string `json:"icon_l,omitempty"`
	IconB string `json:"icon_b,omitempty"`
	// PosterClass/PosterStyle are the poster_type_slot outputs.
	PosterClass string `json:"poster_class,omitempty"`
	PosterStyle string `json:"poster_style,omitempty"`
	// Num is the resolved skeleton count (v11 `theme('vod').hnum`); 0 follows
	// the v11 `hnum=0 → 20` rule, a positive value is used as-is.
	Num int `json:"num,omitempty"`
}

// TitleOr returns the category block title (v11 `cat._hom_name|default(”) ?:
// cat.name`).
func (c VodLatestCat) TitleOr() string {
	if c.HomName != "" {
		return c.HomName
	}
	return c.Name
}

// IconLOr returns the light icon, defaulting to the v11 home-icon10.png.
func (c VodLatestCat) IconLOr() string {
	if c.IconL != "" {
		return c.IconL
	}
	return iconLightVod
}

// IconBOr returns the dark icon, defaulting to the v11 home-icon10.png.
func (c VodLatestCat) IconBOr() string {
	if c.IconB != "" {
		return c.IconB
	}
	return iconBlackVod
}

// NumOr returns the skeleton count. v11 `_vnum = (hnum|default(6)) > 0 ? hnum :
// 20`: a positive Num is used as-is; Num 0 means hnum=0 and renders 20.
func (c VodLatestCat) NumOr() int {
	if c.Num > 0 {
		return c.Num
	}
	return 20
}

// PosterStyleCSS returns the poster_type_slot style as a trusted template.CSS
// so html/template emits it verbatim in the style attribute (a bare string
// would be filtered to ZgotmplZ because of the `;`, `/` and `calc(...)` it
// legitimately contains). The value is admin-configured (mac_type_cover w/h),
// not user content, and is supplied already sanitized by the integrator.
func (c VodLatestCat) PosterStyleCSS() template.CSS { return template.CSS(c.PosterStyle) }

// Section is one home section block (v11 `_hs.order` item): the v11-distinct
// shell (id, data-* fetch hooks, heading, default icon/title) plus the
// skeleton placeholder list that the front-end fetch replaces.
type Section struct {
	// Kind is the v11 order key (topic_list/vod_latest/manga_list/art_list/
	// actor/live_list/rank_modules).
	Kind SectionKind `json:"kind"`
	// Title is the resolved section heading (v11 category/config name, e.g.
	// 漫画/小说/推荐明星/直播/热播排行榜); empty falls back to the kind's v11
	// default.
	Title string `json:"title,omitempty"`
	// MoreHref is the 更多 link (v11 url_type / fixed channel link); empty
	// omits the link.
	MoreHref string `json:"more_href,omitempty"`
	// IconL/IconB are the heading icons; empty falls back to the kind's v11
	// default.
	IconL string `json:"icon_l,omitempty"`
	IconB string `json:"icon_b,omitempty"`
	// PosterClass/PosterStyle are the poster_type_slot outputs for the block.
	PosterClass string `json:"poster_class,omitempty"`
	PosterStyle string `json:"poster_style,omitempty"`
	// Num is the resolved skeleton count for manga/art/live (v11
	// `hnum == 12 ? 12 : 6`); actor/topic/rank ignore it.
	Num int `json:"num,omitempty"`

	// Cats is the vod_latest category block list (rendered inside one
	// `#js-home-type-sections` wrapper).
	Cats []VodLatestCat `json:"cats,omitempty"`
	// TopicCards is the topic_list JSON data island content.
	TopicCards []TopicCard `json:"topic_cards,omitempty"`
	// DataHomeSrc is the actor section's optional data-home-src (v11
	// `_aids != ''` → "/actor?ids=...&order=time").
	DataHomeSrc string `json:"data_home_src,omitempty"`
	// RankHBy/RankNum/RankTitle are the rank section data attributes (v11
	// `theme('rank').hby/num/title`).
	RankHBy   string `json:"rank_hby,omitempty"`
	RankNum   string `json:"rank_num,omitempty"`
	RankTitle string `json:"rank_title,omitempty"`
}

// IconLOr returns the light icon, defaulting to the kind's v11 default.
func (s Section) IconLOr() string {
	if s.IconL != "" {
		return s.IconL
	}
	switch s.Kind {
	case SectionManga:
		return iconLightManga
	case SectionArt:
		return iconLightArt
	case SectionActor:
		return iconLightActor
	case SectionLive:
		return iconLightLive
	case SectionRank:
		return iconLightRank
	default:
		return ""
	}
}

// IconBOr returns the dark icon, defaulting to the kind's v11 default.
func (s Section) IconBOr() string {
	if s.IconB != "" {
		return s.IconB
	}
	switch s.Kind {
	case SectionManga:
		return iconBlackManga
	case SectionArt:
		return iconBlackArt
	case SectionActor:
		return iconBlackActor
	case SectionLive:
		return iconBlackLive
	case SectionRank:
		return iconBlackRank
	default:
		return ""
	}
}

// TitleOr returns the heading, defaulting to the kind's v11 zh-Hans default.
func (s Section) TitleOr() string {
	if s.Title != "" {
		return s.Title
	}
	switch s.Kind {
	case SectionManga:
		return defaultMangaTitle
	case SectionArt:
		return defaultArtTitle
	case SectionActor:
		return defaultActorTitle
	case SectionLive:
		return defaultLiveTitle
	case SectionRank:
		return defaultRankTitle
	default:
		return ""
	}
}

// TitleLangOr returns the data-lang key for the heading (v11 per-kind i18n
// mapping), empty for a custom title.
func (s Section) TitleLangOr() string {
	t := s.Title
	switch s.Kind {
	case SectionManga:
		if t == "" || t == defaultMangaTitle {
			return "ui_fe14807693"
		}
	case SectionArt:
		if t == "" || t == defaultArtTitle {
			return "string_art"
		}
	case SectionActor:
		switch t {
		case "", "推荐明星":
			return "ui_c911182867"
		case "荧幕热星":
			return "ui_5498db14d0"
		}
	case SectionLive:
		if t == "" {
			return "live/show_title"
		}
	case SectionRank:
		switch t {
		case "", "热播排行榜":
			return "string_type_hot_rank"
		case "排行模块":
			return "ui_85b6de2688"
		}
	}
	return ""
}

// NumOr returns the skeleton count for manga/art/live. v11
// `hnum|default(6) == 12 ? 12 : 6`: only 12 survives, everything else (incl.
// 0 and 6) renders 6.
func (s Section) NumOr() int {
	if s.Num == 12 {
		return 12
	}
	return 6
}

// HasMore reports whether the 更多 link renders (v11: manga/art omit it when
// there is no matching category; rank omits it when `rank.btn == '0'`; the
// integrator encodes both by leaving MoreHref empty).
func (s Section) HasMore() bool { return s.MoreHref != "" }

// PosterStyleCSS returns the poster_type_slot style as a trusted template.CSS
// so html/template emits it verbatim in the style attribute (see
// VodLatestCat.PosterStyleCSS). The value is admin-configured, not user
// content, and is supplied already sanitized by the integrator.
func (s Section) PosterStyleCSS() template.CSS { return template.CSS(s.PosterStyle) }

// RankHByOr returns the rank hby attribute, defaulting to "all" (v11
// `theme('rank').hby|default('all')`).
func (s Section) RankHByOr() string {
	if s.RankHBy != "" {
		return s.RankHBy
	}
	return "all"
}

// RankNumOr returns the rank num attribute, defaulting to "6" (v11
// `theme('rank').num|default(6)`).
func (s Section) RankNumOr() string {
	if s.RankNum != "" {
		return s.RankNum
	}
	return "6"
}

// Render executes the default theme homepage template into w.
func Render(w io.Writer, p Page) error {
	return indexTmpl.Execute(w, p)
}
