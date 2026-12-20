// Package topicdetail renders the default theme's 专题详情 (topic detail) page
// (GET /topic/{id} and GET /:lang/topic/{id}, v11 Topic::show,
// theme/default/html/topic/detail.twig) as a server-side, JavaScript-free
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
// Faithful to v11 (theme/default/html/topic/detail.twig): the first screen —
// the document title ((topic.seo_title ?: topic.name) + "_" + seos.topicd_name
// + " - " + site.name), the SEO description/keywords (topic.seo_des/seo_key
// falling back to seos.topicd_des/topicd_key), the canonical + hreflang
// alternates, the Open Graph / Twitter Card meta (og:type=article), the hero
// (cover, scrim, appbar with inert back button + title, the 合集 badge), the h1
// title + subtitle, the 合集：N个影片 meta line, the 简介 blurb (em_replace),
// the stats row (hits/up/fav with eye/heart/star icons), the 正文 rich content,
// the 该专题包含的影片 vod/art grid with per-item links and the empty state
// (暂无), and the hidden hit-counter spans (hits/hits_day/hits_week/hits_month)
// — is fully server-rendered and readable without JavaScript.
//
// The theme's interactive behaviour (the appbar back button binding, the
// 点赞/收藏 stat links, the lazy-load image swap, the pager jump, the ads and
// friend-link widgets) is progressive enhancement driven by JavaScript or a
// separate widget slice and is intentionally inert/absent here. The v11
// `javascript:;` no-op stat links are neutralized to "#" and their JS hooks
// (.js-topic-stat-up/.js-topic-stat-fav/.digg_link/.mac_ulog) are preserved as
// inert attributes.
//
// Two deliberate, documented divergences from v11:
//
//  1. JSON-LD structured data (SocialMeta's schema.org CollectionPage) is
//     intentionally omitted: D05 domain note H.3 marks whether structured data
//     must land this round as a pending author decision. The Open Graph /
//     Twitter Card meta tags are still rendered (og:type=article).
//
//  2. The rich 正文 (topic.content) is rendered as escaped plain text, not the
//     v11 `topic.content|content_img_url|raw` raw-HTML output. This matches the
//     established convention of the default vod_detail/live_detail/art_detail
//     slices, which keep the first screen free of admin-authored raw HTML.
//
// URL generation is owned by the D05 url_rule service in the server module
// (server/service/ssr/urlrule), which this standalone ssr module cannot import:
// the page canonical arrives pre-resolved, and the per-item links fall back to
// the factory url_rule defaults (url_vod /vod/{id}.html, url_art
// /art/{id}.html, url_play /play/{id}/1/1.html) when the internal page API
// supplies no pre-resolved URL. The poster/image URLs (img_url) and the lazy
// placeholder (install_path) are likewise pre-resolved by the integrator.
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template; unsafe URL schemes are neutralized in href/src
// attributes (javascript: becomes #ZgotmplZ). The v11 blurb filter
// `blurb|em_replace` (not |raw, so its <img> output is auto-escaped) is
// reproduced: BlurbText applies the [em:N] → <img> substitution and the
// template emits it as escaped text, so a blurb emoji marker never becomes a
// live <img> element.
//
// The model re-declares the render-half of the server-side topic detail data
// (server/service/catalog/topic plus TopicPublicService::webDetail's topic/
// items/pagination shape) because the SSR module and the server module are
// separate Go modules; the integrator maps that output straight into Page.
package topicdetail

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"regexp"
	"strings"
)

// DefaultLazyImage is the v11 default lazy placeholder
// (`theme('lazy')|default('/theme/default/images/load.gif')`).
const DefaultLazyImage = "/theme/default/images/load.gif"

// URL templates for the factory url_rule defaults (urlrule.DefaultConfig).
const (
	vodURLFmt  = "/vod/%d.html"
	artURLFmt  = "/art/%d.html"
	playURLFmt = "/play/%d/1/1.html"
)

//go:embed detail.html
var detailFS embed.FS

var detailTmpl = template.Must(template.ParseFS(detailFS, "detail.html"))

// emojiRe matches the v11 em_replace shorthand `[em:N]`, mirroring
// ThemeExtension::emReplace()'s `/\[em:(\d{1,})?\]/` (the digit group is
// optional, so a bare `[em:]` yields a `.gif` src exactly like v11).
var emojiRe = regexp.MustCompile(`\[em:(\d*)\]`)

// emReplace mirrors v11 ThemeExtension::emReplace(): `[em:N]` becomes
// `<img src="/static/images/face/N.gif" border="0"/>`. The v11 `em_replace`
// filter is not marked html-safe, so its output is auto-escaped by Twig; the
// topic detail template applies it without |raw, so BlurbText's <img> markup is
// emitted as escaped text, never as a live element.
func emReplace(s string) string {
	return emojiRe.ReplaceAllString(s, `<img src="/static/images/face/$1.gif" border="0"/>`)
}

// Page is the typed model for the default theme topic detail first screen.
// Every field that reaches the browser is escaped contextually by html/template.
//
// SiteName/Canonical/Robots/Lang/Alternates mirror the shared page.Model shell
// (internal/page); TopicdName/TopicdDes/TopicdKey mirror theme('seos')'s
// topicd_* keys; the detail-specific data lives in Topic and the related items
// in Items + Pagination. The internal page API is expected to populate the
// pre-resolved Canonical, per-item URLs and the img_url-resolved image URLs
// before returning this model.
type Page struct {
	// SiteName is site.name, the document <title> suffix (v11 title block
	// "{{(seo_title ?: name) ~ suffix}} - {{site.name}}").
	SiteName string `json:"site_name,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, also og:url).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternate links (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// TopicdName is seos.topicd_name: the "_" suffix appended to the title base
	// (v11 `_tdn`).
	TopicdName string `json:"topicd_name,omitempty"`
	// TopicdDes is seos.topicd_des: the SEO meta description fallback (v11
	// `topic.seo_des|default(_seos.topicd_des)`).
	TopicdDes string `json:"topicd_des,omitempty"`
	// TopicdKey is seos.topicd_key: the SEO meta keywords fallback (v11
	// `topic.seo_key|default(_seos.topicd_key)`).
	TopicdKey string `json:"topicd_key,omitempty"`

	// Topic is the topic entity rendered on the detail page.
	Topic Topic `json:"topic"`
	// Items are the related content entries (v11 items, the 4D-2 merge result).
	Items []RelatedItem `json:"items,omitempty"`
	// Pagination is the related-content pagination (v11 pagination). The pager
	// markup itself is the separate pagination.twig widget (待联调); this slice
	// carries the data so the internal page API can map it without loss.
	Pagination Pagination `json:"pagination,omitempty"`

	// Playlink is theme('playlink').btn (v11 `_playlink`): when true, vod items
	// link to url_play(id,1,1) instead of url_vod(id).
	Playlink bool `json:"playlink,omitempty"`
	// LazyImage is the lazyload placeholder (v11 theme('lazy'), pre-resolved);
	// empty falls back to DefaultLazyImage.
	LazyImage string `json:"lazy_image,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates item).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Topic is the topic entity rendered on the detail page. It re-declares the
// render-half of TopicPublicService::buildTopic() (PublicTopic) fields the
// first screen needs, plus the live fav count (withLiveCounters).
type Topic struct {
	ID int64 `json:"id"`
	// Name is the title (v11 topic.name), used in <title>, h1 and the appbar.
	Name string `json:"name"`
	// Sub is the subtitle (v11 topic.sub), rendered as <small> after the h1.
	Sub string `json:"sub,omitempty"`
	// Pic is the cover image (v11 topic.pic, img_url-resolved by the integrator).
	Pic string `json:"pic,omitempty"`
	// SeoTitle is the per-topic SEO title (v11 topic.seo_title); the title base
	// falls back to Name when empty.
	SeoTitle string `json:"seo_title,omitempty"`
	// SeoDes is the per-topic SEO description (v11 topic.seo_des); falls back to
	// TopicdDes.
	SeoDes string `json:"seo_des,omitempty"`
	// SeoKey is the per-topic SEO keywords (v11 topic.seo_key); falls back to
	// TopicdKey.
	SeoKey string `json:"seo_key,omitempty"`
	// Blurb is the 简介 text (v11 topic.blurb); BlurbText renders it with the
	// em_replace expansion applied and escaped.
	Blurb string `json:"blurb,omitempty"`
	// Content is the rich 正文 body (v11 topic.content); rendered as escaped
	// plain text (see the package comment divergence note).
	Content string `json:"content,omitempty"`
	// Hits is the view count (v11 topic.hits).
	Hits int64 `json:"hits,omitempty"`
	// Up is the 赞 count (v11 topic.up).
	Up int64 `json:"up,omitempty"`
	// Fav is the 收藏 count (v11 topic.fav).
	Fav int64 `json:"fav,omitempty"`
}

// TitleBase returns the title base: SeoTitle when set, else Name (v11
// `topic.seo_title ?: topic.name`).
func (p Page) TitleBase() string {
	if p.Topic.SeoTitle != "" {
		return p.Topic.SeoTitle
	}
	return p.Topic.Name
}

// DocumentTitle returns the document <title>: the title base, then "_" +
// TopicdName when TopicdName is non-empty, then " - " + SiteName when SiteName
// is non-empty (v11 title block). It never emits a dangling " - " or "_".
func (p Page) DocumentTitle() string {
	t := p.TitleBase()
	if p.TopicdName != "" {
		t += "_" + p.TopicdName
	}
	if p.SiteName != "" {
		t += " - " + p.SiteName
	}
	return t
}

// MetaDescription returns the SEO meta description: SeoDes when set, else
// TopicdDes (v11 `topic.seo_des|default(_seos.topicd_des)`). It may
// be empty (v11 has no blurb fallback for the description meta).
func (p Page) MetaDescription() string {
	if p.Topic.SeoDes != "" {
		return p.Topic.SeoDes
	}
	return p.TopicdDes
}

// MetaKeywords returns the SEO meta keywords: SeoKey when set, else TopicdKey
// (v11 `topic.seo_key|default(_seos.topicd_key)`).
func (p Page) MetaKeywords() string {
	if p.Topic.SeoKey != "" {
		return p.Topic.SeoKey
	}
	return p.TopicdKey
}

// SocialTitle returns the social_meta title (v11 `topic.seo_title ?: topic.name`).
func (p Page) SocialTitle() string {
	return p.TitleBase()
}

// SocialDescription returns the social_meta description (v11
// `_meta_desc ?: topic.blurb`, then SocialMeta::plain strips tags
// and truncates to 150): the meta description when non-empty, else the blurb
// stripped of tags and truncated to 150 runes.
func (p Page) SocialDescription() string {
	if d := p.MetaDescription(); d != "" {
		return d
	}
	return truncateRunes(stripTags(p.Topic.Blurb), 150)
}

// LangOr returns the <html lang>, defaulting to "zh-Hans" (v11 base layout
// `lang|default(site.default_lang)`, factory zh-Hans).
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return "zh-Hans"
}

// LazyImageOr returns the lazyload placeholder, falling back to
// DefaultLazyImage (v11 `theme('lazy')|default('/theme/default/images/load.gif')`).
func (p Page) LazyImageOr() string {
	if p.LazyImage != "" {
		return p.LazyImage
	}
	return DefaultLazyImage
}

// ItemCount returns the number of related content entries (v11
// `items|default([])|length`).
func (p Page) ItemCount() int { return len(p.Items) }

// HasItems reports whether the vod/art grid renders (v11 `items|length > 0`).
func (p Page) HasItems() bool { return len(p.Items) > 0 }

// ItemHref resolves a related-content link (v11 `_href`): the pre-resolved URL
// wins; otherwise a vod item (mid == 1) links to url_play(id,1,1) when
// Playlink is set, else url_vod(id); every other mid (art, mid == 2) links to
// url_art(id). The factory url_rule defaults are applied (urlrule.DefaultConfig).
func (p Page) ItemHref(item RelatedItem) string {
	if item.URL != "" {
		return item.URL
	}
	if item.Mid == 1 {
		if p.Playlink {
			return fmt.Sprintf(playURLFmt, item.ID)
		}
		return fmt.Sprintf(vodURLFmt, item.ID)
	}
	return fmt.Sprintf(artURLFmt, item.ID)
}

// RelatedItem is one related-content entry (v11 items item, the
// PublicTopicRelatedItem shape: mid/id/name/en/pic/hits/updated_at). Mid is 1
// for 影片 (vod) or 2 for 文章 (art).
type RelatedItem struct {
	Mid int8  `json:"mid"`
	ID  int64 `json:"id"`
	// Name is the content title (v11 item.name).
	Name string `json:"name"`
	// En is the url alias (v11 item.en), carried for the wire contract.
	En string `json:"en,omitempty"`
	// Pic is the poster image (v11 item.pic, img_url-resolved).
	Pic string `json:"pic,omitempty"`
	// Hits is the view count (v11 item.hits); the 次观看 sub-line renders only
	// when non-zero.
	Hits int64 `json:"hits,omitempty"`
	// UpdatedAt is the update time (v11 item.updated_at).
	UpdatedAt string `json:"updated_at,omitempty"`
	// URL is the API-resolved item link; empty falls back to ItemHref's factory
	// default.
	URL string `json:"url,omitempty"`
}

// Pagination mirrors v11 pagination {page, limit, total, total_pages}.
type Pagination struct {
	Page       int `json:"page,omitempty"`
	Limit      int `json:"limit,omitempty"`
	Total      int `json:"total,omitempty"`
	TotalPages int `json:"total_pages,omitempty"`
}

// HasPager reports whether the separate pagination.twig widget would render
// (v11 `pagination.total_pages > 1`). The pager markup itself is a separate
// widget slice (待联调) and is intentionally absent from this template.
func (p Page) HasPager() bool { return p.Pagination.TotalPages > 1 }

// BlurbText returns the 简介 text with the v11 em_replace expansion applied
// (v11 `topic.blurb|em_replace`). The <img> produced by em_replace is emitted as
// escaped text by the template (v11 auto-escapes because em_replace is not
// html-safe), so an emoji marker never becomes a live image.
func (t Topic) BlurbText() string { return emReplace(t.Blurb) }

// Render executes the default theme topic detail template into w.
func Render(w io.Writer, p Page) error {
	return detailTmpl.Execute(w, p)
}

// stripTags removes HTML tags from s — a minimal approximation of Twig's
// striptags filter, used only to derive the social_meta description fallback
// from blurb.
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

// truncateRunes truncates s to at most n runes (v11 SocialMeta::plain's
// mb_substr(0, n)), dropping the remainder.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
