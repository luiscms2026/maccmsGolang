// Package type is the pagewire adapter for the TYPE01 category-page service
// (server/service/ssr/typepage). It turns typepage.Service into a
// resolve.ContentResolver for /type/:en.
//
// Wiring notes for W07: resolve.matchRoute matches /type/{en} as a detail
// shape (kind "type"), so this Resolver is reachable via route.Kind == "type".
// resolve.PageData has no `Type` field.
package typepagewire

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/typepage"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type Resolver struct {
	typepage *typepage.Service
	meta     Meta
}

func New(t *typepage.Service, meta Meta) *Resolver { return &Resolver{typepage: t, meta: meta} }

type fullResult struct {
	page     *resolve.Page
	typepage *typepage.TypeData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "type" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveType(ctx, site, req)
	if err != nil {
		return mapTypeError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.typepage == nil {
		return fullResult{}, errors.New("pagewire/type: no type service wired")
	}
	return r.resolveType(ctx, site, req)
}

func (r *Resolver) resolveType(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	lang := r.effectiveLang(langFromPath(req.Path))
	rest := stripLangPrefix(req.Path)
	segs := strings.Split(strings.TrimPrefix(rest, "/"), "/")
	if len(segs) < 2 || segs[0] != "type" {
		return fullResult{}, typepage.ErrNotFound
	}
	en := strings.TrimSuffix(segs[1], ".html")
	page := 1
	if v := firstQuery(req.Query, "page"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			page = n
		}
	}
	data, err := r.typepage.Page(ctx, en, lang, page, 20)
	if err != nil {
		return fullResult{}, err
	}
	title := en
	if data.Type != nil && data.Type.Name != "" {
		title = data.Type.Name
	}
	if r.meta.SiteName != "" {
		title = title + " - " + r.meta.SiteName
	}
	return fullResult{
		page:     &resolve.Page{Template: r.theme(site) + "/type_index", Title: title, Canonical: r.langPrefix(lang) + "/type/" + en + ".html", Data: resolve.PageData{}},
		typepage: &data,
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

func mapTypeError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, typepage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	case errors.Is(err, typepage.ErrValidationFailed):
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
