// Package series is the pagewire adapter for the SERIES01 series channel
// service (server/service/ssr/seriespage). It turns seriespage.Service into a
// resolve.ContentResolver for /series.
//
// Wiring notes for W07: resolve.matchRoute does not match /series — extend
// matchRoute (route.Kind == "series"). resolve.PageData has no `Series` field.
package series

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seriespage"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type Resolver struct {
	series *seriespage.Service
	meta   Meta
}

func New(s *seriespage.Service, meta Meta) *Resolver { return &Resolver{series: s, meta: meta} }

type fullResult struct {
	page   *resolve.Page
	series *seriespage.SeriesData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "series" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveSeries(ctx, site, req)
	if err != nil {
		return mapSeriesError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.series == nil {
		return fullResult{}, errors.New("pagewire/series: no series service wired")
	}
	return r.resolveSeries(ctx, site, req)
}

func (r *Resolver) resolveSeries(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	lang := r.effectiveLang(langFromPath(req.Path))
	page := 1
	if v := firstQuery(req.Query, "page"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			page = n
		}
	}
	data, err := r.series.List(ctx, lang, page, 20)
	if err != nil {
		return fullResult{}, err
	}
	title := "剧集"
	if r.meta.SiteName != "" {
		title = "剧集 - " + r.meta.SiteName
	}
	return fullResult{
		page:   &resolve.Page{Template: r.theme(site) + "/series_index", Title: title, Canonical: r.langPrefix(lang) + "/series", Data: resolve.PageData{}},
		series: &data,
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

func mapSeriesError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, seriespage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	case errors.Is(err, seriespage.ErrValidationFailed):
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
