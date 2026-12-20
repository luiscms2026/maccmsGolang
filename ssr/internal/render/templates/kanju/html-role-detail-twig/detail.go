// Package roledetail renders the kanju (看剧) theme role (角色) detail page
// (/role/{id} and /{lang}/role/{id}) as a server-side, JavaScript-free first
// screen.
//
// Faithful to v11 (theme/kanju/html/role/detail.twig, which only sets
// page_title = pt_role_detail and extends _generic/detail.twig): the back bar
// (title "角色详情"), the cover, the role name, the remarks tag and the intro
// content are all server-rendered. The v11 shell's theme toggle, i18n routing,
// htmx and app scripts are progressive enhancement and are intentionally
// absent here, so the first screen stays readable and navigable without
// JavaScript (05-ssr.md A5's no-JS first-screen requirement).
//
// The generic detail template also renders a "相关结果" (ais_related) section
// from a `related` variable; for the role detail page v11 never passes
// `related` (the controller passes `related_roles`, which the kanju template
// does not read), so the related section renders empty. It is still modelled
// here (Related + the content-card component) so the output stays faithful to
// _generic/detail.twig + widget/content_card.twig.
//
// The role entity has no classes/class, year, area, blurb or sub fields, so
// unlike the sibling actor detail page the generic detail template renders no
// tag paragraph, no meta line and no blurb line — only the name, the remarks
// badge and the content block (RolePublicService.php formatListItem +
// buildDetail).
//
// Faithful adaptations for the no-JS first screen:
//   - v11 _generic/detail.twig's back href is `javascript:history.back()`;
//     that requires JavaScript, so the first screen instead renders the
//     server-side role list address /role (same adaptation actor_detail makes
//     for /actor and vod_detail makes for /vod).
//   - v11 renders `content` with `|raw`; the SSR renderer treats content as
//     plain text (tags already stripped by the page API) and escapes it, per
//     the shared html/template convention.
//
// 待联调 (pending wiring, 未改动公共文件，需整合人串行接线):
//  1. render.Render 的 embed 通配 (internal/render/render.go 中
//     `//go:embed templates/*.html`) 不递归 templates/kanju/html-role-detail-twig/*.html，
//     因此本模板尚未进入受信模板集，render.Render 以 "detail.html" 查不到它。
//  2. 前台内部页面 API 需在 kanju 主题角色详情页命中 "miss" 时返回
//     template: "detail.html"（与 render 的 ParseFS 基名一致）并携带本包
//     DetailPage 的 wire 形状。
//
// 本包测试用与 render 相同的 ParseFS 基名语义加载模板，锁定输出契约；
// 接线完成后即可由 render.Render 直接覆盖到（无需改动本包）。
package roledetail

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
// templates/kanju/html-role-detail-twig/*.html.
var detailTmpl = template.Must(template.ParseFS(detailFS, "detail.html"))

// Defaults mirroring the v11 kanju zh-Hans i18n labels (widget/i18n.twig) and
// the factory url_rule shapes. The page matrix currently only enables zh-Hans,
// so the fixed labels are faithful; a Lang field is still carried on the model
// for the <html lang> attribute.
const (
	// DefaultBarTitle is T.t('pt_role_detail', 'zh-Hans') — the back-bar
	// title (page_title) the role detail page always uses.
	DefaultBarTitle = "角色详情"
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultBackLabel is T.t('page_back', 'zh-Hans') — the back link
	// aria-label.
	DefaultBackLabel = "返回"
	// DefaultBackHref is the no-JS adaptation of the v11
	// `javascript:history.back()` back target: the role list page.
	DefaultBackHref = "/role"
	// DefaultRelatedTitle is T.t('ais_related', 'zh-Hans') — the related
	// section heading (rendered only when Related is non-empty, which v11
	// never passes for the role detail page).
	DefaultRelatedTitle = "相关结果"
	// PlaceholderPoster is the built-in kanju placeholder poster asset path
	// used when the role has no portrait (v11
	// asset('images/placeholder/poster-1.svg')).
	PlaceholderPoster = "/theme/kanju/images/placeholder/poster-1.svg"
)

// DetailPage is the typed model for the kanju theme role detail first screen.
// Every field that reaches the browser is escaped contextually by
// html/template.
type DetailPage struct {
	// Description is the SEO meta description (v11 seo_meta.twig, resolved by
	// the page API from the site fallback — the role model has no
	// seo_des/blurb field of its own).
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, resolved through
	// UrlRuleService::build('role', …)).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// SiteName is the site name used as the document-title suffix.
	SiteName string `json:"site_name,omitempty"`

	// Role is the role object (v11 role from RolePublicService::webDetail).
	Role Role `json:"role"`
	// Related holds the related-content cards for the "相关结果" section. The
	// v11 role detail page never passes `related` (it passes `related_roles`,
	// which the kanju template does not read), so this is empty in the
	// faithful render; it is kept for fidelity to _generic/detail.twig.
	Related []RelatedItem `json:"related,omitempty"`
}

// Role is the role content shown on the detail page. It carries the fields
// _generic/detail.twig reads for the role entity: name, pic, remarks and
// content. The role model has no classes/class, year, area, blurb or sub
// fields, so no tag/meta/blurb lines are modelled here.
type Role struct {
	ID      int64  `json:"id,omitempty"`
	Name    string `json:"name"`
	Pic     string `json:"pic,omitempty"`
	Remarks string `json:"remarks,omitempty"`
	Content string `json:"content,omitempty"` // plain-text intro (tags already stripped)
}

// RelatedItem is one content card in the "相关结果" section (v11
// widget/content_card.twig fed by a list item). Href, when set by the internal
// page API, overrides the factory-default url_play(id,1,1) address.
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

// Render executes the kanju role detail template into w.
func Render(w io.Writer, p DetailPage) error {
	return detailTmpl.Execute(w, p)
}

// DocTitle returns the document title: "{name} - {site_name}" (v11
// `{% block title %}{{ _title }} - {{ site.name }}{% endblock %}`), where the
// heading falls back to the bar title "角色详情" when the role name is empty.
func (p DetailPage) DocTitle() string {
	name := p.HeadingTitle()
	if p.SiteName != "" {
		return name + " - " + p.SiteName
	}
	return name
}

// HeadingTitle returns the h1/_title text: the role name, or the bar title
// "角色详情" when the name is empty (v11 _title falls back to _bar).
func (p DetailPage) HeadingTitle() string {
	if p.Role.Name != "" {
		return p.Role.Name
	}
	return DefaultBarTitle
}

// AltText returns the cover image alt text (v11 `_it.name|default(_title)`).
func (p DetailPage) AltText() string {
	if p.Role.Name != "" {
		return p.Role.Name
	}
	return p.HeadingTitle()
}

// BarTitleOr returns the back-bar title (always pt_role_detail = "角色详情").
func (p DetailPage) BarTitleOr() string { return DefaultBarTitle }

// BackLabelOr returns the back link aria-label (page_back).
func (p DetailPage) BackLabelOr() string { return DefaultBackLabel }

// BackHref returns the back link target (/role).
func (p DetailPage) BackHref() string { return DefaultBackHref }

// RelatedTitleOr returns the related section heading (ais_related).
func (p DetailPage) RelatedTitleOr() string { return DefaultRelatedTitle }

// LangOr returns Lang, falling back to DefaultLang.
func (p DetailPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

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
