// Package homeindex renders the kanju (看剧) theme homepage first screen
// (theme/kanju/html/index/index.twig — the "/" route) as a server-side,
// JavaScript-free document.
//
// Faithful to v11: the hero (site name <h1>, brand label/domain, search
// composer with its static chip/toolbar/panel hooks, hot-vod chips and suggest
// chips), the continue-watching rail, the "本周追剧" week calendar with its
// channel columns (including the data-k-cal-channels static payload), the six
// content feed rails (大家都在看 / 国产新剧 / 韩剧在追 / 高分电影 / 电影热播 /
// 美剧推荐) with their v11 k-sec/k-cards structure and data-k-rail-* attributes,
// the friend-link section and the bottom channel-category rows (data-k-chans /
// data-k-chans-exclude) are all rendered server-side and readable without
// JavaScript. The explicit v11 slice ceilings (hero hot-vods ≤12, resume ≤6,
// each feed rail ≤8) are enforced here.
//
// Deliberately absent (progressive enhancement, separate slices — 待联调):
//   - the shared site shell (base.twig sidebar/topnav/tabbar) is a
//     cross-page shell, not part of this fragment;
//   - the base layout inline scripts (theme toggle, i18n routing) and the
//     htmx/asset <script> tags are JS-only and omitted so the first screen
//     stays JS-free (the composer toolbar/panel static DOM is rendered, but the
//     JS that toggles it is not);
//   - theme ads (theme_ads.twig), the hero flank ads and the JS-driven lazy
//     lists / see-more dialog / calendar pending fetch are interactive and not
//     part of the no-JS first screen.
//
// This package is a self-contained feature slice: it owns the typed page model
// and the render entrypoint. It is not wired into the shared render package
// (render.Render drives the minimal page.Model against templates/*.html and
// its embed glob does not recurse into subdirectories), so the internal page
// API must render this page through this package directly — that wiring is
// pending integration (待联调). It does not touch any public template,
// registry, route, menu or shared model.
package homeindex

import (
	"embed"
	"encoding/json"
	"html/template"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"
)

//go:embed index.html
var pageFS embed.FS

var pageTmpl = template.Must(template.ParseFS(pageFS, "index.html"))

// Defaults mirroring the v11 factory configuration (zh-Hans first).
const (
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultBrandLabel is T.t('brand_label', 'zh-Hans') ("品牌域名").
	DefaultBrandLabel = "品牌域名"
	// DefaultBrandDomain is T.t('brand_domain', 'zh-Hans') ("MACCMS.AI"), the
	// fallback shown when site_host() is empty.
	DefaultBrandDomain = "MACCMS.AI"
	// DefaultSearchPlaceholder is T.t('hero_placeholder', 'zh-Hans').
	DefaultSearchPlaceholder = "今天你想看什么？"
	// DefaultSearchBase is the suggest-chip search base when AI search is off
	// (v11: ai_search_enabled ? '/ai-chat?wd=' : '/search?wd=').
	DefaultSearchBase = "/search?wd="
	// DefaultRailPer is the v11 homepage rail length (_rail_per).
	DefaultRailPer = 8
	// DefaultEmptyText is T.t('sec_feed_empty', 'zh-Hans') ("没有数据").
	DefaultEmptyText = "没有数据"
	// DefaultEndText is T.t('load_end', 'zh-Hans') ("没有更多了").
	DefaultEndText = "没有更多了"
	// HeroHotVodsLimit is the v11 hero hot-vod chip ceiling (slice(0, 12)).
	HeroHotVodsLimit = 12
	// ResumeItemsLimit is the v11 continue-watching ceiling (slice(0, 6)).
	ResumeItemsLimit = 6
	// PlaceholderPoster is the built-in kanju placeholder poster asset path used
	// when an item has no poster. v11 asset() resolves the built-in pack to
	// /theme/kanju/asset/images/placeholder/poster-1.svg; the real asset URL is
	// theme-pack dependent and is resolved by the internal page API (待联调).
	PlaceholderPoster = "/theme/kanju/asset/images/placeholder/poster-1.svg"
)

// Composer labels mirror the v11 zh-Hans i18n (widget/composer.twig); the SSR
// baseline renders zh-Hans first (non-default languages pending i18n wiring).
const (
	// ComposerAriaSearch is T.t('ais_title', 'zh-Hans') ("AI 搜索").
	ComposerAriaSearch = "AI 搜索"
	// ComposerChipLabel is T.t('mode_quick', 'zh-Hans') ("综合 · 快速").
	ComposerChipLabel = "综合 · 快速"
	// ComposerMoreLabel is T.t('ais_more', 'zh-Hans') ("更多选项").
	ComposerMoreLabel = "更多选项"
	// ComposerModeGroup is T.t('cmenu_mode', 'zh-Hans') ("搜索模式").
	ComposerModeGroup = "搜索模式"
	// ComposerModeFast is T.t('mode_fast', 'zh-Hans') ("快速").
	ComposerModeFast = "快速"
	// ComposerModeSmart is T.t('mode_smart', 'zh-Hans') ("智能").
	ComposerModeSmart = "智能"
	// ComposerVoiceLabel is T.t('ais_voice', 'zh-Hans') ("语音输入").
	ComposerVoiceLabel = "语音输入"
	// ComposerSendLabel is T.t('pl_search', 'zh-Hans') ("搜索").
	ComposerSendLabel = "搜索"
	// ComposerImgLabel is T.t('cmenu_img', 'zh-Hans') ("AI 生图").
	ComposerImgLabel = "AI 生图"
	// ComposerMidnight is T.t('cmenu_midnight', 'zh-Hans') ("午夜剧场").
	ComposerMidnight = "午夜剧场"
)

// Page is the typed model for the kanju theme homepage first screen. Every
// field that reaches the browser is escaped contextually by html/template.
//
// Field names mirror the wire contract the v11 controller (Index::kanjuHomeData
// + the seo_meta/base shell) supplies; the SSR process never talks to business
// storage and receives every value through the internal page API.
type Page struct {
	// SiteName is the brand/site name (v11 site.name) shown in the hero <h1>
	// and used as the document <title> (the homepage title block is site.name).
	SiteName string `json:"site_name,omitempty"`
	// SiteDomain is the resolved brand domain (v11 site_host()); empty falls
	// back to DefaultBrandDomain.
	SiteDomain string `json:"site_domain,omitempty"`
	// Title is the document <title>. When empty it falls back to SiteName (the
	// v11 homepage title block is just site.name, no suffix).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta site fallback).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta site fallback).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive (v11 page.robots; empty renders none).
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates for every enabled language.
	Alternates []Alternate `json:"alternates,omitempty"`

	// BrandLabel overrides the hero brand label (v11 T.t('brand_label', lang));
	// empty defaults to DefaultBrandLabel.
	BrandLabel string `json:"brand_label,omitempty"`
	// SearchPlaceholder overrides the composer placeholder (v11
	// T.t('hero_placeholder', lang)); empty defaults to DefaultSearchPlaceholder.
	SearchPlaceholder string `json:"search_placeholder,omitempty"`
	// SearchBase is the suggest-chip search base (v11 _hotBase, set to
	// "/ai-chat?wd=" when ai_search_enabled); empty defaults to
	// DefaultSearchBase.
	SearchBase string `json:"search_base,omitempty"`

	// HeroHotVods are the hero hot-vod chips (v11 hero_hot_vods, ≤12 rendered).
	HeroHotVods []HeroHotVod `json:"hero_hot_vods,omitempty"`
	// SuggestChips are the hero suggest chips (v11 k_cfg.hero_suggest).
	SuggestChips []SuggestChip `json:"suggest_chips,omitempty"`

	// ResumeItems are the continue-watching cards (v11 resume_items, ≤6).
	ResumeItems []ResumeItem `json:"resume_items,omitempty"`

	// CalChannels are the week-calendar channel columns (v11 cal_channel_cols);
	// when empty the v11 factory defaults (电视剧/电影/综艺/热播) are rendered.
	CalChannels []CalChannel `json:"cal_channels,omitempty"`

	// Sections are the home content feed rails in order (watching / cn / kr /
	// movie / hot_movie / us in v11).
	Sections []Section `json:"sections,omitempty"`

	// FriendLinks are the friend links (v11 friend_links, ≤50 resolved by the
	// controller).
	FriendLinks []FriendLink `json:"friend_links,omitempty"`

	// ChansCategories are the bottom channel-category rows (v11
	// chans_categories, embedded into data-k-chans).
	ChansCategories []ChanCategory `json:"chans_categories,omitempty"`
	// ChansExcludeIDs are the excluded category ids (v11 chans_exclude_ids,
	// embedded into data-k-chans-exclude).
	ChansExcludeIDs []int64 `json:"chans_exclude_ids,omitempty"`

	// EmptyText overrides the rail empty-state placeholder; empty defaults to
	// DefaultEmptyText.
	EmptyText string `json:"empty_text,omitempty"`
	// EndText overrides the bottom end-of-list hint (v11 load_end); empty
	// defaults to DefaultEndText.
	EndText string `json:"end_text,omitempty"`

	// Now is the reference clock for the week calendar. It is never serialized;
	// the internal page API does not supply it. It exists so tests can pin the
	// week; zero means time.Now().
	Now time.Time `json:"-"`
}

// Alternate is one hreflang alternate link (v11 page.alternates {lang, href}).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// HeroHotVod is one hero hot-vod chip (v11 hero_hot_vods {id, name}).
type HeroHotVod struct {
	ID   int64  `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	// Href, when set by the internal page API, overrides the factory-default
	// url_play(id,1,1) address.
	Href string `json:"href,omitempty"`
}

// SuggestChip is one hero suggest chip (v11 k_cfg.hero_suggest {wd, label,
// accent}).
type SuggestChip struct {
	Label  string `json:"label,omitempty"`
	WD     string `json:"wd,omitempty"`
	Accent bool   `json:"accent,omitempty"`
}

// ResumeItem is one continue-watching card (v11 resume_items).
type ResumeItem struct {
	ID   int64  `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	Pic  string `json:"pic,omitempty"`
	// Sid/Nid default to 1 (v11 sid|default(1) / nid|default(1)).
	Sid int `json:"sid,omitempty"`
	Nid int `json:"nid,omitempty"`
	// Ep is the episode label (v11 it.ep); empty derives "第{n}集" from Nid.
	Ep string `json:"ep,omitempty"`
	// Pct is the progress percentage (v11 it.pct).
	Pct int `json:"pct,omitempty"`
	// Position is the resume position in seconds (v11 it.position); 0 means
	// "刚开始".
	Position int `json:"position,omitempty"`
	// Href, when set, overrides the factory-default url_play(id,sid,nid).
	Href string `json:"href,omitempty"`
}

// CalChannel is one week-calendar channel column (v11 cal_channel_cols
// {key, name, more}); Key is one of series/movie/variety/hits or a custom key.
type CalChannel struct {
	Key  string `json:"key,omitempty"`
	Name string `json:"name,omitempty"`
	More string `json:"more,omitempty"`
}

// Section is one home content feed rail (v11 feed_section.twig section).
type Section struct {
	// Order is the data-k-rail-order value: hits / time / score.
	Order string `json:"order,omitempty"`
	// Title is the rail title (v11 T.t('sec_*', lang)).
	Title string `json:"title,omitempty"`
	// Sub is the rail subtitle (v11 T.t('sec_*_sub', lang)).
	Sub string `json:"sub,omitempty"`
	// TypeID is the rail category id (v11 section_tids; a single id, or a CSV
	// for the watching rail). Empty means "whole site, no tid filter".
	TypeID string `json:"type_id,omitempty"`
	// Type is the rail type-name fallback for the see-more dialog when TypeID
	// is empty (v11 data-k-sm-type: "tv"/"movie"/"variety").
	Type string `json:"type,omitempty"`
	// Watching marks the "大家都在看" rail (v11 vods_hits). Only this rail's
	// data-k-rail-more depends solely on card count; the five content rails
	// (cn/kr/movie/hot_movie/us) additionally require a positive TypeID.
	Watching bool `json:"watching,omitempty"`
	// Items are the first-screen cards (≤8 rendered, v11 slice(0, _rail_per)).
	Items []Item `json:"items,omitempty"`
}

// Item is one feed-rail content card (v11 feed_section.twig, fed by the GET
// /api/vods list-item shape; name/remarks/area are resolved strings).
type Item struct {
	ID           int64  `json:"id,omitempty"`
	Name         string `json:"name,omitempty"`
	Pic          string `json:"pic,omitempty"`
	PicThumb     string `json:"pic_thumb,omitempty"`
	Remarks      string `json:"remarks,omitempty"`
	Year         int    `json:"year,omitempty"`
	Area         string `json:"area,omitempty"`
	VipExclusive int    `json:"type_is_vip_exclusive,omitempty"`
	PointsPlay   int    `json:"vod_points_play,omitempty"`
	Points       int    `json:"vod_points,omitempty"`
	Hits         string `json:"hits,omitempty"`
	Href         string `json:"href,omitempty"`
}

// FriendLink is one friend link (v11 friend_links).
type FriendLink struct {
	Name string `json:"name,omitempty"`
	URL  string `json:"url,omitempty"`
	Logo string `json:"logo,omitempty"`
	// Type 1 renders a logo link instead of a text link (v11 l.type == 1).
	Type int `json:"type,omitempty"`
}

// ChanCategory is one bottom channel-category row (v11 chans_categories).
type ChanCategory struct {
	ID       int64       `json:"id"`
	Name     string      `json:"name"`
	Mid      int64       `json:"mid,omitempty"`
	Children []ChanChild `json:"children,omitempty"`
}

// ChanChild is one nested category (v11 chans_categories[].children).
type ChanChild struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Mid  int64  `json:"mid,omitempty"`
}

// Render executes the kanju homepage template into w.
func Render(w io.Writer, p Page) error {
	return pageTmpl.Execute(w, p)
}

// LangOr returns the <html lang>, defaulting to DefaultLang.
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// DocumentTitle returns the document <title> (v11 block title = site.name).
// Title wins, then SiteName.
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	return p.SiteName
}

// BrandLabelOr returns the hero brand label, defaulting to DefaultBrandLabel.
func (p Page) BrandLabelOr() string {
	if p.BrandLabel != "" {
		return p.BrandLabel
	}
	return DefaultBrandLabel
}

// SiteDomainOr returns the brand domain, defaulting to DefaultBrandDomain.
func (p Page) SiteDomainOr() string {
	if p.SiteDomain != "" {
		return p.SiteDomain
	}
	return DefaultBrandDomain
}

// SearchPlaceholderOr returns the composer placeholder.
func (p Page) SearchPlaceholderOr() string {
	if p.SearchPlaceholder != "" {
		return p.SearchPlaceholder
	}
	return DefaultSearchPlaceholder
}

// SearchBaseOr returns the suggest-chip search base.
func (p Page) SearchBaseOr() string {
	if p.SearchBase != "" {
		return p.SearchBase
	}
	return DefaultSearchBase
}

// EmptyTextOr returns the rail empty-state placeholder.
func (p Page) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return DefaultEmptyText
}

// EndTextOr returns the bottom end-of-list hint.
func (p Page) EndTextOr() string {
	if p.EndText != "" {
		return p.EndText
	}
	return DefaultEndText
}

// Placeholder returns the built-in placeholder poster asset URL (v11 asset()).
func (p Page) Placeholder() string { return PlaceholderPoster }

// HeroHotVodsLimited returns the hero hot-vod chips truncated to the v11
// ceiling (slice(0, 12)).
func (p Page) HeroHotVodsLimited() []HeroHotVod {
	if len(p.HeroHotVods) <= HeroHotVodsLimit {
		return p.HeroHotVods
	}
	return p.HeroHotVods[:HeroHotVodsLimit]
}

// ResumeItemsLimited returns the continue-watching cards truncated to the v11
// ceiling (slice(0, 6)).
func (p Page) ResumeItemsLimited() []ResumeItem {
	if len(p.ResumeItems) <= ResumeItemsLimit {
		return p.ResumeItems
	}
	return p.ResumeItems[:ResumeItemsLimit]
}

// now returns the reference clock for the week calendar.
func (p Page) now() time.Time {
	if !p.Now.IsZero() {
		return p.Now
	}
	return time.Now()
}

// DayUnit returns the calendar day-unit suffix ("日") for CJK languages,
// matching v11 watch_calendar.twig _dayUnitLangs, else "".
func (p Page) DayUnit() string {
	switch p.LangOr() {
	case "zh-Hans", "zh-Hant", "ja", "ko":
		return "日"
	default:
		return ""
	}
}

// WeekDay is one day cell of the week calendar (v11 watch_calendar.twig).
type WeekDay struct {
	// Date is the Y-m-d date (v11 _d|date('Y-m-d')).
	Date string
	// DOW is the weekday label (v11 T.t('week_*', lang)).
	DOW string
	// Day is the day-of-month number (v11 _d|date('j')).
	Day int
	// IsToday marks the current day (v11 data-today).
	IsToday bool
}

// dayDOWLabels are the v11 zh-Hans weekday labels (week_mon..week_sun).
var dayDOWLabels = []string{"周一", "周二", "周三", "周四", "周五", "周六", "周日"}

// WeekDays returns the seven day cells of the current week (Monday..Sunday),
// computed from p.Now (or time.Now()).
func (p Page) WeekDays() []WeekDay {
	now := p.now()
	monday := weekMonday(now)
	today := now.Format("2006-01-02")
	days := make([]WeekDay, 0, 7)
	for i := 0; i < 7; i++ {
		d := monday.AddDate(0, 0, i)
		date := d.Format("2006-01-02")
		days = append(days, WeekDay{
			Date:    date,
			DOW:     dayDOWLabels[i],
			Day:     d.Day(),
			IsToday: date == today,
		})
	}
	return days
}

// WeekRange returns the "n月j日 – n月j日" range label of the current week
// (v11 _monday|date('n月j日') – _sunday|date('n月j日')).
func (p Page) WeekRange() string {
	now := p.now()
	monday := weekMonday(now)
	sunday := monday.AddDate(0, 0, 6)
	return monday.Format("1月2日") + " – " + sunday.Format("1月2日")
}

// weekMonday returns the Monday (00:00 local) of the week containing t. It
// constructs a date-only value in t's location so the result is stable across
// timezones (unlike Truncate(24h), which aligns to UTC midnight).
func weekMonday(t time.Time) time.Time {
	offset := (int(t.Weekday()) + 6) % 7 // days since Monday
	d := t.AddDate(0, 0, -offset)
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, d.Location())
}

// calColName returns the v11 calendar-channel display name: standard keys are
// overridden by T.t('cal_col_'~key, 'zh-Hans'), custom keys keep their name.
func calColName(key, fallback string) string {
	switch key {
	case "series":
		return "电视剧"
	case "movie":
		return "电影"
	case "variety":
		return "综艺"
	case "hits":
		return "热播"
	default:
		return fallback
	}
}

// CalChannelsOr returns the calendar channel columns, falling back to the v11
// factory defaults (电视剧/电影/综艺/热播) and applying the v11 name override
// for standard keys.
func (p Page) CalChannelsOr() []CalChannel {
	if len(p.CalChannels) > 0 {
		out := make([]CalChannel, 0, len(p.CalChannels))
		for _, c := range p.CalChannels {
			c.Name = calColName(c.Key, c.Name)
			out = append(out, c)
		}
		return out
	}
	return []CalChannel{
		{Key: "series", Name: "电视剧", More: "/type/tv.html"},
		{Key: "movie", Name: "电影", More: "/type/movie.html"},
		{Key: "variety", Name: "综艺", More: "/type/variety.html"},
		{Key: "hits", Name: "热播", More: "/vod"},
	}
}

// CalChannelsJSON returns the data-k-cal-channels payload (v11
// _cols|json_encode): the resolved columns {key, name, more}, HTML-escaped by
// html/template at the attribute boundary.
func (p Page) CalChannelsJSON() string {
	cols := p.CalChannelsOr()
	type col struct {
		Key  string `json:"key"`
		Name string `json:"name"`
		More string `json:"more"`
	}
	out := make([]col, 0, len(cols))
	for _, c := range cols {
		out = append(out, col{Key: c.Key, Name: c.Name, More: c.More})
	}
	b, _ := json.Marshal(out)
	return string(b)
}

// ChansJSON returns the data-k-chans JSON payload (v11 chans_categories mapped
// to {id,name,mid,children} with mid defaulting to 1, then json_encode + e).
func (p Page) ChansJSON() string {
	if len(p.ChansCategories) == 0 {
		return "[]"
	}
	type child struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
		Mid  int64  `json:"mid"`
	}
	type cat struct {
		ID       int64   `json:"id"`
		Name     string  `json:"name"`
		Mid      int64   `json:"mid"`
		Children []child `json:"children"`
	}
	out := make([]cat, 0, len(p.ChansCategories))
	for _, c := range p.ChansCategories {
		mid := c.Mid
		if mid <= 0 {
			mid = 1
		}
		children := make([]child, 0, len(c.Children))
		for _, ch := range c.Children {
			cm := ch.Mid
			if cm <= 0 {
				cm = 1
			}
			children = append(children, child{ID: ch.ID, Name: ch.Name, Mid: cm})
		}
		out = append(out, cat{ID: c.ID, Name: c.Name, Mid: mid, Children: children})
	}
	b, _ := json.Marshal(out)
	return string(b)
}

// ChansExcludeJSON returns the data-k-chans-exclude JSON payload.
func (p Page) ChansExcludeJSON() string {
	if len(p.ChansExcludeIDs) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(p.ChansExcludeIDs)
	return string(b)
}

// HrefOr returns the hot-vod chip target: Href, else url_play(id,1,1).
func (v HeroHotVod) HrefOr() string {
	if v.Href != "" {
		return v.Href
	}
	if v.ID > 0 {
		return DefaultPlayURL(v.ID)
	}
	return "#"
}

// HrefOr returns the suggest-chip target: base + url_encode(wd).
func (s SuggestChip) HrefOr(base string) string {
	if base == "" {
		base = DefaultSearchBase
	}
	return base + url.QueryEscape(s.WD)
}

// SidOr returns the resume source id, defaulting to 1.
func (r ResumeItem) SidOr() int {
	if r.Sid > 0 {
		return r.Sid
	}
	return 1
}

// NidOr returns the resume episode id, defaulting to 1.
func (r ResumeItem) NidOr() int {
	if r.Nid > 0 {
		return r.Nid
	}
	return 1
}

// EpOr returns the episode label; empty derives "第{n}集" from Nid.
func (r ResumeItem) EpOr() string {
	if r.Ep != "" {
		return r.Ep
	}
	if r.NidOr() > 0 {
		return "第" + strconv.Itoa(r.NidOr()) + "集"
	}
	return ""
}

// TimeLabel returns the resume position label (v11 mm:ss or "刚开始").
func (r ResumeItem) TimeLabel() string {
	if r.Position <= 0 {
		return "刚开始"
	}
	mm := r.Position / 60
	ss := r.Position % 60
	return strconv.Itoa(mm) + ":" + pad2(ss)
}

func pad2(v int) string {
	if v < 10 {
		return "0" + strconv.Itoa(v)
	}
	return strconv.Itoa(v)
}

// HrefOr returns the resume card target: Href, else url_play(id,sid,nid), else
// "#".
func (r ResumeItem) HrefOr() string {
	if r.Href != "" {
		return r.Href
	}
	if r.ID > 0 {
		return "/play/" + strconv.FormatInt(r.ID, 10) + "/" +
			strconv.Itoa(r.SidOr()) + "/" + strconv.Itoa(r.NidOr()) + ".html"
	}
	return "#"
}

// positiveTID reports whether the rail carries a positive single category id
// (v11 _tids.<key>|default(0) > 0). The watching rail's CSV tids are not a
// single positive id, so its "more" flag is driven by Watching instead.
func (s Section) positiveTID() bool {
	t := strings.TrimSpace(s.TypeID)
	if t == "" {
		return false
	}
	n, err := strconv.ParseInt(t, 10, 64)
	return err == nil && n > 0
}

// More returns the data-k-rail-more value ("1" when the rail has a full page
// and can fetch more, else "0"). The watching rail depends only on card count;
// the five content rails (cn/kr/movie/hot_movie/us) additionally require a
// positive TypeID (v11: (_tids.<key> > 0 and len >= _rail_per)).
func (s Section) More() string {
	if len(s.Items) < DefaultRailPer {
		return "0"
	}
	if s.Watching || s.positiveTID() {
		return "1"
	}
	return "0"
}

// LimitedItems returns the feed-rail cards truncated to the v11 rail ceiling
// (slice(0, _rail_per)).
func (s Section) LimitedItems() []Item {
	if len(s.Items) <= DefaultRailPer {
		return s.Items
	}
	return s.Items[:DefaultRailPer]
}

// DisplayName returns the resolved card title (v11 _title).
func (it Item) DisplayName() string { return it.Name }

// Poster returns Pic or PicThumb (v11 _pic).
func (it Item) Poster() string {
	if it.Pic != "" {
		return it.Pic
	}
	return it.PicThumb
}

// Badge returns the card badge (v11 _badge = remarks).
func (it Item) Badge() string { return it.Remarks }

// CardHref returns the card target (v11: it.href, else url_play(id,1,1), else
// "#").
func (it Item) CardHref() string {
	if it.Href != "" {
		return it.Href
	}
	if it.ID > 0 {
		return DefaultPlayURL(it.ID)
	}
	return "#"
}

// Meta returns the card meta line (v11 _meta: year · area, else badge).
func (it Item) Meta() string {
	switch {
	case it.Year != 0 && it.Area != "":
		return strconv.Itoa(it.Year) + " · " + it.Area
	case it.Year != 0:
		return strconv.Itoa(it.Year)
	case it.Area != "":
		return it.Area
	default:
		return it.Badge()
	}
}

// HasVip reports the vip-exclusive lock (v11 type_is_vip_exclusive).
func (it Item) HasVip() bool { return it.VipExclusive != 0 }

// CoinPrice returns the displayed coin price (v11: vod_points_play fallback
// vod_points).
func (it Item) CoinPrice() int {
	if it.PointsPlay != 0 {
		return it.PointsPlay
	}
	return it.Points
}

// HasLock reports whether any lock badge renders (vip or coins).
func (it Item) HasLock() bool { return it.HasVip() || it.CoinPrice() > 0 }

// HrefOr returns the friend-link target, sanitizing to allowed schemes
// (http(s)://, //, /) and falling back to "#" (v11 _lu matches).
func (l FriendLink) HrefOr() string {
	u := strings.TrimSpace(l.URL)
	if u == "" {
		return "#"
	}
	lower := strings.ToLower(u)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "//") || strings.HasPrefix(u, "/") {
		return u
	}
	return "#"
}

// LogoOr returns the trimmed logo URL (v11 _lo = trim|img_url); the img_url
// resolution is supplied by the internal page API (待联调), so only trimming
// is applied here.
func (l FriendLink) LogoOr() string { return strings.TrimSpace(l.Logo) }

// HasLogo reports whether the link renders a logo image (v11 type==1 && logo;
// whitespace-only logo counts as no logo).
func (l FriendLink) HasLogo() bool { return l.Type == 1 && l.LogoOr() != "" }

// DefaultPlayURL returns the factory-default url_rule.play address for
// sid=1/nid=1: /play/{id}/1/1.html.
func DefaultPlayURL(id int64) string {
	return "/play/" + strconv.FormatInt(id, 10) + "/1/1.html"
}
