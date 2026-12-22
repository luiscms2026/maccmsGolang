// Package search is the pagewire adapter for the SEARCH01 front-site search
// page (server/service/ssr/searchpage). It turns the searchpage.Service into a
// resolve.ContentResolver for /search and /search/hub.
//
// Wiring notes for W07: resolve.matchRoute does not match /search, so the
// integrator must extend matchRoute to route /search (and /search/hub) to this
// Resolver with route.Kind == "search". resolve.PageData has no `Search` field
// yet. The D04 verification wall / rate limit / hot words / Meili recall are
// not wired here (see searchpage doc).
package search

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/searchpage"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type Resolver struct {
	search *searchpage.Service
	meta   Meta
}

func New(search *searchpage.Service, meta Meta) *Resolver {
	return &Resolver{search: search, meta: meta}
}

type fullResult struct {
	page   *resolve.Page
	search *searchpage.SearchData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "search" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveSearch(ctx, site, req)
	if err != nil {
		return mapSearchError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.search == nil {
		return fullResult{}, errors.New("pagewire/search: no search service wired")
	}
	return r.resolveSearch(ctx, site, req)
}

func (r *Resolver) resolveSearch(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	lang := r.effectiveLang(langFromPath(req.Path))
	wd := strings.TrimSpace(firstQuery(req.Query, "wd"))
	module := firstQuery(req.Query, "module")
	if module == "" {
		module = "all"
	}
	page := 1
	if v := firstQuery(req.Query, "page"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			page = n
		}
	}
	perPage := 20
	if v := firstQuery(req.Query, "per_page"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			perPage = n
		}
	}
	verifyToken := firstQuery(req.Query, "verify_token")

	data, err := r.search.Search(ctx, lang, wd, module, page, perPage, nil, verifyToken)
	if err != nil {
		return fullResult{}, err
	}

	title := wd + " - 搜索"
	if r.meta.SiteName != "" {
		title = title + " - " + r.meta.SiteName
	}
	canonical := r.langPrefix(lang) + "/search"
	return fullResult{
		page:   &resolve.Page{Template: r.theme(site) + "/vod_search", Title: title, Canonical: canonical, Data: resolve.PageData{}},
		search: &data,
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

func mapSearchError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, searchpage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	case errors.Is(err, searchpage.ErrValidationFailed):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusUnprocessableEntity}, nil
	case errors.Is(err, searchpage.ErrSearchDisabled):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusForbidden}, nil
	case errors.Is(err, searchpage.ErrVerificationRequired):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusForbidden}, nil
	case errors.Is(err, searchpage.ErrTooManyRequests):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusTooManyRequests}, nil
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
