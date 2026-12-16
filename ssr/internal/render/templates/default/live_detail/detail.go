// Package livedetail renders the default theme's 直播详情 (live detail) page
// as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed detail
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must either
// render through this package directly or the shared renderer must learn to
// dispatch by theme — that wiring is pending integration (待联调).
//
// Faithful to v11 (theme/default/html/live/detail.twig): the first screen
// (title, meta description derived from blurb, the player container with the
// selected line, the 播放线路 buttons, the 选台器 category tabs and the
// same-category channel list) is fully server-rendered. v11's interactive
// behaviour — DPlayer (hls.js/flv.js) instantiation, JS line switching,
// JS category tab switching and the on-load POST /api/lives/{id}/hit — is
// progressive enhancement and is intentionally absent here so the first screen
// stays readable without any <script>.
//
// D5 必做差异 (playback proxy): v11 renders live_url.url (the upstream source
// address) straight into `data-live-url` for DPlayer to connect directly. This
// Go slice renders only the site-internal playback path pre-resolved by the
// internal page API from playback.PlaybackSource.SitePath
// (/api/lives/{id}/play/{sort}, server/service/live/playback/playback.go:184).
// The upstream source URL never appears in this model or its template.
//
// URLs are never built by this package: the channel links arrive pre-resolved
// in the model (url_live(ch.id) is the site's url_rule.live, owned by the
// server's D05 UrlRuleService), and the player address is PlaybackSource.
// SitePath. The document shell fields (Title/Canonical/Alternates/Robots/Lang)
// mirror the shared page.Model shell (internal/page).
package livedetail

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strings"
)

//go:embed detail.html
var detailFS embed.FS

var detailTmpl = template.Must(template.ParseFS(detailFS, "detail.html"))

// DetailPage is the typed model for the default theme live detail first screen.
// Every field that reaches the browser is escaped contextually by html/template.
//
// SiteName/Title/Description/Canonical/Robots/Lang mirror the shared
// page.Model shell (internal/page); the detail-specific data lives in Live,
// LiveCategories and Channels. The internal page API is expected to populate
// Title/Canonical/Alternates, the pre-resolved channel URLs and the
// site-internal playback paths before returning this model.
type DetailPage struct {
	// SiteName is the site.name used as the <title> fallback suffix.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (live.name + " - " + site.name),
	// pre-resolved by the internal page API.
	Title string `json:"title,omitempty"`
	// Description is an optional pre-resolved SEO description; when empty the
	// template derives it from Live.Blurb (v11 `live.blurb|striptags|slice(0,150)`).
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL (built via url_rule.live by D05).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Alternates is the hreflang list. live does not support multiple
	// languages, so it carries at most one entry — the default language —
	// exactly like v11 `page.alternates` (theme-data.md「直播详情页」).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Live is the live channel entity rendered on the detail page. Its URLs
	// carry only site-internal playback paths (PlaybackSource.SitePath).
	Live LiveDetail `json:"live"`

	// LiveCategories is the 选台器 tab list: enabled categories ordered
	// sort ASC, id ASC (v11 categories(), per_page=100).
	LiveCategories []LiveCategory `json:"live_categories,omitempty"`

	// Channels is the 选台器 channel list: same-category channels (≤100,
	// sort DESC, id ASC) with pre-resolved detail URLs.
	Channels []LiveChannel `json:"channels,omitempty"`
}

// Alternate is one hreflang entry in the document head (v11 page.alternates
// item: {lang, href}).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// TitleOr returns the resolved document title, falling back to the live name
// joined with the site name (v11 `{{ live.name }} - {{ site.name }}`), then
// the site name alone.
func (p DetailPage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	if p.Live.Name != "" {
		if p.SiteName != "" {
			return p.Live.Name + " - " + p.SiteName
		}
		return p.Live.Name
	}
	return p.SiteName
}

// MetaDescription returns the SEO meta description: the pre-resolved
// Description when set, else the live blurb stripped of tags and truncated to
// 150 runes (v11 `live.blurb|striptags|slice(0, 150)`).
func (p DetailPage) MetaDescription() string {
	if p.Description != "" {
		return p.Description
	}
	return truncateRunes(stripTags(p.Live.Blurb), 150)
}

// LiveDetail is the live channel entity rendered on the detail page. It mirrors
// the PublicLive shape (server/service/live/public) minus the fields the first
// screen does not render, with one D5 difference: urls carry the site-internal
// playback path instead of the upstream source address.
type LiveDetail struct {
	ID     uint32 `json:"id"`
	CateID uint32 `json:"cate_id"`
	Name   string `json:"name"`
	Sub    string `json:"sub,omitempty"`
	En     string `json:"en,omitempty"`
	Pic    string `json:"pic,omitempty"`
	Blurb  string `json:"blurb,omitempty"`
	// Content is the rich text 详情 body, rendered as escaped plain text.
	Content string `json:"content,omitempty"`

	// URLs are the playback lines ordered by sort ASC. Each entry carries the
	// site-internal playback path (PlaybackSource.SitePath) pre-resolved by
	// the internal page API; the upstream source URL is never present here.
	URLs []LiveURL `json:"urls,omitempty"`
}

// FirstSitePath returns the site-internal playback path of the first line, or
// "" when there are no lines. It is the player's default source (v11 DPlayer
// plays the first line on load).
func (l LiveDetail) FirstSitePath() string {
	if len(l.URLs) == 0 {
		return ""
	}
	return l.URLs[0].SitePath
}

// LineLabel returns the display label for the line at 0-based index i: the
// quality when set, else "线路N" (v11 string_line_n fallback with loop.index,
// which is 1-based).
func (l LiveDetail) LineLabel(i int) string {
	if i >= 0 && i < len(l.URLs) && l.URLs[i].Quality != "" {
		return l.URLs[i].Quality
	}
	return fmt.Sprintf("线路%d", i+1)
}

// LiveURL is one playback line (live_url row) in the detail output. Sort is the
// persisted value kept verbatim. The D5 difference from v11's PublicLiveURL is
// that URL (the upstream source) is replaced by SitePath (the site-internal
// proxy path): the player must never learn the source address.
type LiveURL struct {
	Sort     int    `json:"sort"`
	Quality  string `json:"quality,omitempty"`
	Protocol string `json:"protocol,omitempty"`
	// SitePath is the site-internal playback path (/api/lives/{id}/play/{sort}),
	// pre-resolved from playback.PlaybackSource.SitePath. It is the only
	// address the player sees.
	SitePath string `json:"site_path"`
}

// LiveCategory is one 选台器 category tab (v11 live_categories item: id, name,
// en, pic — the public category shape from GET /api/live-categories).
type LiveCategory struct {
	ID   uint32 `json:"id"`
	Name string `json:"name"`
	En   string `json:"en"`
	Pic  string `json:"pic"`
}

// LiveChannel is one 选台器 channel entry (v11 channels item — the public list
// item shape from GET /api/lives). URL is the pre-resolved channel detail link
// (url_live(ch.id)).
type LiveChannel struct {
	ID   uint32 `json:"id"`
	Name string `json:"name"`
	Pic  string `json:"pic,omitempty"`
	URL  string `json:"url"`
}

// Render executes the default theme live detail template into w.
func Render(w io.Writer, p DetailPage) error {
	return detailTmpl.Execute(w, p)
}

// stripTags removes HTML tags from s — a minimal approximation of Twig's
// striptags filter, used only to derive the meta description from blurb.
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

// truncateRunes truncates s to at most n runes (v11 `slice(0, 150)`).
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
