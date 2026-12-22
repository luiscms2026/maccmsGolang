// Package tagpage is the pagewire adapter for the TAGPAGE01 tag-aggregation
// service (server/service/ssr/tagpagepage). It turns tagpagepage.Service into
// a resolve.ContentResolver for the tag wall and tag-filtered content.
//
// Wiring notes for W07: v11 has no dedicated tag route; extend matchRoute to
// route /tag and /tag/{name} to this Resolver (route.Kind == "tagpage").
// resolve.PageData has no `Tag` field.
package tagpage

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/tagpagepage"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type Resolver struct {
	tagpage *tagpagepage.Service
	meta    Meta
}

func New(t *tagpagepage.Service, meta Meta) *Resolver { return &Resolver{tagpage: t, meta: meta} }

type fullResult struct {
	page    *resolve.Page
	tagpage *tagpagepage.TagData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "tagpage" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveTag(ctx, site, req)
	if err != nil {
		return mapTagError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.tagpage == nil {
		return fullResult{}, errors.New("pagewire/tagpage: no service wired")
	}
	return r.resolveTag(ctx, site, req)
}

func (r *Resolver) resolveTag(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	lang := r.effectiveLang(langFromPath(req.Path))
	rest := stripLangPrefix(req.Path)
	segs := strings.Split(strings.TrimPrefix(rest, "/"), "/")
	page := 1
	if v := firstQuery(req.Query, "page"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			page = n
		}
	}

	var data tagpagepage.TagData
	var err error
	title := "标签"
	if len(segs) >= 2 && segs[1] != "" {
		mid := 0
		if v := firstQuery(req.Query, "mid"); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				mid = n
			}
		}
		data, err = r.tagpage.List(ctx, lang, segs[1], mid, page, 20)
		title = segs[1]
	} else {
		data, err = r.tagpage.Wall(ctx, lang, page, 20)
	}
	if err != nil {
		return fullResult{}, err
	}
	if r.meta.SiteName != "" {
		title = title + " - " + r.meta.SiteName
	}
	return fullResult{
		page:    &resolve.Page{Template: r.theme(site) + "/tagpage_index", Title: title, Canonical: r.langPrefix(lang) + "/tag", Data: resolve.PageData{}},
		tagpage: &data,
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

func mapTagError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, tagpagepage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	case errors.Is(err, tagpagepage.ErrValidationFailed):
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
