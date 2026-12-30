// Package mall is the pagewire adapter for the MALL01 points-mall service
// (server/service/ssr/mallpage). It turns mallpage.Service into a
// resolve.ContentResolver for /user/mall.
//
// Wiring notes for W07: resolve.matchRoute does not match /user/mall — extend
// matchRoute (route.Kind == "mall"). resolve.PageData has no `Mall` field.
// The mall_goods table has no Go schema slice (D09 gap).
package mall

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/mallpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type Resolver struct {
	mall *mallpage.Service
	meta Meta
}

func New(m *mallpage.Service, meta Meta) *Resolver { return &Resolver{mall: m, meta: meta} }

type fullResult struct {
	page *resolve.Page
	mall *mallpage.MallData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "mall" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveMall(ctx, site, req)
	if err != nil {
		return mapMallError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.mall == nil {
		return fullResult{}, errors.New("pagewire/mall: no service wired")
	}
	return r.resolveMall(ctx, site, req)
}

func (r *Resolver) resolveMall(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	lang := r.effectiveLang(langFromPath(req.Path))
	page := 1
	if v := firstQuery(req.Query, "page"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			page = n
		}
	}
	data, err := r.mall.Goods(ctx, lang, page, 20)
	if err != nil {
		return fullResult{}, err
	}
	title := "积分商城"
	if r.meta.SiteName != "" {
		title = "积分商城 - " + r.meta.SiteName
	}
	return fullResult{
		page: &resolve.Page{Template: r.theme(site) + "/mall_index", Title: title, Canonical: r.langPrefix(lang) + "/user/mall", Data: resolve.PageData{}},
		mall: &data,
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

func mapMallError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, mallpage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	case errors.Is(err, mallpage.ErrValidationFailed):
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
