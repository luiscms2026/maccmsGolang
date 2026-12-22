// Package map is the pagewire adapter for the MAP01 site-map service
// (server/service/ssr/mappage). It turns mappage.Service into a
// resolve.ContentResolver for /map.
//
// Wiring notes for W07: resolve.matchRoute does not match /map — extend
// matchRoute (route.Kind == "map"). resolve.PageData has no `Map` field.
package mappagewire

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/mappage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type Resolver struct {
	mappage *mappage.Service
	meta    Meta
}

func New(m *mappage.Service, meta Meta) *Resolver { return &Resolver{mappage: m, meta: meta} }

type fullResult struct {
	page *resolve.Page
	mapd *mappage.MapData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "map" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveMap(ctx, site, req)
	if err != nil {
		return mapMapError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.mappage == nil {
		return fullResult{}, errors.New("pagewire/map: no map service wired")
	}
	return r.resolveMap(ctx, site, req)
}

func (r *Resolver) resolveMap(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	lang := r.effectiveLang(langFromPath(req.Path))
	page := 1
	if v := firstQuery(req.Query, "page"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			page = n
		}
	}
	data, err := r.mappage.List(ctx, lang, page)
	if err != nil {
		return fullResult{}, err
	}
	title := "网站地图"
	if r.meta.SiteName != "" {
		title = "网站地图 - " + r.meta.SiteName
	}
	return fullResult{
		page: &resolve.Page{Template: r.theme(site) + "/map_index", Title: title, Canonical: r.langPrefix(lang) + "/map", Data: resolve.PageData{}},
		mapd: &data,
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

func mapMapError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, mappage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	case errors.Is(err, mappage.ErrValidationFailed):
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
