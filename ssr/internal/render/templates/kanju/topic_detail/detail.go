// Package topic_detail renders the kanju (看剧) theme topic detail page
// (v11 route `GET /topic/{id}` → `Topic::show` → theme/kanju/html/topic/detail.twig)
// as a server-side, JavaScript-free first screen.
//
// Faithful to v11 (theme/kanju/html/topic/detail.twig): the page extends the
// kanju generic detail shell `_generic/detail.twig` with
// `page_title = T.t('topic_detail', lang)` ("专题详情") and a `detail_extra`
// block that renders the "专题内容" (topic_items) grid of the topic's merged
// related content. The controller (app/web/controller/Topic.php:68 `show()`)
// passes `topic` (TopicPublicService::webDetail) plus `items`/`pagination`
// (the merged content_relation + topic_tag related content, paginated by
// `page`/`limit`).
//
// The generic detail body renders only what `_it = topic` provides: cover
// (pic/pic_thumb), name (h1), remarks badge, blurb (falling back to sub) and
// content. Topic carries no `classes`/`class` (its tags live under the `tags`
// key the shell does not read) and no year/area, so the tag chips and the
// year·area meta line are absent — reproduced verbatim, not a silent rewrite.
//
// The related-content card link follows detail.twig's inline URL:
//
//	mid == 2  → url_art(id)     (factory default /art/{id}.html)
//	mid == 12 → url_manga(id)   (factory default /manga/{id}.html)
//	else      → url_play(id,1,1) (factory default /play/{id}/1/1.html)
//
// These are the factory-default url_rule shapes; the internal page API may
// override any card via the optional Href field. The related `pagination` the
// controller passes is not rendered by detail.twig's detail_extra (the first
// screen shows the current page only; pagination is a JS enhancement), so it is
// intentionally not part of this model.
//
// The back bar href in v11 is `javascript:history.back()` (no back_href and no
// book _mod for topic); the no-JS first screen instead renders the server-side
// topic list address `/topic`.
//
// Deliberate, documented divergence from v11: v11 renders `topic.content` via
// `|raw` (trusted stored HTML); the Go renderer escapes it so the no-JS first
// screen cannot inject markup. Every other field is contextually escaped.
package topic_detail

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

//go:embed detail.html
var detailFS embed.FS

var detailTmpl = template.Must(template.ParseFS(detailFS, "detail.html"))

// Defaults mirroring the v11 factory configuration (zh-Hans first).
const (
	// defaultLang is the v11 lang.default factory value.
	defaultLang = "zh-Hans"
	// defaultBarTitle is T.t('topic_detail', 'zh-Hans') — the back-bar title
	// ("专题详情"), also the h1 fallback when the topic name is empty.
	defaultBarTitle = "专题详情"
	// defaultItemsTitle is T.t('topic_items', 'zh-Hans') — the related content
	// section heading ("专题内容").
	defaultItemsTitle = "专题内容"
	// defaultBackHref is the no-JS adaptation of the v11
	// `javascript:history.back()` back target: the topic list page.
	defaultBackHref = "/topic"
	// PlaceholderPoster is the built-in kanju placeholder poster asset path.
	PlaceholderPoster = "/theme/kanju/images/placeholder/poster-1.svg"
)

// Page is the typed model for the kanju topic detail first screen. Every field
// that reaches the browser is escaped contextually by html/template.
type Page struct {
	// SiteName is the site name used as the <title> suffix (v11
	// `{{ _title }} - {{ site.name }}`).
	SiteName string `json:"site_name,omitempty"`
	// Title is an optional resolved document <title> override; when empty the
	// template falls back to "{name} - {site.name}".
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta, resolved from
	// topic.seo_des/blurb/content and the site fallback).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta, resolved from
	// topic.seo_key/tags and the site fallback).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, url_rule.topic).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates for the languages in which the
	// topic has a non-empty name translation (v11 page.alternates from
	// TopicPublicService::translatedLangs).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Topic is the topic entity rendered as the generic detail `_it`.
	Topic Topic `json:"topic"`

	// Items are the merged related content of the topic (v11 `items`, the
	// content_relation + topic_tag merge; each item carries mid/id/name/en/
	// pic/hits/updated_at).
	Items []Item `json:"items,omitempty"`

	// Error is the page-level error message (错误态). When non-empty the page
	// renders a controlled error state instead of the detail body.
	Error string `json:"error,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Topic is the topic entity rendered on the detail page. It carries the fields
// _generic/detail.twig reads: name, pic/pic_thumb, remarks, blurb/sub and
// content. Topic has no classes/class or year/area in this shape, so there are
// no tag/meta fields.
type Topic struct {
	ID   int64  `json:"id"`
	Name string `json:"name,omitempty"`
	Sub  string `json:"sub,omitempty"`
	Pic  string `json:"pic,omitempty"`
	// PicThumb is the cover fallback (v11 _it.pic_thumb).
	PicThumb string `json:"pic_thumb,omitempty"`
	// Remarks is the corner badge (v11 topic.remarks); empty hides the tag.
	Remarks string `json:"remarks,omitempty"`
	// Blurb is the sub-line text, rendered as escaped plain text; Sub is the
	// fallback (v11 `_it.blurb|default(_it.sub)`).
	Blurb string `json:"blurb,omitempty"`
	// Content is the topic body text (v11 topic.content); escaped on render.
	Content string `json:"content,omitempty"`
}

// Item is one related content card (v11 detail.twig detail_extra item, the
// formatRelatedItem shape: mid/id/name/en/pic/hits/updated_at). Mid is the
// content module id (1=vod, 2=art, 12=manga). Href, when set by the internal
// page API, overrides the mid-based factory-default URL.
type Item struct {
	Mid       int    `json:"mid,omitempty"`
	ID        int64  `json:"id,omitempty"`
	Name      string `json:"name,omitempty"`
	En        string `json:"en,omitempty"`
	Pic       string `json:"pic,omitempty"`
	Hits      int64  `json:"hits,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
	Href      string `json:"href,omitempty"`
}

// LangOr returns Lang, falling back to "zh-Hans".
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// NameOrBar returns the topic name, falling back to "专题详情" when empty (v11
// `_title` is the name when non-empty, else the page-bar title).
func (p Page) NameOrBar() string { return p.Topic.Title() }

// DocTitle returns the document <title>: the explicit Title when set, else
// "{name} - {site.name}", else the bare title.
func (p Page) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	t := p.NameOrBar()
	if p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	return t
}

// Poster returns the cover image: Pic, else PicThumb (v11
// `_pic = _it.pic|default(_it.pic_thumb)`).
func (p Page) Poster() string {
	if p.Topic.Pic != "" {
		return p.Topic.Pic
	}
	return p.Topic.PicThumb
}

// BlurbOr returns the sub-line text: Blurb, else Sub (v11
// `_it.blurb|default(_it.sub)`).
func (p Page) BlurbOr() string {
	if p.Topic.Blurb != "" {
		return p.Topic.Blurb
	}
	return p.Topic.Sub
}

// BackHref returns the back-link target (/topic).
func (Page) BackHref() string { return defaultBackHref }

// ItemsTitleOr returns the related-content section heading (topic_items =
// "专题内容").
func (Page) ItemsTitleOr() string { return defaultItemsTitle }

// Title returns the topic display name, falling back to "专题详情".
func (t Topic) Title() string {
	if t.Name != "" {
		return t.Name
	}
	return defaultBarTitle
}

// DisplayName returns the related card title (v11 content_card `_name`).
func (it Item) DisplayName() string { return it.Name }

// Poster returns the related card portrait (v11 `_pic`).
func (it Item) Poster() string { return it.Pic }

// CardHref returns the related-card target following detail.twig's inline URL:
// the API-resolved Href, else the mid-based factory-default address (art/
// manga/play), else "#".
func (it Item) CardHref() string {
	if it.Href != "" {
		return it.Href
	}
	if it.ID <= 0 {
		return "#"
	}
	switch it.Mid {
	case 2:
		return DefaultArtURL(it.ID)
	case 12:
		return DefaultMangaURL(it.ID)
	default:
		return DefaultPlayURL(it.ID)
	}
}

// DefaultArtURL returns the factory-default url_rule.art address: /art/{id}.html.
func DefaultArtURL(id int64) string {
	return "/art/" + strconv.FormatInt(id, 10) + ".html"
}

// DefaultMangaURL returns the factory-default url_rule.manga address:
// /manga/{id}.html.
func DefaultMangaURL(id int64) string {
	return "/manga/" + strconv.FormatInt(id, 10) + ".html"
}

// DefaultPlayURL returns the factory-default url_rule.play address for
// sid=1/nid=1: /play/{id}/1/1.html.
func DefaultPlayURL(id int64) string {
	return "/play/" + strconv.FormatInt(id, 10) + "/1/1.html"
}

// Render executes the kanju topic detail template into w. The language default
// is applied to a local copy so the embedded template can read it directly.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	return detailTmpl.Execute(w, p)
}
