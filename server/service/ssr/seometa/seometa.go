// Package seometa implements the `GET /api/seo/meta` service slice (D05):
// SeoMetaService.Meta(path, siteId) and BuildHreflang, plus the pure
// SeoTemplateRenderer (strtr) used to fill the three SEO template buckets.
//
// It mirrors v11's app/common/service/seo/SeoMetaService (阶段 14「SEO、静态
// 化、多域名」计划任务包 14C / 阶段 18W 多站 siteId / 阶段 19 伪静态路由
// 批次四):
//
//   - the page type is classified by UrlRuleService.Parse (the same url_rule
//     config the sitemap builder and 301 targets read), so the canonical path
//     is structurally the same address the sitemap <loc> uses;
//   - the three buckets (home/type/detail) are rendered with a pure strtr()
//     substitution — no template engine, no code execution;
//   - `canonical` is always the bind_type=site main domain (seo.CanonicalDomain),
//     never the request Host, and is omitted rather than guessed when the
//     protocol is untrusted (v11 取舍 3/7 + canonicalScheme);
//   - a bind_type=mobile domain adds one `alternate` with the fixed media
//     query `only screen and (max-width: 640px)`;
//   - hreflang emits one URL per enabled language plus x-default, and nothing
//     for a single-language site or a non-home/type/detail route;
//   - `og` is the fixed four fields {title, description, type:"website",
//     url:canonical}.
//
// All database reads (site fields, content placeholders, domain whitelist,
// site.url) happen through dependency boundaries so the package stays free of
// any database, cache, config-store or HTTP dependency and is testable with
// synthetic providers. The production adapters (GORM/Valkey/ConfigService) and
// the HTTP handler are wired by the integrator, not by this package.
package seometa

import (
	"context"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
)

// Page types for the three SEO template buckets (v11 home/type/detail).
const (
	PageHome   = "home"
	PageType   = "type"
	PageDetail = "detail"
)

// Route types for hreflang eligibility. `other` (an unparseable non-home path
// such as /search) still renders the home template bucket but never emits
// hreflang, mirroring v11 SeoMetaService::buildHreflang's pageType guard.
const (
	RouteHome   = "home"
	RouteType   = "type"
	RouteDetail = "detail"
	RouteOther  = "other"
)

// AlternateMedia is v11's fixed alternate media query (SeoMetaService::meta).
const AlternateMedia = "only screen and (max-width: 640px)"

// Meta is the `GET /api/seo/meta` payload. Canonical is "" when no canonical
// can be trusted (no main domain / content absent / protocol untrusted);
// Alternate and Hreflang are nil (not empty slices) when nothing is emitted.
type Meta struct {
	Title       string
	Description string
	Keywords    string
	Canonical   string
	Alternate   []Alternate
	Hreflang    []Hreflang
	OG          OG
}

// Alternate is one mobile alternate link.
type Alternate struct {
	Domain string
	Href   string
	Media  string
}

// Hreflang is one hreflang link (lang "x-default" for the default entry).
type Hreflang struct {
	Lang string
	Href string
}

// OG is the fixed four-field Open Graph object.
type OG struct {
	Title       string
	Description string
	Type        string
	URL         string
}

// SiteInfo carries the site-level SEO fields loaded for the effective site.
type SiteInfo struct {
	Name        string
	Keywords    string
	Description string
}

// TypeInfo is a status=1 `type` row for a slug: its id (for the canonical
// re-encode under type_id_mode) and name (for the {type_name} placeholder).
type TypeInfo struct {
	ID   int64
	Name string
}

// DetailValues are the detail-page placeholder values ({name}/{type_name}/
// {year}) for one folded content kind.
type DetailValues struct {
	Name     string
	TypeName string
	Year     string
}

// Bucket is one SEO template bucket (title/description/keywords).
type Bucket struct {
	Title       string
	Description string
	Keywords    string
}

// Templates is the three-bucket SEO template config.
type Templates struct {
	Home   Bucket
	Type   Bucket
	Detail Bucket
}

// Langs is the lang scope needed for hreflang: the enabled language tags and
// the default tag.
type Langs struct {
	Enabled []string
	Default string
}

// DefaultTemplates mirrors v11 ConfigService::SCOPES['seo'] factory defaults:
// home `{site_name}`, type `{type_name} - {site_name}`, detail
// `{name} - {site_name}`, with empty description/keywords buckets.
func DefaultTemplates() Templates {
	return Templates{
		Home:   Bucket{Title: "{site_name}"},
		Type:   Bucket{Title: "{type_name} - {site_name}"},
		Detail: Bucket{Title: "{name} - {site_name}"},
	}
}

// URLRule is the url_rule boundary consumed by Meta/BuildHreflang. A
// *urlrule.Service satisfies it.
type URLRule interface {
	Parse(ctx context.Context, path string) (urlrule.Resolved, error)
	Build(ctx context.Context, kind urlrule.Kind, params urlrule.Params) (string, error)
	// ResolveAlias re-encodes a type/detail alias under the kind's id_mode,
	// used to regenerate the canonical path the sitemap builder also uses.
	ResolveAlias(idModeKind urlrule.Kind, id int64, rawAlias string) (string, error)
}

// SiteStore is the site-field boundary. nil siteID means the default site
// (config-level name/keywords/description); a non-nil siteID resolves the
// concrete site. The production adapter owns v11's fallback (a missing
// specific site yields the default-site fields).
type SiteStore interface {
	Site(ctx context.Context, siteID *int64) (SiteInfo, error)
}

// ContentStore is the content-placeholder boundary. The production adapter
// reads the vod/art/manga/actor/role/topic/website/live tables (detail
// placeholders) and the type table (type page), applying v11's
// status/recycled filters.
type ContentStore interface {
	// Type returns the status=1 type row for slug en. found=false means the
	// type does not exist (type_name stays "" and no canonical is emitted).
	Type(ctx context.Context, en string) (TypeInfo, bool, error)
	// Detail returns the placeholder values for a folded detail kind + id.
	// found=false means the entity does not exist or is not publicly
	// reachable (status!=1 / recycled) — placeholders stay "" and no
	// canonical is emitted, never an error (v11 loadDetailValues).
	Detail(ctx context.Context, kind string, id int64) (DetailValues, bool, error)
}

// DomainProvider is the domain/scheme boundary: the ordered enabled domain
// whitelist (for seo.CanonicalDomain/MobileDomain), the normalized site.url
// host, and the raw site.url (for scheme/authority).
type DomainProvider interface {
	Rows(ctx context.Context) ([]seo.DomainRow, error)
	MainDomain(ctx context.Context) (string, error)
	SiteURL(ctx context.Context) (string, error)
}

// Service implements SeoMetaService.
type Service struct {
	urlRule URLRule
	sites   SiteStore
	content ContentStore
	domains DomainProvider
	tmpl    Templates
	langs   Langs
}

// New returns a Service. urlRule is required (a nil urlRule panics on first
// use); the read providers (sites/content/domains) may be nil and behave as
// their safe empty defaults (no site fields, no content, no domain rows), so
// a minimally constructed Service still renders the home bucket instead of
// panicking.
func New(urlRule URLRule, sites SiteStore, content ContentStore, domains DomainProvider, tmpl Templates, langs Langs) *Service {
	return &Service{
		urlRule: urlRule,
		sites:   sites,
		content: content,
		domains: domains,
		tmpl:    tmpl,
		langs:   langs,
	}
}

// route is the classification result for one path.
type route struct {
	routeType string // RouteHome/RouteType/RouteDetail/RouteOther
	kind      urlrule.Kind
	id        int64
	en        string
	// canonicalPath is the canonical path before domain/scheme assembly. For
	// home it is "/" (or "/lang" for a lang-prefixed home); for type/detail it
	// is the url_rule-built form; for other it is the raw path.
	canonicalPath string
}

// bucketType maps a route type to the template bucket (other falls into home).
func bucketType(routeType string) string {
	switch routeType {
	case RouteType:
		return PageType
	case RouteDetail:
		return PageDetail
	default: // RouteHome, RouteOther
		return PageHome
	}
}

// classify runs urlrule.Parse and reduces the result to a route. A Parse miss
// is never an error: it is home (empty or enabled-language path) or other.
func (s *Service) classify(ctx context.Context, path string) (route, error) {
	resolved, err := s.urlRule.Parse(ctx, path)
	if err == nil {
		switch resolved.Kind {
		case urlrule.KindType:
			en, _ := resolved.Params["en"].(string)
			return route{routeType: RouteType, en: en}, nil
		default:
			folded := foldDetailKind(resolved.Kind)
			id, _ := paramInt64(resolved.Params["id"])
			return route{routeType: RouteDetail, kind: folded, id: id}, nil
		}
	}

	trimmed := strings.Trim(path, "/")
	if trimmed == "" || isEnabledLangPath(trimmed, s.langs.Enabled) {
		return route{routeType: RouteHome, canonicalPath: "/" + trimmed}, nil
	}
	return route{routeType: RouteOther, canonicalPath: path}, nil
}

// foldDetailKind mirrors v11 URL_RULE_DETAIL_KIND: play/down carry the video
// and manga_chapter the manga, so their SEO metadata and canonical use the
// vod/manga detail template.
func foldDetailKind(k urlrule.Kind) urlrule.Kind {
	switch k {
	case urlrule.KindPlay, urlrule.KindDown:
		return urlrule.KindVod
	case urlrule.KindMangaChapter:
		return urlrule.KindManga
	default:
		return k
	}
}

// isEnabledLangPath reports whether a single path segment is an enabled
// language tag (v11 parseRoute's home branch).
func isEnabledLangPath(segment string, enabled []string) bool {
	if strings.Contains(segment, "/") {
		return false
	}
	for _, l := range enabled {
		if l == segment {
			return true
		}
	}
	return false
}

// paramInt64 extracts the int64 id Parse leaves in urlrule.Params["id"].
func paramInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case int:
		return int64(x), true
	case int32:
		return int64(x), true
	case uint:
		return int64(x), true
	default:
		return 0, false
	}
}

// Meta renders the SEO metadata for one page path. siteID is the site resolved
// by the upstream DomainResolver (nil for the default site); it is only used
// for site fields, the canonical/mobile domain selection and the scheme
// choice — the raw request Host never enters this method (v11 取舍 3).
//
// A missing detail entity or type yields empty placeholders and no canonical,
// never an error (the negative acceptance). Provider errors are returned
// verbatim for the caller to map to a controlled failure.
func (s *Service) Meta(ctx context.Context, path string, siteID *int64) (Meta, error) {
	r, err := s.classify(ctx, path)
	if err != nil {
		return Meta{}, err
	}

	// Site-level fields.
	var site SiteInfo
	if s.sites != nil {
		site, err = s.sites.Site(ctx, siteID)
		if err != nil {
			return Meta{}, err
		}
	}
	values := map[string]string{
		"site_name":   site.Name,
		"keywords":    site.Keywords,
		"description": site.Description,
		"name":        "",
		"type_name":   "",
		"year":        "",
	}

	// Content placeholders + canonical path (both are "found" gated so an
	// absent entity leaves the placeholders empty and the canonical omitted).
	canonicalPath := r.canonicalPath
	switch r.routeType {
	case RouteType:
		canonicalPath, err = s.typeCanonicalPath(ctx, r.en, values)
		if err != nil {
			return Meta{}, err
		}
	case RouteDetail:
		canonicalPath, err = s.detailCanonicalPath(ctx, r.kind, r.id, values)
		if err != nil {
			return Meta{}, err
		}
	}

	bucket := bucketType(r.routeType)
	title := RenderTemplate(s.tmpl.bucket(bucket).Title, values)
	description := RenderTemplate(s.tmpl.bucket(bucket).Description, values)
	keywords := RenderTemplate(s.tmpl.bucket(bucket).Keywords, values)

	// Domain resolution.
	var rows []seo.DomainRow
	var mainDomain, siteURL string
	if s.domains != nil {
		if rows, err = s.domains.Rows(ctx); err != nil {
			return Meta{}, err
		}
		if mainDomain, err = s.domains.MainDomain(ctx); err != nil {
			return Meta{}, err
		}
		if siteURL, err = s.domains.SiteURL(ctx); err != nil {
			return Meta{}, err
		}
	}

	canonicalDomain := seo.CanonicalDomain(rows, mainDomain, siteID)

	canonical := ""
	if canonicalDomain != "" && canonicalPath != "" {
		scheme := canonicalSchemeFor(siteURL, mainDomain, canonicalDomain, siteID)
		if scheme != "" {
			canonical = scheme + "://" + AuthorityFor(siteURL, mainDomain, canonicalDomain) + canonicalPath
		}
	}

	var alternate []Alternate
	if mobileDomain := seo.MobileDomain(rows, siteID); mobileDomain != "" && canonicalPath != "" {
		alternate = []Alternate{{
			Domain: mobileDomain,
			Href:   BestEffortScheme(siteURL) + "://" + mobileDomain + canonicalPath,
			Media:  AlternateMedia,
		}}
	}

	hreflang, err := s.BuildHreflang(ctx, r.routeType, canonical, canonicalDomain, canonicalPath, siteID)
	if err != nil {
		return Meta{}, err
	}

	return Meta{
		Title:       title,
		Description: description,
		Keywords:    keywords,
		Canonical:   canonical,
		Alternate:   alternate,
		Hreflang:    hreflang,
		OG: OG{
			Title:       title,
			Description: description,
			Type:        "website",
			URL:         canonical,
		},
	}, nil
}

// typeCanonicalPath resolves the type page: it fills {type_name} and, when the
// type exists, regenerates the canonical path through the current
// type_id_mode (the same re-encode the sitemap builder applies).
func (s *Service) typeCanonicalPath(ctx context.Context, en string, values map[string]string) (string, error) {
	if s.content == nil {
		return "", nil
	}
	ti, found, err := s.content.Type(ctx, en)
	if err != nil {
		return "", err
	}
	if !found {
		return "", nil
	}
	values["type_name"] = ti.Name

	reEncoded, err := s.urlRule.ResolveAlias(urlrule.KindType, ti.ID, en)
	if err != nil {
		return "", err
	}
	return s.urlRule.Build(ctx, urlrule.KindType, urlrule.Params{"en": reEncoded})
}

// detailCanonicalPath resolves a detail page: it fills {name}/{type_name}/
// {year} and, when the entity exists, regenerates the canonical path through
// the folded kind's url_rule template.
func (s *Service) detailCanonicalPath(ctx context.Context, kind urlrule.Kind, id int64, values map[string]string) (string, error) {
	if s.content == nil {
		return "", nil
	}
	dv, found, err := s.content.Detail(ctx, string(kind), id)
	if err != nil {
		return "", err
	}
	if !found {
		return "", nil
	}
	values["name"] = dv.Name
	values["type_name"] = dv.TypeName
	values["year"] = dv.Year

	return s.urlRule.Build(ctx, kind, urlrule.Params{"id": id})
}

// bucket returns the configured template bucket for a page type.
func (t Templates) bucket(pageType string) Bucket {
	switch pageType {
	case PageType:
		return t.Type
	case PageDetail:
		return t.Detail
	default:
		return t.Home
	}
}

// BuildHreflang renders the hreflang entries for a page (v11
// SeoMetaService::buildHreflang). It returns nil for a non-home/type/detail
// route, for a single-language site, or when canonical/canonicalDomain/
// canonicalPath/scheme are unavailable — all "no hreflang" rather than a
// guessed URL.
//
// One entry is emitted per enabled language (the default language unprefixed,
// others /{lang}-prefixed, home uses the bare root as its base) plus an
// x-default entry pointing at the unprefixed default URL.
func (s *Service) BuildHreflang(ctx context.Context, routeType, canonical, canonicalDomain, canonicalPath string, siteID *int64) ([]Hreflang, error) {
	if routeType != RouteHome && routeType != RouteType && routeType != RouteDetail {
		return nil, nil
	}
	if canonical == "" || canonicalDomain == "" || canonicalPath == "" {
		return nil, nil
	}
	if len(s.langs.Enabled) <= 1 {
		return nil, nil
	}

	var siteURL, mainDomain string
	var err error
	if s.domains != nil {
		if siteURL, err = s.domains.SiteURL(ctx); err != nil {
			return nil, err
		}
		if mainDomain, err = s.domains.MainDomain(ctx); err != nil {
			return nil, err
		}
	}
	scheme := canonicalSchemeFor(siteURL, mainDomain, canonicalDomain, siteID)
	if scheme == "" {
		return nil, nil
	}

	base := canonicalPath
	if routeType == RouteHome {
		base = "/"
	}

	out := make([]Hreflang, 0, len(s.langs.Enabled)+1)
	for _, lang := range s.langs.Enabled {
		p := base
		if lang != s.langs.Default {
			if routeType == RouteHome {
				p = "/" + lang
			} else {
				p = "/" + lang + base
			}
		}
		out = append(out, Hreflang{Lang: lang, Href: scheme + "://" + canonicalDomain + p})
	}
	out = append(out, Hreflang{Lang: "x-default", Href: scheme + "://" + canonicalDomain + base})
	return out, nil
}
