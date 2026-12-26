// Package actor_detail renders the kanju (看剧) theme actor detail page
// (/actor/{id} and /{lang}/actor/{id}) as a server-side, JavaScript-free
// first screen.
//
// Faithful to v11 (theme/kanju/html/actor/detail.twig, which only sets
// page_title = pt_actor_detail and extends _generic/detail.twig): the back
// bar, the cover, the actor name, the remarks tag, the class tags (≤6), the
// area meta line, the blurb and the intro content are all server-rendered. The
// v11 shell's theme toggle, i18n routing, htmx and app scripts are progressive
// enhancement and are intentionally absent here, so the first screen stays
// readable and navigable without JavaScript (05-ssr.md A5's no-JS
// first-screen requirement).
//
// The generic detail template also renders a "相关结果" (ais_related) section
// from a `related` variable; for the actor detail page v11 never passes
// `related` (the controller passes `related_vods`/`roles`, which the kanju
// template does not read), so the related section renders empty. It is still
// modelled here (Related + the content-card component) so the output stays
// faithful to _generic/detail.twig + widget/content_card.twig.
//
// Faithful adaptations for the no-JS first screen:
//   - v11 _generic/detail.twig's back href is `javascript:history.back()`;
//     that requires JavaScript, so the first screen instead renders the
//     server-side actor list address /actor (same adaptation vod_detail makes
//     for /vod).
//   - v11 renders `content` with `|raw`; the SSR renderer treats content as
//     plain text (tags already stripped by the page API) and escapes it, per
//     the shared html/template convention.
//
// 待联调 (pending wiring, 未改动公共文件，需整合人串行接线):
//  1. render.Render 的 embed 通配 (internal/render/render.go 中
//     `//go:embed templates/*.html`) 不递归 templates/kanju/actor_detail/*.html，
//     因此本模板尚未进入受信模板集，render.Render 以 "detail.html" 查不到它。
//  2. 前台内部页面 API 需在 kanju 主题演员详情页命中 "miss" 时返回
//     template: "detail.html"（与 render 的 ParseFS 基名一致）并携带本包
//     DetailPage 的 wire 形状。
//
// 本包测试用与 render 相同的 ParseFS 基名语义加载模板，锁定输出契约；
// 接线完成后即可由 render.Render 直接覆盖到（无需改动本包）。
package actor_detail

import (
	"embed"
	"html/template"
	"io"
	"strconv"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/i18n"
)

//go:embed detail.html
var detailFS embed.FS

// detailTmpl mirrors the future render.Render lookup: ParseFS names the
// template by the file's base name, so "detail.html" is the name the internal
// page API must put in page.Model.Template once the render embed glob includes
// templates/kanju/actor_detail/*.html.
var detailTmpl = template.Must(i18n.New("detail.html", "kanju").ParseFS(detailFS, "detail.html"))

// Defaults mirroring the v11 kanju zh-Hans i18n labels (widget/i18n.twig) and
// the factory url_rule shapes. The page matrix currently only enables zh-Hans,
// so the fixed labels are faithful; a Lang field is still carried on the model
// for the <html lang> attribute.
const (
	// DefaultBarTitle is T.t('pt_actor_detail', 'zh-Hans') — the back-bar
	// title (page_title) the actor detail page always uses.
	DefaultBarTitle = "演员详情"
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultBackLabel is T.t('page_back', 'zh-Hans') — the back link
	// aria-label.
	DefaultBackLabel = "返回"
	// DefaultBackHref is the no-JS adaptation of the v11
	// `javascript:history.back()` back target: the actor list page.
	DefaultBackHref = "/actor"
	// DefaultRelatedTitle is T.t('ais_related', 'zh-Hans') — the related
	// section heading (rendered only when Related is non-empty, which v11
	// never passes for the actor detail page).
	DefaultRelatedTitle = "相关结果"
	// PlaceholderPoster is the built-in kanju placeholder poster asset path
	// used when the actor has no portrait (v11
	// asset('images/placeholder/poster-1.svg')).
	PlaceholderPoster = "/theme/kanju/images/placeholder/poster-1.svg"
)

// DetailPage is the typed model for the kanju theme actor detail first screen.
// Every field that reaches the browser is escaped contextually by
// html/template.
type DetailPage struct {
	BodyHTML template.HTML `json:"-"`
	Routing  *i18n.Routing `json:"-"`
	// Description is the SEO meta description (v11 seo_meta.twig, resolved by
	// the page API from actor.seo_des/blurb/content and the site fallback).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig _sm_key, resolved
	// by the page API from actor tags/seo_key and the site fallback).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL.
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates for the languages in which the
	// actor has a non-empty name translation (v11 page.alternates from
	// ActorPublicService::translatedLangs).
	Alternates []Alternate `json:"alternates,omitempty"`
	// SiteName is the site name used as the document-title suffix.
	SiteName string `json:"site_name,omitempty"`

	// Actor is the actor object (v11 actor from ActorPublicService::webDetail).
	Actor Actor `json:"actor"`
	// Related holds the related-content cards for the "相关结果" section. The
	// v11 actor detail page never passes `related`, so this is empty in the
	// faithful render; it is kept for fidelity to _generic/detail.twig.
	Related []RelatedItem `json:"related,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Actor is the actor content shown on the detail page. It carries the fields
// _generic/detail.twig reads: name, pic, remarks, classes (tags), area (the
// meta line — the actor model has no year field), blurb and content.
type Actor struct {
	ID      int64    `json:"id,omitempty"`
	Name    string   `json:"name"`
	Pic     string   `json:"pic,omitempty"`
	Remarks string   `json:"remarks,omitempty"`
	Tags    []string `json:"tags,omitempty"` // classes (v11 _it.classes), up to 6 rendered
	Area    string   `json:"area,omitempty"` // meta line (v11 _meta, year is absent for actor)
	Blurb   string   `json:"blurb,omitempty"`
	Content string   `json:"content,omitempty"` // plain-text intro (tags already stripped)
}

// RelatedItem is one content card in the "相关结果" section (v11
// widget/content_card.twig fed by a vod list item). Href, when set by the
// internal page API, overrides the factory-default url_play(id,1,1) address.
type RelatedItem struct {
	ID      int64  `json:"id,omitempty"`
	Name    string `json:"name"`
	Pic     string `json:"pic,omitempty"`
	Remarks string `json:"remarks,omitempty"`
	Href    string `json:"href,omitempty"`
	Sub     string `json:"sub,omitempty"`
	Blurb   string `json:"blurb,omitempty"`
	Year    int    `json:"year,omitempty"`
	Area    string `json:"area,omitempty"`
}

// Render executes the kanju actor detail template into w.
func Render(w io.Writer, p DetailPage) error {
	return detailTmpl.Execute(w, p)
}

// DocTitle returns the document title: "{name} - {site_name}" (v11
// `{% block title %}{{ _title }} - {{ site.name }}{% endblock %}`), where the
// heading falls back to the bar title "演员详情" when the actor name is empty.
func (p DetailPage) DocTitle() string {
	name := p.HeadingTitle()
	if p.SiteName != "" {
		return name + " - " + p.SiteName
	}
	return name
}

// HeadingTitle returns the h1/_title text: the actor name, or the bar title
// "演员详情" when the name is empty (v11 _title falls back to _bar).
func (p DetailPage) HeadingTitle() string {
	if p.Actor.Name != "" {
		return p.Actor.Name
	}
	return p.BarTitleOr()
}

// AltText returns the cover image alt text (v11 `_it.name|default(_title)`).
func (p DetailPage) AltText() string {
	if p.Actor.Name != "" {
		return p.Actor.Name
	}
	return p.HeadingTitle()
}

// BarTitleOr returns the back-bar title (always pt_actor_detail = "演员详情").
func (p DetailPage) BarTitleOr() string {
	return i18n.T("kanju", "pt_actor_detail", p.Lang, DefaultBarTitle)
}

// BackLabelOr returns the back link aria-label (page_back).
func (p DetailPage) BackLabelOr() string {
	return i18n.T("kanju", "page_back", p.Lang, DefaultBackLabel)
}

// BackHref returns the back link target, language-prefixed for a non-default
// language (v11 LangPrefixedLinks: /en/actor stays on the en list).
func (p DetailPage) BackHref() string {
	return p.Routing.Prefix(p.Lang) + DefaultBackHref
}

// RelatedTitleOr returns the related section heading (ais_related).
func (p DetailPage) RelatedTitleOr() string {
	return i18n.T("kanju", "ais_related", p.Lang, DefaultRelatedTitle)
}

// LangOr returns Lang, falling back to DefaultLang.
func (p DetailPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// DisplayTags returns up to 6 non-empty class tags (v11 `_tags|slice(0, 6)`).
func (a Actor) DisplayTags() []string {
	out := make([]string, 0, 6)
	for _, t := range a.Tags {
		if t == "" {
			continue
		}
		out = append(out, t)
		if len(out) == 6 {
			break
		}
	}
	return out
}

// Meta returns the meta line. v11 `_meta` joins `[year, area]`; the actor
// model has no year field, so only area contributes.
func (a Actor) Meta() string { return a.Area }

// DisplayName returns the resolved card name (v11 content_card `_name`).
func (it RelatedItem) DisplayName() string { return it.Name }

// Poster returns the card portrait (v11 `_pic`).
func (it RelatedItem) Poster() string { return it.Pic }

// CardHref returns the card target (v11: it.url, else url_play(id,1,1), else
// "#").
func (it RelatedItem) CardHref() string {
	if it.Href != "" {
		return it.Href
	}
	if it.ID > 0 {
		return DefaultPlayURL(it.ID)
	}
	return "#"
}

// Meta returns the card sub-line (v11 `_sub`; when absent or equal to the name,
// derives "year · area" from Year/Area).
func (it RelatedItem) Meta() string {
	sub := it.Sub
	if sub == "" {
		sub = it.Blurb
	}
	if sub != "" && sub != it.Name {
		return sub
	}
	switch {
	case it.Year != 0 && it.Area != "":
		return strconv.Itoa(it.Year) + " · " + it.Area
	case it.Year != 0:
		return strconv.Itoa(it.Year)
	case it.Area != "":
		return it.Area
	default:
		return ""
	}
}

// DefaultPlayURL returns the factory-default url_rule.play address for
// sid=1/nid=1: /play/{id}/1/1.html.
func DefaultPlayURL(id int64) string {
	return "/play/" + strconv.FormatInt(id, 10) + "/1/1.html"
}
