// Package website is the pagewire adapter for the WEBSITE01 website-directory
// browsing service (server/service/ssr/websitepage). It turns the
// websitepage.Service into a resolve.ContentResolver for the website index
// (/website, /{lang}/website) and website detail (/website/{id},
// /{lang}/website/{id}) routes, and provides the production ShowGate +
// AccessPolicy adapters.
//
// It follows the pagewire/actor pattern and reuses its exported constructors
// (LoadConfig / Config / NewAccessService / NewCaptchaStore /
// NewShowCaptchaService), but does NOT modify pagewire/actor or any shared
// resolve/pagewire file.
//
// Wiring notes for W07:
//
//  1. Routes: resolve.matchRoute only matches the two-segment detail shape.
//     The index route `/website` (and `/{lang}/website`) 404s before any
//     ContentResolver is reached. The integrator must extend matchRoute so
//     `/website` routes to this Resolver with route.Kind == "website".
//  2. Page data: resolve.PageData has no `Websites` field yet. The integrator
//     must add `Websites *websitepage.WebsiteData` (JSON tag `websites`) and
//     map it to page.data.websites. Until then ResolveFull carries the data.
package website

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/websitepage"
)

// Meta is the page-level SEO context the Resolver needs.
type Meta struct {
	SiteName    string
	DefaultLang string
}

// TokenSource extracts the raw member token from the resolve request (nil until
// the integrator adds the user-context field).
type TokenSource func(req resolve.Request) string

// IdentityResolver resolves the trusted member identity from a member token.
type IdentityResolver func(ctx context.Context, memberToken string) (websitepage.Identity, error)

// Resolver adapts websitepage.Service to resolve.ContentResolver.
type Resolver struct {
	website  *websitepage.Service
	identity IdentityResolver
	token    TokenSource
	meta     Meta
}

// New returns a Resolver. identity/token may be nil (see the type docs).
func New(website *websitepage.Service, identity IdentityResolver, token TokenSource, meta Meta) *Resolver {
	return &Resolver{website: website, identity: identity, token: token, meta: meta}
}

// fullResult is the adapter's full projection: the shared resolve.Page SEO
// envelope plus the Website data model (page.data.websites).
type fullResult struct {
	page    *resolve.Page
	website *websitepage.WebsiteData
}

// Resolve implements resolve.ContentResolver for the website routes.
func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "website" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveWebsite(ctx, site, req)
	if err != nil {
		return mapWebsiteError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

// ResolveFull returns the full projection (page + website data) for tests and
// for the integrator's resolve.PageData.Websites glue.
func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.website == nil {
		return fullResult{}, errors.New("pagewire/website: no website service wired")
	}
	return r.resolveWebsite(ctx, site, req)
}

func (r *Resolver) resolveWebsite(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	kind, id, ok := parseWebsitePath(req.Path)
	if !ok {
		return fullResult{}, websitepage.ErrNotFound
	}
	lang := r.effectiveLang(langFromPath(req.Path))

	if kind == websiteKindList {
		return r.list(ctx, site, lang, req)
	}
	return r.detail(ctx, site, lang, id, req)
}

func (r *Resolver) list(ctx context.Context, site *resolve.Site, lang string, req resolve.Request) (fullResult, error) {
	showToken := firstQuery(req.Query, "verify_token")
	query := withoutKey(req.Query, "verify_token")

	data, err := r.website.List(ctx, lang, query, showToken)
	if err != nil {
		return fullResult{}, err
	}

	title := "网址导航"
	if r.meta.SiteName != "" {
		title = "网址导航 - " + r.meta.SiteName
	}
	canonical := r.langPrefix(lang) + "/website"
	if len(data.ListQuery) > 0 {
		canonical = canonical + "?" + listQueryString(data.ListQuery)
	}
	return fullResult{
		page: &resolve.Page{
			Template:  r.theme(site) + "/website_index",
			Title:     title,
			Canonical: canonical,
			Data:      resolve.PageData{},
		},
		website: &data,
	}, nil
}

func (r *Resolver) detail(ctx context.Context, site *resolve.Site, lang, id string, req resolve.Request) (fullResult, error) {
	identity, err := r.identityOf(ctx, req)
	if err != nil {
		return fullResult{}, err
	}
	data, err := r.website.Detail(ctx, lang, id, identity)
	if err != nil {
		return fullResult{}, err
	}

	title := ""
	description := ""
	canonical := ""
	if data.Website != nil {
		title = data.Website.Name
		description = data.Website.Blurb
		canonical = r.langPrefix(lang) + data.Website.URL
	}
	if title != "" && r.meta.SiteName != "" {
		title = title + " - " + r.meta.SiteName
	}
	return fullResult{
		page: &resolve.Page{
			Template:    r.theme(site) + "/website_detail",
			Title:       title,
			Description: description,
			Canonical:   canonical,
			Data:        resolve.PageData{},
		},
		website: &data,
	}, nil
}

func (r *Resolver) identityOf(ctx context.Context, req resolve.Request) (websitepage.Identity, error) {
	token := ""
	if r.token != nil {
		token = r.token(req)
	}
	if r.identity == nil {
		if token == "" {
			return websitepage.Guest, nil
		}
		return websitepage.Identity{}, errors.New("pagewire/website: no identity resolver wired")
	}
	return r.identity(ctx, token)
}

func (r *Resolver) effectiveLang(lang string) string {
	if lang == "" {
		if r.meta.DefaultLang != "" {
			return r.meta.DefaultLang
		}
		return "zh-Hans"
	}
	return lang
}

func (r *Resolver) langPrefix(lang string) string {
	if lang == "" || lang == r.meta.DefaultLang {
		return ""
	}
	return "/" + lang
}

func (r *Resolver) theme(site *resolve.Site) string {
	if site != nil && site.Template != "" {
		return site.Template
	}
	return "default"
}

// --- route parsing ---

type websiteKind int

const (
	websiteKindList websiteKind = iota
	websiteKindDetail
)

func parseWebsitePath(path string) (websiteKind, string, bool) {
	rest := stripLangPrefix(path)
	segs := strings.Split(strings.TrimPrefix(rest, "/"), "/")
	if len(segs) == 0 || segs[0] != "website" {
		return websiteKindList, "", false
	}
	switch len(segs) {
	case 1:
		return websiteKindList, "", true
	case 2:
		id := strings.TrimSuffix(segs[1], ".html")
		if id == "" {
			return websiteKindDetail, "", false
		}
		return websiteKindDetail, id, true
	default:
		return websiteKindList, "", false
	}
}

func stripLangPrefix(path string) string {
	l := langFromPath(path)
	if l == "" {
		return path
	}
	rest := strings.TrimPrefix(path, "/"+l)
	if rest == "" {
		return "/"
	}
	return rest
}

func langFromPath(path string) string {
	if len(path) < 2 || path[0] != '/' {
		return ""
	}
	rest := path[1:]
	for i := 0; i < len(rest); i++ {
		if rest[i] == '/' {
			if langTags[rest[:i]] {
				return rest[:i]
			}
			return ""
		}
	}
	if langTags[rest] {
		return rest
	}
	return ""
}

var langTags = map[string]bool{
	"zh-Hans": true, "zh-Hant": true, "en": true, "ja": true,
	"ko": true, "de": true, "es": true, "fr": true, "pt": true,
}

// --- error mapping ---

func mapWebsiteError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, websitepage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	case errors.Is(err, websitepage.ErrForbidden):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusForbidden}, nil
	case errors.Is(err, websitepage.ErrValidationFailed):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusUnprocessableEntity}, nil
	case errors.Is(err, websitepage.ErrContentListDisabled), errors.Is(err, websitepage.ErrVerificationRequired):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusForbidden}, nil
	default:
		return resolve.Result{}, err
	}
}

func firstQuery(q map[string][]string, key string) string {
	if vs, ok := q[key]; ok && len(vs) > 0 {
		return vs[0]
	}
	return ""
}

func withoutKey(q map[string][]string, key string) map[string][]string {
	out := make(map[string][]string, len(q))
	for k, v := range q {
		if k != key {
			out[k] = v
		}
	}
	return out
}

func listQueryString(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(escape(m[k]))
	}
	return b.String()
}

func escape(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.':
			b.WriteByte(c)
		case c == ' ':
			b.WriteByte('+')
		default:
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0xf])
		}
	}
	return b.String()
}
