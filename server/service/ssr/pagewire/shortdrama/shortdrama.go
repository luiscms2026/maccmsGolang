// Package shortdrama is the pagewire adapter for the SHORTDRAMA01 short-drama
// feed service (server/service/ssr/shortdramapage). It turns
// shortdramapage.Service into a resolve.ContentResolver for /short_drama.
//
// Wiring notes for W07: resolve.matchRoute does not match /short_drama —
// extend matchRoute (route.Kind == "short_drama"). resolve.PageData has no
// `ShortDrama` field.
package shortdrama

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/shortdramapage"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type Resolver struct {
	shortdrama *shortdramapage.Service
	meta       Meta
}

func New(s *shortdramapage.Service, meta Meta) *Resolver { return &Resolver{shortdrama: s, meta: meta} }

type fullResult struct {
	page       *resolve.Page
	shortdrama *shortdramapage.ShortDramaData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "short_drama" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveShortDrama(ctx, site, req)
	if err != nil {
		return mapShortDramaError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.shortdrama == nil {
		return fullResult{}, errors.New("pagewire/shortdrama: no shortdrama service wired")
	}
	return r.resolveShortDrama(ctx, site, req)
}

func (r *Resolver) resolveShortDrama(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	lang := r.effectiveLang(langFromPath(req.Path))
	page := 1
	if v := firstQuery(req.Query, "page"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			page = n
		}
	}
	data, err := r.shortdrama.List(ctx, lang, page, 12)
	if err != nil {
		return fullResult{}, err
	}
	title := "短剧"
	if r.meta.SiteName != "" {
		title = "短剧 - " + r.meta.SiteName
	}
	return fullResult{
		page:       &resolve.Page{Template: r.theme(site) + "/short_drama_index", Title: title, Canonical: r.langPrefix(lang) + "/short_drama", Data: resolve.PageData{}},
		shortdrama: &data,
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

func mapShortDramaError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, shortdramapage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	case errors.Is(err, shortdramapage.ErrValidationFailed):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusUnprocessableEntity}, nil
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
