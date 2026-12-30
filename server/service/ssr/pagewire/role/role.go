// Package role is the pagewire adapter for the ROLE01 role browsing service
// (server/service/ssr/rolepage). It turns the rolepage.Service into a
// resolve.ContentResolver for the role index (/role, /{lang}/role) and role
// detail (/role/{id}, /{lang}/role/{id}) routes, and provides the production
// ShowGate + guest-hidden-type adapters.
//
// It follows the pagewire/actor pattern and reuses its exported constructors
// (LoadConfig / Config / NewAccessService / NewTypeIDSource /
// NewCaptchaStore / NewShowCaptchaService), but does NOT modify pagewire/actor
// or any shared resolve/pagewire file.
//
// Wiring notes for W07:
//
//  1. Routes: resolve.matchRoute only matches the two-segment detail shape.
//     The index route `/role` (and `/{lang}/role`) 404s before any
//     ContentResolver is reached. The integrator must extend matchRoute so
//     `/role` routes to this Resolver with route.Kind == "role"; this Resolver
//     parses req.Path to distinguish index/detail.
//  2. Page data: resolve.PageData has no `Roles` field yet. The integrator must
//     add `Roles *rolepage.RoleData` (JSON tag `roles`) and map it to
//     page.data.roles. Until then ResolveFull carries the Role data.
//  3. Tables: the `role` / `role_i18n` tables have no Go schema migration yet
//     (the v11 20260910000007 file creates them but no service/schema/role
//     slice exists). The integrator must add those migrations before wiring.
package role

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/rolepage"
)

// Meta is the page-level SEO context the Resolver needs.
type Meta struct {
	SiteName    string
	DefaultLang string
}

// Resolver adapts rolepage.Service to resolve.ContentResolver.
type Resolver struct {
	role *rolepage.Service
	meta Meta
}

// New returns a Resolver.
func New(role *rolepage.Service, meta Meta) *Resolver {
	return &Resolver{role: role, meta: meta}
}

// fullResult is the adapter's full projection: the shared resolve.Page SEO
// envelope plus the Role data model (page.data.roles).
type fullResult struct {
	page *resolve.Page
	role *rolepage.RoleData
}

// Resolve implements resolve.ContentResolver for the role routes.
func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "role" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveRole(ctx, site, req)
	if err != nil {
		return mapRoleError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

// ResolveFull returns the full projection (page + role data) for tests and for
// the integrator's resolve.PageData.Roles glue.
func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.role == nil {
		return fullResult{}, errors.New("pagewire/role: no role service wired")
	}
	return r.resolveRole(ctx, site, req)
}

func (r *Resolver) resolveRole(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	kind, id, ok := parseRolePath(req.Path)
	if !ok {
		return fullResult{}, rolepage.ErrNotFound
	}
	lang := r.effectiveLang(langFromPath(req.Path))

	if kind == roleKindList {
		return r.list(ctx, site, lang, req)
	}
	return r.detail(ctx, site, lang, id)
}

func (r *Resolver) list(ctx context.Context, site *resolve.Site, lang string, req resolve.Request) (fullResult, error) {
	showToken := firstQuery(req.Query, "verify_token")
	query := withoutKey(req.Query, "verify_token")

	data, err := r.role.List(ctx, lang, query, showToken)
	if err != nil {
		return fullResult{}, err
	}

	title := "角色"
	if r.meta.SiteName != "" {
		title = "角色 - " + r.meta.SiteName
	}
	canonical := r.langPrefix(lang) + "/role"
	if len(data.ListQuery) > 0 {
		canonical = canonical + "?" + listQueryString(data.ListQuery)
	}
	return fullResult{
		page: &resolve.Page{
			Template:  r.theme(site) + "/role_index",
			Title:     title,
			Canonical: canonical,
			Data:      resolve.PageData{},
		},
		role: &data,
	}, nil
}

func (r *Resolver) detail(ctx context.Context, site *resolve.Site, lang, id string) (fullResult, error) {
	data, err := r.role.Detail(ctx, lang, id)
	if err != nil {
		return fullResult{}, err
	}

	title := ""
	description := ""
	canonical := ""
	if data.Role != nil {
		title = data.Role.Name
		description = data.Role.Remarks
		canonical = r.langPrefix(lang) + data.Role.URL
	}
	if title != "" && r.meta.SiteName != "" {
		title = title + " - " + r.meta.SiteName
	}
	return fullResult{
		page: &resolve.Page{
			Template:    r.theme(site) + "/role_detail",
			Title:       title,
			Description: description,
			Canonical:   canonical,
			Data:        resolve.PageData{},
		},
		role: &data,
	}, nil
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

type roleKind int

const (
	roleKindList roleKind = iota
	roleKindDetail
)

func parseRolePath(path string) (roleKind, string, bool) {
	rest := stripLangPrefix(path)
	segs := strings.Split(strings.TrimPrefix(rest, "/"), "/")
	if len(segs) == 0 || segs[0] != "role" {
		return roleKindList, "", false
	}
	switch len(segs) {
	case 1:
		return roleKindList, "", true
	case 2:
		id := strings.TrimSuffix(segs[1], ".html")
		if id == "" {
			return roleKindDetail, "", false
		}
		return roleKindDetail, id, true
	default:
		return roleKindList, "", false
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

func mapRoleError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, rolepage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	case errors.Is(err, rolepage.ErrValidationFailed):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusUnprocessableEntity}, nil
	case errors.Is(err, rolepage.ErrContentListDisabled), errors.Is(err, rolepage.ErrVerificationRequired):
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
	// rolepage sorts its own queryString; reuse a sorted assemble here.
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
