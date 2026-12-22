// Package gbook is the pagewire adapter for the COMMENT01 guestbook read
// service (server/service/ssr/gbookpage). It turns gbookpage.Service into a
// resolve.ContentResolver for /gbook.
//
// Wiring notes for W07: resolve.matchRoute does not match /gbook — extend
// matchRoute (route.Kind == "gbook"). resolve.PageData has no `Gbook` field.
package gbook

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/gbookpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type Resolver struct {
	gbook *gbookpage.Service
	meta  Meta
}

func New(gbook *gbookpage.Service, meta Meta) *Resolver { return &Resolver{gbook: gbook, meta: meta} }

type fullResult struct {
	page  *resolve.Page
	gbook *gbookpage.GbookData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "gbook" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveGbook(ctx, site, req)
	if err != nil {
		return mapGbookError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.gbook == nil {
		return fullResult{}, errors.New("pagewire/gbook: no gbook service wired")
	}
	return r.resolveGbook(ctx, site, req)
}

func (r *Resolver) resolveGbook(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	lang := r.effectiveLang(langFromPath(req.Path))
	rid := 0
	if v := firstQuery(req.Query, "rid"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			rid = n
		}
	}
	page := 1
	if v := firstQuery(req.Query, "page"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			page = n
		}
	}
	data, err := r.gbook.List(ctx, lang, rid, page, 10)
	if err != nil {
		return fullResult{}, err
	}
	title := "留言板"
	if r.meta.SiteName != "" {
		title = "留言板 - " + r.meta.SiteName
	}
	return fullResult{
		page:  &resolve.Page{Template: r.theme(site) + "/gbook_index", Title: title, Canonical: r.langPrefix(lang) + "/gbook", Data: resolve.PageData{}},
		gbook: &data,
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

func mapGbookError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, gbookpage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	case errors.Is(err, gbookpage.ErrValidationFailed):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusUnprocessableEntity}, nil
	case errors.Is(err, gbookpage.ErrGbookDisabled):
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
