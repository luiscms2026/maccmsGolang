// Package topic_detail renders the kanju (看剧) theme 专题详情 (topic/collection
// detail) page (/topic/{id} and /{lang}/topic/{id}) as a server-side,
// JavaScript-free first screen.
//
// Faithful to v11 (theme/kanju/html/topic/detail.twig, which only sets
// page_title = T.t('topic_detail', lang) and extends the shared
// _generic/detail.twig, adding a detail_extra block): the back bar, the cover,
// the topic name, the remarks tag, the 简介 blurb (blurb|default(sub)) and the
// 正文 content are all server-rendered, followed by the "专题内容" (topic_items)
// grid of related content cards. The v11 shell's theme toggle, i18n routing,
// htmx and app scripts are progressive enhancement and are intentionally absent
// here, so the first screen stays readable and navigable without JavaScript
// (05-ssr.md A5's no-JS first-screen requirement).
//
// Faithful adaptations for the no-JS first screen:
//   - v11 _generic/detail.twig's back href is `javascript:history.back()`;
//     that requires JavaScript, so the first screen instead renders the
//     server-side topic list address /topic (the same adaptation actor_detail
//     makes for /actor and vod_detail for /vod).
//   - v11 renders `content` with `|raw`; the SSR renderer treats content as
//     plain text (tags already stripped by the page API) and escapes it, per
//     the shared html/template convention.
//
// Two deliberate, documented divergences from v11:
//
//  1. The class tags paragraph is not rendered. _generic/detail.twig derives
//     `_tags` from `_it.classes` (array) or `_it.class` (comma string), but the
//     topic detail body (TopicPublicService::buildTopic) only carries `tags`
//     (the D03 content_tag names) — it never exposes `classes`/`class`. In v11
//     the tags paragraph is therefore empty for the topic detail page and is
//     omitted here too (faithful, not a loss).
//
//  2. URL generation is owned by the D05 url_rule service in the server module
//     (server/service/ssr/urlrule), which this standalone ssr module cannot
//     import. The page canonical arrives pre-resolved, and each related item's
//     link falls back to the factory url_rule defaults exactly like the v11
//     detail_extra block (`_mid == 2 ? url_art : (_mid == 12 ? url_manga :
//     url_play(id,1,1))`): /art/{id}.html for art, /manga/{id}.html for manga,
//     /play/{id}/1/1.html otherwise (vod). A custom url_rule must be supplied
//     by the internal page API through the optional Item.URL field.
//
// 待联调 (pending wiring, 未改动公共文件，需整合人串行接线):
//  1. render.Render 的 embed 通配 (internal/render/render.go 中
//     `//go:embed templates/*.html`) 不递归 templates/kanju/html-topic-detail-twig/*.html，
//     因此本模板尚未进入受信模板集，render.Render 以 "detail.html" 查不到它。
//  2. 前台内部页面 API 需在 kanju 主题专题详情页命中 "miss" 时返回
//     template: "detail.html"（与 render 的 ParseFS 基名一致）并携带本包
//     DetailPage 的 wire 形状。
//
// 本包测试用与 render 相同的 ParseFS 基名语义加载模板，锁定输出契约；
// 接线完成后即可由 render.Render 直接覆盖到（无需改动本包）。
package topic_detail

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

//go:embed detail.html
var detailFS embed.FS

// detailTmpl mirrors the future render.Render lookup: ParseFS names the
// template by the file's base name, so "detail.html" is the name the internal
// page API must put in page.Model.Template once the render embed glob includes
// templates/kanju/html-topic-detail-twig/*.html.
var detailTmpl = template.Must(template.ParseFS(detailFS, "detail.html"))

// Defaults mirroring the v11 kanju zh-Hans i18n labels (widget/i18n.twig) and
// the factory url_rule shapes. The page matrix currently only enables zh-Hans,
// so the fixed labels are faithful; a Lang field is still carried on the model
// for the <html lang> attribute.
const (
	// DefaultBarTitle is T.t('topic_detail', 'zh-Hans') — the back-bar title
	// (page_title) the topic detail page always uses, and the h1 fallback when
	// the topic name is empty (v11 _title falls back to _bar).
	DefaultBarTitle = "专题详情"
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultBackLabel is T.t('page_back', 'zh-Hans') — the back link
	// aria-label.
	DefaultBackLabel = "返回"
	// DefaultBackHref is the no-JS adaptation of the v11
	// `javascript:history.back()` back target: the topic list page.
	DefaultBackHref = "/topic"
	// DefaultItemsTitle is T.t('topic_items', 'zh-Hans') — the "专题内容"
	// section heading (v11 detail_extra block).
	DefaultItemsTitle = "专题内容"
	// PlaceholderPoster is the built-in kanju placeholder poster asset path
	// used when the topic has no cover (v11
	// asset('images/placeholder/poster-1.svg')).
	PlaceholderPoster = "/theme/kanju/images/placeholder/poster-1.svg"
)

// DetailPage is the typed model for the kanju theme topic detail first screen.
// Every field that reaches the browser is escaped contextually by
// html/template.
type DetailPage struct {
	// Description is the SEO meta description (v11 seo_meta.twig, resolved by
	// the page API from topic.seo_des/blurb/content and the site fallback).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig, resolved by the
	// page API from topic.seo_key and the site fallback).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL.
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// SiteName is the site name used as the document-title suffix.
	SiteName string `json:"site_name,omitempty"`

	// Topic is the topic object (v11 topic from TopicPublicService::webDetail).
	Topic Topic `json:"topic"`
	// Items are the related content cards for the "专题内容" section (v11
	// items = webDetail()['related']['items'], the formatRelatedItem shape).
	Items []Item `json:"items,omitempty"`
}

// Topic is the topic content shown on the detail page. It carries the fields
// _generic/detail.twig reads: name, pic/pic_thumb, remarks, blurb/sub and
// content. The class tags (`_it.classes`/`_it.class`) and the year·area meta
// line are not present on the topic detail body (see the package comment), so
// they are not modelled.
type Topic struct {
	ID       int64  `json:"id,omitempty"`
	Name     string `json:"name"`
	Sub      string `json:"sub,omitempty"`
	Pic      string `json:"pic,omitempty"`
	PicThumb string `json:"pic_thumb,omitempty"`
	Remarks  string `json:"remarks,omitempty"`
	Blurb    string `json:"blurb,omitempty"`
	Content  string `json:"content,omitempty"` // plain-text body (tags already stripped)
}

// Item is one related content card in the "专题内容" section (v11
// formatRelatedItem: mid/id/name/en/pic/hits/updated_at, fed to
// widget/content_card.twig with the url pre-merged by the detail_extra block).
// URL, when set by the internal page API, overrides the factory-default
// url_art/url_manga/url_play address derived from Mid.
type Item struct {
	Mid       int8   `json:"mid"`
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	En        string `json:"en,omitempty"`
	Pic       string `json:"pic,omitempty"`
	Hits      int64  `json:"hits,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
	URL       string `json:"url,omitempty"`
}

// Render executes the kanju topic detail template into w.
func Render(w io.Writer, p DetailPage) error {
	return detailTmpl.Execute(w, p)
}

// DocTitle returns the document title: "{name} - {site_name}" (v11
// `{% block title %}{{ _title }} - {{ site.name }}{% endblock %}`), where the
// heading falls back to the bar title "专题详情" when the topic name is empty.
func (p DetailPage) DocTitle() string {
	name := p.HeadingTitle()
	if p.SiteName != "" {
		return name + " - " + p.SiteName
	}
	return name
}

// HeadingTitle returns the h1/_title text: the topic name, or the bar title
// "专题详情" when the name is empty (v11 _title falls back to _bar).
func (p DetailPage) HeadingTitle() string {
	if p.Topic.Name != "" {
		return p.Topic.Name
	}
	return DefaultBarTitle
}

// AltText returns the cover image alt text (v11 `_it.name|default(_title)`).
func (p DetailPage) AltText() string {
	if p.Topic.Name != "" {
		return p.Topic.Name
	}
	return p.HeadingTitle()
}

// BarTitleOr returns the back-bar title (always pt_detail = "专题详情").
func (p DetailPage) BarTitleOr() string { return DefaultBarTitle }

// BackLabelOr returns the back link aria-label (page_back).
func (p DetailPage) BackLabelOr() string { return DefaultBackLabel }

// BackHref returns the back link target (/topic).
func (p DetailPage) BackHref() string { return DefaultBackHref }

// ItemsTitleOr returns the "专题内容" section heading (topic_items).
func (p DetailPage) ItemsTitleOr() string { return DefaultItemsTitle }

// LangOr returns Lang, falling back to DefaultLang.
func (p DetailPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// Poster returns the cover image: Pic, else PicThumb (v11
// `_pic = _it.pic|default(_it.pic_thumb)`).
func (p DetailPage) Poster() string {
	if p.Topic.Pic != "" {
		return p.Topic.Pic
	}
	return p.Topic.PicThumb
}

// BlurbOr returns the 简介 text: Blurb, else Sub (v11
// `_it.blurb|default(_it.sub)`).
func (p DetailPage) BlurbOr() string {
	if p.Topic.Blurb != "" {
		return p.Topic.Blurb
	}
	return p.Topic.Sub
}

// HasItems reports whether the "专题内容" section renders (v11
// `_items|length`).
func (p DetailPage) HasItems() bool { return len(p.Items) > 0 }

// DisplayName returns the resolved card name (v11 content_card `_name`).
func (it Item) DisplayName() string { return it.Name }

// Poster returns the card poster (v11 `_pic`, the only image field on
// formatRelatedItem).
func (it Item) Poster() string { return it.Pic }

// CardHref returns the card target (v11 detail_extra: mid==2 → url_art,
// mid==12 → url_manga, else url_play(id,1,1)); the API-resolved URL wins when
// set, and a missing id yields "#" exactly like content_card.twig.
func (it Item) CardHref() string {
	if it.URL != "" {
		return it.URL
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

// DefaultArtURL returns the factory-default url_rule.art address:
// /art/{id}.html.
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
