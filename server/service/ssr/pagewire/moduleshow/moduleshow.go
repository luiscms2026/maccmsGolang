// Package moduleshow is the pagewire adapter for the MODULESHOW01 module-level
// filtered list service (server/service/ssr/moduleshowpage). It turns
// moduleshowpage.Service into a resolve.ContentResolver for /vod/show,
// /art/show, /manga/show.
//
// Wiring notes for W07: resolve.matchRoute does not match /vod/show etc —
// extend matchRoute (route.Kind == "moduleshow"). resolve.PageData has no
// `ModuleShow` field.
package moduleshow

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/moduleshowpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type Resolver struct {
	moduleshow *moduleshowpage.Service
	meta       Meta
}

func New(m *moduleshowpage.Service, meta Meta) *Resolver { return &Resolver{moduleshow: m, meta: meta} }

type fullResult struct {
	page       *resolve.Page
	moduleshow *moduleshowpage.ModuleShowData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "moduleshow" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveModuleShow(ctx, site, req)
	if err != nil {
		return mapModuleShowError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.moduleshow == nil {
		return fullResult{}, errors.New("pagewire/moduleshow: no service wired")
	}
	return r.resolveModuleShow(ctx, site, req)
}

func (r *Resolver) resolveModuleShow(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	lang := r.effectiveLang(langFromPath(req.Path))
	rest := stripLangPrefix(req.Path)
	segs := strings.Split(strings.TrimPrefix(rest, "/"), "/")
	if len(segs) != 2 || segs[1] != "show" {
		return fullResult{}, moduleshowpage.ErrNotFound
	}
	module := segs[0]
	page := 1
	if v := firstQuery(req.Query, "page"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			page = n
		}
	}
	data, err := r.moduleshow.List(ctx, lang, module, page, 20)
	if err != nil {
		return fullResult{}, err
	}
	title := module
	if r.meta.SiteName != "" {
		title = module + " - " + r.meta.SiteName
	}
	return fullResult{
		page:       &resolve.Page{Template: r.theme(site) + "/moduleshow_index", Title: title, Canonical: r.langPrefix(lang) + "/" + module + "/show", Data: resolve.PageData{}},
		moduleshow: &data,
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

func mapModuleShowError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, moduleshowpage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	case errors.Is(err, moduleshowpage.ErrValidationFailed):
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
