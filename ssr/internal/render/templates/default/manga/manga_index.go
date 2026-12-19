// Package mangaindex renders the default theme 漫画频道首页（`/manga` and
// `/:lang/manga`，v11 `Manga::index()`，default/html/manga/index.twig）as a
// server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. It is not wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route or shared model.
//
// Faithful to v11 (theme/default/html/manga/index.twig): the first screen —
// document shell, the canonical link (fixed literal `/manga` or `/{lang}/manga`
// per `Manga::index`; the hreflang alternates are built from the enabled
// languages and rendered when present), the `<html lang>` (v11
// `lang|default(site.default_lang)` with the `data-lang-routed` marker on a
// language-prefixed request), the channel has no `seo.manga.*` keyword/
// description meta so those are emitted only when the server resolves them),
// the 推荐拼贴 mosaic hero
// (spotlight_items, first group of six), the 分类 chip nav (type_items) or the
// 进入分类筛选 exit link (type_root), the 为你推荐 spotlight pick, the 全网热议
// hot row, the 最近更新 latest row and the 热门排行 rank (hot_items top six) —
// is fully server-rendered. The v11 mosaic carousel (prev/next/dots), the
// spotlight thumb switching and the deferred cover scripts are progressive
// enhancement driven by JavaScript and are intentionally rendered inert here
// so the first screen stays readable and navigable without JavaScript.
//
// The channel home has no pager in v11: Manga::index() never passes pagination,
// so this slice renders no pager. The item URL (url_manga), cover URL
// (img_url/pic), category URL (url_type) and document title (`漫画 - site.name`)
// are all resolved by the server; this package only renders the values it
// receives. The empty state (`暂无漫画，请稍后再来`) renders when the channel
// has no spotlight, no hot and no latest items.
package mangaindex

import (
	"embed"
	"html/template"
	"io"
	"strings"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed manga_index.html
var indexFS embed.FS

var indexTmpl = template.Must(template.ParseFS(indexFS, "manga_index.html"))

// Page is the typed model for the default theme 漫画频道首页 first screen.
// Every field that reaches the browser is escaped contextually by html/template.
type Page struct {
	// SiteName is site.name, the <title> suffix and header brand link text.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11:
	// theme_lang('title_manga', '漫画') - site.name).
	Title string `json:"title,omitempty"`
	// Keywords is the SEO meta keywords. The v11 manga channel home has no
	// keywords meta; this field is only rendered when the server resolves one.
	Keywords string `json:"keywords,omitempty"`
	// Description is the SEO meta description. The v11 manga channel home has
	// no description meta; this field is only rendered when the server
	// resolves one.
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, fixed literal /manga
	// or /{lang}/manga).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the active URL language (v11 $activeLang). Empty means the
	// default language; a non-empty Lang drives the language-prefixed
	// canonical /{lang}/manga and the data-lang-routed marker.
	Lang string `json:"lang,omitempty"`
	// DefaultLang is site.default_lang, the <html lang> fallback when Lang is
	// empty (v11 base layout `lang|default(site.default_lang)`).
	DefaultLang string `json:"default_lang,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates, built by
	// Manga::index for each enabled language).
	Alternates []Alternate `json:"alternates,omitempty"`

	// TypeRoot is the first top-level manga category (v11 type_root, mid = 12).
	// It drives the 进入分类筛选 exit link and the 更多 links; nil means the
	// channel has no type to filter into.
	TypeRoot *TypeLink `json:"type_root,omitempty"`
	// TypeItems are the category chips (v11 type_items, at most 16).
	TypeItems []TypeLink `json:"type_items,omitempty"`
	// SpotlightItems is the 推荐带 (v11 spotlight_items, order hits_month).
	// It drives the mosaic hero (first six) and the 为你推荐 spotlight pick
	// (first seven).
	SpotlightItems []MangaItem `json:"spotlight_items,omitempty"`
	// HotItems is the 热门榜 list (v11 hot_items, order hits_week, ≤10). It
	// drives both the 全网热议 row and the 热门排行 rank (top six).
	HotItems []MangaItem `json:"hot_items,omitempty"`
	// LatestItems is the 最近更新 list (v11 latest_items, order time, ≤12).
	LatestItems []MangaItem `json:"latest_items,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates, built by
// Manga::index for each enabled language: href is the default-language path
// `/manga` or the language-prefixed `/{lang}/manga`).
type Alternate struct {
	// Lang is the alternate language code (v11 alt.lang, e.g. zh-Hans/en/ja).
	Lang string `json:"lang,omitempty"`
	// Href is the alternate URL (v11 alt.href).
	Href string `json:"href,omitempty"`
}

// TypeLink is one category link in the channel nav (v11 type_items/type_root).
// URL is resolved server-side via url_type({en}).
type TypeLink struct {
	// ID is the category id.
	ID int64 `json:"id,omitempty"`
	// En is the category url alias (v11 type.en).
	En string `json:"en,omitempty"`
	// Name is the category display name (v11 type.name).
	Name string `json:"name,omitempty"`
	// URL is the resolved category page link (v11 url_type({en: type.en})).
	URL string `json:"url,omitempty"`
}

// MangaItem is one manga entry. It reuses the shared ssr/internal/page.Item
// model (Title = the manga name, URL = the url_manga link) and adds the fields
// the v11 mosaic/spotlight/row/rank cards need.
type MangaItem struct {
	page.Item
	// ID is the manga id (v11 vo.id / item.id).
	ID int64 `json:"id,omitempty"`
	// Pic is the cover image URL (v11 vo.pic|img_url). Empty means no cover.
	Pic string `json:"pic,omitempty"`
	// Remarks is the status text (v11 vo.remarks, e.g. 完结/连载中).
	Remarks string `json:"remarks,omitempty"`
	// Author is the author (v11 vo.author).
	Author string `json:"author,omitempty"`
	// Sub is the description/summary (v11 vo.sub).
	Sub string `json:"sub,omitempty"`
}

// HasPic reports whether the entry has a cover (v11 pic is empty).
func (m MangaItem) HasPic() bool { return m.Pic != "" }

// HasRemarks reports whether the status text is set.
func (m MangaItem) HasRemarks() bool { return m.Remarks != "" }

// HasAuthor reports whether the author is set.
func (m MangaItem) HasAuthor() bool { return m.Author != "" }

// Tag returns the mosaic tall-card tag text (v11
// `vo.remarks|default(vo.author)`, rendered only when non-empty).
func (m MangaItem) Tag() string {
	if m.Remarks != "" {
		return m.Remarks
	}
	return m.Author
}

// MosaicMeta returns the mosaic tall-card <em> subtitle (v11:
// `vo.sub|striptags|slice(0, 36)` with … when longer, else `vo.author` when
// both author and remarks are set). Empty means no <em> renders.
func (m MangaItem) MosaicMeta() string {
	if m.Sub != "" {
		return truncateRunes(stripTags(m.Sub), 36)
	}
	if m.Author != "" && m.Remarks != "" {
		return m.Author
	}
	return ""
}

// Blurb returns the spotlight pick description (v11
// `vo.sub|striptags|trim|slice(0, 72)` with … when longer). Empty means the
// template falls back to 暂无简介.
func (m MangaItem) Blurb() string {
	s := strings.TrimSpace(stripTags(m.Sub))
	if s == "" {
		return ""
	}
	return truncateRunes(s, 72)
}

// RowMeta returns the mc-row subtitle (v11 `item.author|default('更新中')`).
func (m MangaItem) RowMeta() string {
	if m.Author != "" {
		return m.Author
	}
	return "更新中"
}

// RankMeta returns the mc-rank subtitle (v11
// `item.remarks|default(item.author|default('漫画'))`).
func (m MangaItem) RankMeta() string {
	if m.Remarks != "" {
		return m.Remarks
	}
	if m.Author != "" {
		return m.Author
	}
	return "漫画"
}

// TagsCSV returns the comma-joined remarks,author tag pair (v11
// `[vo.remarks, vo.author]|join(',')`), used for the spotlight thumb data-tags.
func (m MangaItem) TagsCSV() string {
	return strings.Join([]string{m.Remarks, m.Author}, ",")
}

// DocumentTitle returns the document <title>, falling back to the v11
// `漫画 - site.name` shape and finally to the bare heading.
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	if p.SiteName != "" {
		return "漫画 - " + p.SiteName
	}
	return "漫画"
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
	return "zh-Hans"
}

// HasLangRouted reports whether the page is language-prefix routed (v11 base
// layout renders data-lang-routed="1" when lang is non-empty).
func (p Page) HasLangRouted() bool { return p.Lang != "" }

// HasFilterLink reports whether the type_root exit/更多 link renders.
func (p Page) HasFilterLink() bool { return p.TypeRoot != nil }

// HasMosaic reports whether the mosaic hero renders (v11 hero_list non-empty).
func (p Page) HasMosaic() bool { return len(p.SpotlightItems) > 0 }

// HasPick reports whether the 为你推荐 spotlight renders (v11 pick_list non-empty).
func (p Page) HasPick() bool { return len(p.SpotlightItems) > 0 }

// PickItem returns the spotlight pick (v11 pick = pick_list|first). It is only
// meaningful when HasPick() is true.
func (p Page) PickItem() MangaItem {
	if len(p.SpotlightItems) == 0 {
		return MangaItem{}
	}
	return p.SpotlightItems[0]
}

// PickThumbs returns the spotlight thumbnails (v11 pick_list = spotlight
// slice(0,7)). It is empty when there is a single pick (v11 renders thumbs only
// when pick_list length > 1).
func (p Page) PickThumbs() []MangaItem {
	if len(p.SpotlightItems) <= 1 {
		return nil
	}
	n := len(p.SpotlightItems)
	if n > 7 {
		n = 7
	}
	return p.SpotlightItems[:n]
}

// HasPickThumbs reports whether the spotlight thumb strip renders.
func (p Page) HasPickThumbs() bool { return len(p.PickThumbs()) > 1 }

// HasHot reports whether the 全网热议 row renders.
func (p Page) HasHot() bool { return len(p.HotItems) > 0 }

// HasLatest reports whether the 最近更新 row renders.
func (p Page) HasLatest() bool { return len(p.LatestItems) > 0 }

// RankItems returns the 热门排行 entries (v11 hot_items|slice(0, 6)).
func (p Page) RankItems() []MangaItem {
	if len(p.HotItems) == 0 {
		return nil
	}
	n := len(p.HotItems)
	if n > 6 {
		n = 6
	}
	return p.HotItems[:n]
}

// HasRank reports whether the 热门排行 rank renders.
func (p Page) HasRank() bool { return len(p.RankItems()) > 0 }

// RankAt returns the 1-based rank for the rank item at slice index i (v11
// `loop.index` in the rank loop).
func (p Page) RankAt(i int) int { return i + 1 }

// HasEmptyState reports whether the 暂无漫画 empty placeholder renders (v11:
// hot_items empty and hero_list empty and latest_items empty).
func (p Page) HasEmptyState() bool {
	return len(p.HotItems) == 0 && len(p.SpotlightItems) == 0 && len(p.LatestItems) == 0
}

// MosaicCard is one card of the first mosaic group (v11 manga_mosaic_hero).
type MosaicCard struct {
	MangaItem
	// Pos is the 0-based position within the six-card group (v11 loop.index0 % 6).
	Pos int
	// Shape is the card shape: tall (pos 0), md (pos 3) or sm (otherwise).
	Shape string
}

// MosaicCards returns the first mosaic group (at most six spotlight items)
// with the v11 shape mapping applied. The v11 mosaic renders a six-card group
// per screen; the first screen shows the first group only — the remaining
// groups and the carousel nav are JavaScript-driven and absent here.
func (p Page) MosaicCards() []MosaicCard {
	n := len(p.SpotlightItems)
	if n > 6 {
		n = 6
	}
	cards := make([]MosaicCard, 0, n)
	for i := 0; i < n; i++ {
		cards = append(cards, MosaicCard{
			MangaItem: p.SpotlightItems[i],
			Pos:       i,
			Shape:     mosaicShape(i),
		})
	}
	return cards
}

// MosaicTrailingClose reports whether a trailing stack wrapper must be closed
// after the first group (v11: the stack opened at position 1 or 4 is only
// closed by a later card at position 2/5; a partial group ending at position 1
// or 4 needs an explicit close).
func (p Page) MosaicTrailingClose() bool {
	n := len(p.MosaicCards())
	return n == 2 || n == 5
}

// mosaicShape maps a group position to its v11 card shape.
func mosaicShape(pos int) string {
	switch pos {
	case 0:
		return "tall"
	case 3:
		return "md"
	default:
		return "sm"
	}
}

// Render executes the default theme 漫画频道首页 template into w.
func Render(w io.Writer, p Page) error {
	return indexTmpl.Execute(w, p)
}

// stripTags removes HTML tags from s — a minimal approximation of Twig's
// striptags filter, used only to derive display text from sub.
func stripTags(s string) string {
	var b strings.Builder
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

// truncateRunes truncates s to at most n runes (v11 `slice(0, n)`), appending
// "…" when truncated.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
