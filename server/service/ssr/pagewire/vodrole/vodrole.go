// Package vodrole is the pagewire adapter for the VODROLE01 film-roles service
// (server/service/ssr/vodrolepage). It turns vodrolepage.Service into a
// resolve.ContentResolver for /vod/role/{id}.
//
// Wiring notes for W07: resolve.matchRoute does not match /vod/role/{id} —
// extend matchRoute (route.Kind == "vodrole"). resolve.PageData has no
// `VodRole` field.
package vodrole

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/vodrolepage"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type Resolver struct {
	vodrole *vodrolepage.Service
	meta    Meta
}

func New(v *vodrolepage.Service, meta Meta) *Resolver { return &Resolver{vodrole: v, meta: meta} }

type fullResult struct {
	page    *resolve.Page
	vodrole *vodrolepage.VodRoleData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "vodrole" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveVodRole(ctx, site, req)
	if err != nil {
		return mapVodRoleError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.vodrole == nil {
		return fullResult{}, errors.New("pagewire/vodrole: no service wired")
	}
	return r.resolveVodRole(ctx, site, req)
}

func (r *Resolver) resolveVodRole(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	lang := r.effectiveLang(langFromPath(req.Path))
	rest := stripLangPrefix(req.Path)
	segs := strings.Split(strings.TrimPrefix(rest, "/"), "/")
	if len(segs) != 3 || segs[0] != "vod" || segs[1] != "role" {
		return fullResult{}, vodrolepage.ErrNotFound
	}
	data, err := r.vodrole.Page(ctx, lang, segs[2])
	if err != nil {
		return fullResult{}, err
	}
	title := ""
	if data.Vod != nil {
		title = data.Vod.Name
	}
	if title != "" && r.meta.SiteName != "" {
		title = title + " - " + r.meta.SiteName
	}
	return fullResult{
		page:    &resolve.Page{Template: r.theme(site) + "/vodrole_index", Title: title, Canonical: r.langPrefix(lang) + "/vod/role/" + segs[2], Data: resolve.PageData{}},
		vodrole: &data,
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

func mapVodRoleError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, vodrolepage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	default:
		return resolve.Result{}, err
	}
}
