// Package mangadetail renders the default theme's 漫画详情 (manga detail) page
// (GET /manga/:id and GET /:lang/manga/:id, v11 Manga::show,
// theme/default/html/manga/detail.twig) as a server-side, JavaScript-free
// first screen.
//
// This package is a self-contained feature slice: it owns the typed detail
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/manga/detail.twig): the first screen —
// the document title (seo_ai.title, else manga.name + " - " + site.name), the
// SEO description/keywords, the canonical + hreflang alternates, the
// content-detail-app hero (cover with lazyload + data-original, the 漫
// placeholder, the chapter-count badge, the poster-class/poster-style from
// mac_type_cover), the h1 title + subtitle, the class+tag chips (split on
// ,/，/、/space and de-duplicated), the 类型/作者/阅读/时间 meta grid, the
// 立即阅读 CTA, the 剧情介绍 blurb, the 最近更新 latest row and the
// server-rendered 播放列表 (table of contents) with per-source tabs and
// chapter links — is fully server-rendered and readable without JavaScript.
// The theme's interactive behaviour (the rating mount, 加入收藏/分享 tools,
// the intro 展开/收起 toggle, the TOC tab switch, the TOC expand/collapse
// button, the marquee, the comment section, the 猜你喜欢 refresh feed, the
// ads and the friend-link widgets) is progressive enhancement driven by
// JavaScript or a separate widget slice and is intentionally inert/absent here
// so the first screen stays readable and navigable without JavaScript.
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template; unsafe URL schemes are neutralized in
// href/src attributes (javascript: becomes #ZgotmplZ). The v11 `javascript:;`
// no-op links (hero/read fallback, tab, fav, refresh) are rendered as "#" in
// this no-JS slice. The v11 blurb filter chain `blurb|filter_html|raw` is
// strip_tags + raw; since filter_html strips all tags, the renderer emits the
// stripped text as escaped plain text (BlurbText).
//
// URL generation is owned by the D05 url_rule service in the server module
// (server/service/ssr/urlrule), which this standalone ssr module cannot
// import: the chapter links arrive pre-resolved (Chapter.URL =
// url_rule.manga_chapter, factory default /manga/{id}/{sid}/{nid}.html) and
// this slice only applies the v11 factory default when a chapter carries no
// URL. The poster class/style (mac_type_cover) is also pre-resolved by the
// integrator into Manga.PosterClass/PosterStyle.
//
// The model re-declares the render-half of the server-side manga detail data
// (server/service/catalog/manga plus D03 type.name, D03 classes+tags and D08
// member access) because the SSR module and the server module are separate Go
// modules; the integrator maps webMangaPage output straight into DetailPage.
package mangadetail

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strings"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/i18n"
)

// DefaultChapterURLFmt is the v11 factory url_rule.manga_chapter template
// (`/manga/{id}/{sid}/{nid}.html`, ConfigService.php). It is only used as the
// chapter-link fallback when the integrator supplies no pre-resolved URL.
const DefaultChapterURLFmt = "/manga/%d/%d/%d.html"

// DefaultLazyImage is the v11 default lazy placeholder
// (`theme('lazy')|default('/theme/default/images/load.gif')`).
const DefaultLazyImage = "/theme/default/images/load.gif"

// RecentIconSrc is the v11 fixed 最近更新 icon asset
// (theme/default/images/content-detail/icon-recent.png).
const RecentIconSrc = "/theme/default/images/content-detail/icon-recent.png"

// DefaultPosterClass is the v11 poster_type_slot fallback class when the type
// cover is absent (mac-poster--v, the vertical default).
const DefaultPosterClass = "mac-poster--v"

//go:embed detail.html
var detailFS embed.FS

var detailTmpl = template.Must(i18n.New("detail.html", "default").ParseFS(detailFS, "detail.html"))

// DetailPage is the typed model for the default theme manga detail first
// screen. Every field that reaches the browser is escaped contextually by
// html/template.
//
// SiteName/Title/Description/Keywords/Canonical/Robots/Lang/DefaultLang/
// Alternates mirror the shared page.Model shell (internal/page) plus the
// language-routing fields of the v11 base layout; the detail-specific data
// lives in Manga. The internal page API is expected to populate Title
// (seo_ai.title), Description (seo_ai.description), Keywords (seo_ai.keywords),
// Canonical and the pre-resolved chapter URLs before returning this model.
type DetailPage struct {
	// SiteName is site.name, the document <title> fallback suffix.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (seo_ai.title, else
	// manga.name + " - " + site.name).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (seo_ai.description, else
	// manga.blurb|striptags|slice(0,150)).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords from seo_ai.keywords. v11 manga detail
	// renders it as an extra <meta name="keywords"> when present, alongside the
	// manga tags keywords meta (see Manga.TagsCSV) — reproduced faithfully.
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the active URL language (v11 $activeLang). Empty means the
	// default language; a non-empty Lang drives data-lang-routed.
	Lang string `json:"lang,omitempty"`
	// DefaultLang is site.default_lang, the <html lang> fallback when Lang is
	// empty (v11 base layout `lang|default(site.default_lang)`).
	DefaultLang string `json:"default_lang,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates, built by
	// Manga::show from the translated languages).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Manga is the manga entity rendered on the detail page.
	Manga Manga `json:"manga"`
}

// TitleOr returns the resolved document title, falling back to the manga name
// joined with the site name (v11 title block), then the site name alone.
func (p DetailPage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	if p.Manga.Name != "" {
		if p.SiteName != "" {
			return p.Manga.Name + " - " + p.SiteName
		}
		return p.Manga.Name
	}
	return p.SiteName
}

// MetaDescription returns the SEO meta description: the pre-resolved
// Description when set, else the manga blurb stripped of tags and truncated to
// 150 runes (v11 `manga.blurb|striptags|slice(0, 150)`).
func (p DetailPage) MetaDescription() string {
	if p.Description != "" {
		return p.Description
	}
	return truncateRunes(stripTags(p.Manga.Blurb), 150)
}

// LangOr returns the <html lang>, falling back to DefaultLang and then the v11
// default "zh-Hans" (v11 base layout `lang|default(site.default_lang)`).
func (p DetailPage) LangOr() string {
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
func (p DetailPage) HasLangRouted() bool { return p.Lang != "" }

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Manga is the manga entity rendered on the detail page. It re-declares the
// render-half of the server-side manga detail (server/service/catalog/manga)
// plus the public-read enrichments the page needs: TypeName (D03 type.name),
// Classes/Tags (D03 content_class/content_tag names), ChapterSources (D03
// manga_chapter rebuilt into sources), Mtime (formatted) and the D08
// access-restricted flag.
type Manga struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Sub  string `json:"sub,omitempty"`
	Pic  string `json:"pic,omitempty"`
	// TypeID is the manga type id (v11 manga.type_id).
	TypeID int64 `json:"type_id,omitempty"`
	// TypeName is the category display name (v11 type.name).
	TypeName string `json:"type_name,omitempty"`
	Author   string `json:"author,omitempty"`
	Hits     int64  `json:"hits,omitempty"`
	// Mtime is the pre-formatted update time (v11
	// manga.mtime|default(manga.updated_at)).
	Mtime string `json:"mtime,omitempty"`
	// Blurb is the 简介 text; BlurbText renders it with tags stripped (v11
	// `blurb|filter_html`).
	Blurb string `json:"blurb,omitempty"`
	// AccessRestricted is v11 manga.access_restricted: the blurb is replaced by
	// the restricted notice (会员组权限不足 / 需要密码 / 需要积分解锁).
	AccessRestricted bool `json:"access_restricted,omitempty"`
	// Classes is the class-name list (v11 manga.classes).
	Classes []string `json:"classes,omitempty"`
	// Tags is the tag-name list (v11 manga.tags); TagsCSV feeds the keywords
	// meta, TagChips the detail tag row.
	Tags []string `json:"tags,omitempty"`
	// ChapterSources is the per-source chapter list (v11 manga.chapter_sources).
	ChapterSources []ChapterSource `json:"chapter_sources,omitempty"`
	// PosterClass is the pre-resolved poster_type_slot class (v11
	// poster_slot.poster_class(type_id) = mac-poster--h|v). Empty falls back to
	// the vertical default.
	PosterClass string `json:"poster_class,omitempty"`
	// PosterStyle is the pre-resolved poster_type_slot style (v11
	// poster_slot.poster_style(type_id), the --tpl-poster-* CSS variables).
	PosterStyle string `json:"poster_style,omitempty"`
}

// TagsCSV returns the comma-joined tag names (v11 `manga.tags|join(',')`),
// used for the keywords meta.
func (m Manga) TagsCSV() string { return strings.Join(m.Tags, ",") }

// tagSeparators maps the v11 chip separators to a space (v11 `_sep`).
var tagSeparators = strings.NewReplacer(",", " ", "，", " ", "、", " ")

// TagChips returns the 详情标签 chips (v11 content-detail-tags): the class
// names followed by the tag names, each split by the v11 separators (,/，/、/
// space), trimmed and de-duplicated in first-occurrence order.
func (m Manga) TagChips() []string {
	raw := make([]string, 0, len(m.Classes)+len(m.Tags))
	raw = append(raw, m.Classes...)
	raw = append(raw, m.Tags...)

	seen := make(map[string]struct{})
	out := make([]string, 0, len(raw))
	for _, f := range raw {
		for _, t := range strings.Fields(tagSeparators.Replace(f)) {
			t = strings.TrimSpace(t)
			if t == "" {
				continue
			}
			if _, dup := seen[t]; dup {
				continue
			}
			seen[t] = struct{}{}
			out = append(out, t)
		}
	}
	return out
}

// BlurbText returns the 剧情介绍 text with HTML tags stripped (v11
// `manga.blurb|filter_html|raw` = strip_tags + raw). The raw output is plain
// text because filter_html removes every tag, so the renderer emits it as
// escaped plain text.
func (m Manga) BlurbText() string { return stripTags(m.Blurb) }

// AuthorOr returns the author, falling back to the v11 em-dash placeholder
// (v11 `manga.author|trim ? manga.author : '—'`).
func (m Manga) AuthorOr() string {
	if strings.TrimSpace(m.Author) != "" {
		return m.Author
	}
	return "—"
}

// PosterClassOr returns the poster class, falling back to the vertical default
// (v11 poster_type_slot.poster_class default mac-poster--v).
func (m Manga) PosterClassOr() string {
	if m.PosterClass != "" {
		return m.PosterClass
	}
	return DefaultPosterClass
}

// EpTotal returns the total chapter count across all sources (v11 `_ep_total`).
func (m Manga) EpTotal() int {
	total := 0
	for _, src := range m.ChapterSources {
		total += len(src.Chapters)
	}
	return total
}

// HasChapters reports whether the manga has any chapter (v11 `_ep_total > 0`),
// driving the badge, the latest row and the TOC panel.
func (m Manga) HasChapters() bool { return m.EpTotal() > 0 }

// firstChapter returns the first non-empty source's first chapter (sid +
// chapter). v11 takes `_sources|first` then `chapters|first`; scanning past an
// empty first source is a defensive divergence that still yields the same
// result for well-formed sources.
func (m Manga) firstChapter() (int, Chapter, bool) {
	for _, src := range m.ChapterSources {
		if len(src.Chapters) > 0 {
			return src.SID, src.Chapters[0], true
		}
	}
	return 0, Chapter{}, false
}

// lastChapter returns the last non-empty source's last chapter (sid + chapter),
// scanning backwards (v11 `_sources|last` then `chapters|last`, guarded against
// an empty last source).
func (m Manga) lastChapter() (int, Chapter, bool) {
	for i := len(m.ChapterSources) - 1; i >= 0; i-- {
		src := m.ChapterSources[i]
		if len(src.Chapters) > 0 {
			return src.SID, src.Chapters[len(src.Chapters)-1], true
		}
	}
	return 0, Chapter{}, false
}

// HasFirstChapter reports whether the 立即阅读 CTA renders (v11 `_first_ch`).
func (m Manga) HasFirstChapter() bool {
	_, _, ok := m.firstChapter()
	return ok
}

// FirstHref returns the hero/立即阅读 link target: the first chapter's URL,
// else "#" (v11 `javascript:;` neutralized to a no-op anchor in the no-JS first
// screen).
func (m Manga) FirstHref() string {
	sid, ch, ok := m.firstChapter()
	if !ok {
		return "#"
	}
	return ch.Href(m.ID, sid)
}

// LatestHref returns the 最近更新 link target: the last chapter's URL, else "#".
func (m Manga) LatestHref() string {
	sid, ch, ok := m.lastChapter()
	if !ok {
		return "#"
	}
	return ch.Href(m.ID, sid)
}

// LatestName returns the 最近更新 chapter title (v11 `_last_ch.name`), empty
// when the manga has no chapters.
func (m Manga) LatestName() string {
	_, ch, ok := m.lastChapter()
	if !ok {
		return ""
	}
	return ch.Name
}

// ChapterSource is one chapter source (线路) with its chapters (v11
// manga.chapter_sources item: sid, name, chapters).
type ChapterSource struct {
	SID      int       `json:"sid"`
	Name     string    `json:"name"`
	Chapters []Chapter `json:"chapters,omitempty"`
}

// Collapsible reports whether the source's chapter list is collapsible (v11
// `_chapters|length > 6`): more than six chapters render the
// playlist_notfull--collapsible + is-collapsed wrapper and the expand button.
func (s ChapterSource) Collapsible() bool { return len(s.Chapters) > 6 }

// Chapter is one chapter entry (v11 manga.chapter_sources[].chapters item:
// nid, name, url).
type Chapter struct {
	NID  int    `json:"nid"`
	Name string `json:"name"`
	// URL is the pre-resolved chapter link (url_rule.manga_chapter). Empty
	// falls back to the factory default /manga/{id}/{sid}/{nid}.html.
	URL string `json:"url,omitempty"`
}

// Href returns the chapter link target: the pre-resolved URL when set, else the
// factory default url_rule.manga_chapter (/manga/{id}/{sid}/{nid}.html).
func (c Chapter) Href(mangaID int64, sid int) string {
	if c.URL != "" {
		return c.URL
	}
	return fmt.Sprintf(DefaultChapterURLFmt, mangaID, sid, c.NID)
}

// Render executes the default theme manga detail template into w.
func Render(w io.Writer, p DetailPage) error {
	return detailTmpl.Execute(w, p)
}

// stripTags removes HTML tags from s — a minimal approximation of Twig's
// striptags/filter_html filter, used only to derive display text from blurb.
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

// truncateRunes truncates s to at most n runes (v11 `slice(0, n)`), dropping
// the remainder (v11 slice has no ellipsis suffix).
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
