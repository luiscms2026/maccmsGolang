package websitedetail

import "strings"

// Props is the typed v11 component.json "props" schema for website_detail.
// ShowIntro is a pointer so that an explicit false is distinguished from
// "unset": the v11 template uses `p.show_intro is defined ? p.show_intro : true`
// (not `|default`), so a designer can turn the intro off while the absent key
// falls back to the default true.
type Props struct {
	// ShowIntro toggles the 网站介绍 panel; nil means unset (default true).
	ShowIntro *bool `json:"show_intro,omitempty"`
}

// boolPtr returns a pointer to v, for building explicit-false props.
func boolPtr(v bool) *bool { return &v }

// DefaultProps returns the effective runtime defaults, mirroring the template's
// `is defined ? : true` chain: show_intro true. This is the same as the
// component.json designer default (component.json props.show_intro.default is
// true), which Schema() reports.
func DefaultProps() Props {
	return Props{ShowIntro: boolPtr(true)}
}

// Normalize applies the render-time default, mirroring the v11 template's
// `is defined ? : true`: a nil show_intro becomes true. It never mutates the
// input.
func (p Props) Normalize() Props {
	out := p
	if out.ShowIntro == nil {
		out.ShowIntro = boolPtr(true)
	}
	return out
}

// Validate performs a strict schema check on the designer-facing props.
// website_detail declares only the show_intro boolean (no enum/range props),
// and the Go type system already guarantees the boolean type, so there is
// nothing left to reject; the method exists for parity with sibling component
// packages and the schema contract.
func (p Props) Validate() error {
	return nil
}

// WebsiteType is the nested obj.type object the template reads for the
// breadcrumb (obj.type.type_name and mac_url_type(obj.type)). Only the field
// template.twig reads is modelled.
type WebsiteType struct {
	// TypeName is type.type_name (the category crumb text and its link).
	TypeName string `json:"type_name,omitempty"`
}

// Website is the current website detail object (obj.*) the template reads.
// Only the fields template.twig reads are modelled; the logo URL is expected
// to be resolved by the SSR/bridge (mac_url_img) through Resolvers.ImgURL.
type Website struct {
	// ID is obj.website_id; 0 means "no website": Render emits nothing (the v11
	// `{% if obj.website_id|default(0) %}` guard).
	ID int64 `json:"id,omitempty"`
	// Logo is obj.website_logo (the raw logo path; preferred over Pic).
	Logo string `json:"logo,omitempty"`
	// Pic is obj.website_pic (the raw cover path; used when Logo is empty).
	Pic string `json:"pic,omitempty"`
	// Name is obj.website_name (the <h1> title, img alt and breadcrumb text).
	Name string `json:"name,omitempty"`
	// Area is obj.website_area (地区 meta row).
	Area string `json:"area,omitempty"`
	// Lang is obj.website_lang (语言 meta row).
	Lang string `json:"lang,omitempty"`
	// Remarks is obj.website_remarks (备注 meta row).
	Remarks string `json:"remarks,omitempty"`
	// Content is obj.website_content — trusted body HTML, emitted verbatim in
	// the 网站介绍 panel (v11 `|raw`).
	Content string `json:"content,omitempty"`
	// Type is obj.type (the nested category object for the breadcrumb).
	Type *WebsiteType `json:"type,omitempty"`
}

// Resolvers bundles the SSR/shared concerns the template delegates to (the v11
// mac_* helpers). A nil Resolvers (or a nil field) means "shared data
// unavailable", in which case the component degrades exactly as the v11
// template does with empty data: the raw image path, an empty type crumb href,
// and the default visit URL.
type Resolvers struct {
	// ImgURL resolves a logo path to a full URL (v11 mac_url_img). nil =
	// return the trimmed value unchanged.
	ImgURL func(string) string
	// TypeURL resolves a category object to its detail URL (v11
	// mac_url_type(obj.type)). nil = empty href (the crumb text still shows).
	TypeURL func(*WebsiteType) string
	// VisitURL resolves the CTA href (v11 mac_url_website_index(obj)). nil =
	// the bare website index base (WebsiteIndexURL).
	VisitURL func(*Website) string
}

// Kit default routes and paths, mirroring the v11 macUrl() static table
// ("website/index" => "/website"), maccms.path and the component_icon.twig
// path_tpl fallback.
const (
	// DefaultHomePath is maccms.path (the home breadcrumb href).
	DefaultHomePath = "/"
	// DefaultWebsiteIndexURL is mac_url('website/index') / the bare
	// mac_url_website_index base.
	DefaultWebsiteIndexURL = "/website"
	// DefaultPathTpl is maccms.path_tpl fallback used to build the icon src
	// (page-builder-components/website_detail/icons/channel-map.svg).
	DefaultPathTpl = "/template/_shared/starter/"
)

// Config is the full render input for website_detail: the designer props, the
// current website object, the resolved breadcrumb/context values (home path,
// website index URL, theme asset base path) and the shared resolvers.
type Config struct {
	Props   Props   `json:"props"`
	Website Website `json:"website"`

	// HomePath is maccms.path (the home breadcrumb href); empty -> "/".
	HomePath string `json:"home_path,omitempty"`
	// WebsiteIndexURL is mac_url('website/index') (the 网址 breadcrumb href and
	// the VisitURL fallback); empty -> "/website".
	WebsiteIndexURL string `json:"website_index_url,omitempty"`
	// PathTpl is maccms.path_tpl (the theme asset base URL); empty ->
	// "/template/_shared/starter/".
	PathTpl string `json:"path_tpl,omitempty"`

	// Resolvers are the shared mac_* helpers.
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults: the effective props, a bare website
// (id 0) and the default routes/paths.
func DefaultConfig() Config {
	return Config{
		Props:           DefaultProps(),
		HomePath:        DefaultHomePath,
		WebsiteIndexURL: DefaultWebsiteIndexURL,
		PathTpl:         DefaultPathTpl,
	}
}

// logoPath mirrors the template's
// `obj.website_logo|default(obj.website_pic|default(”))`: a non-empty
// website_logo wins, then website_pic, then "" (Twig `default` falls back on
// the empty string only).
func logoPath(w Website) string {
	if w.Logo != "" {
		return w.Logo
	}
	return w.Pic
}

// effectiveBool applies the template's `is defined ? value : default` for the
// show_intro toggle.
func effectiveBool(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

// resolveImage mirrors mac_url_img: trim, empty -> "", then hand the value to
// the resolver; a nil resolver returns the trimmed value unchanged.
func resolveImage(src string, r *Resolvers) string {
	src = strings.TrimSpace(src)
	if src == "" {
		return ""
	}
	if r != nil && r.ImgURL != nil {
		return r.ImgURL(src)
	}
	return src
}

// resolveTypeURL resolves mac_url_type(obj.type) through the resolver; a nil
// resolver (or type) yields an empty href.
func resolveTypeURL(r *Resolvers, t *WebsiteType) string {
	if t == nil || r == nil || r.TypeURL == nil {
		return ""
	}
	return r.TypeURL(t)
}

// resolveVisitURL resolves mac_url_website_index(obj) through the resolver; a
// nil resolver falls back to the bare website index base.
func resolveVisitURL(r *Resolvers, w Website, base string) string {
	if r != nil && r.VisitURL != nil {
		return r.VisitURL(&w)
	}
	return base
}
