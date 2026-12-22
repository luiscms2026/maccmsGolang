// Package checkin is the pagewire adapter for the CHECKIN01 member sign-in
// read service (server/service/ssr/checkinpage). It turns checkinpage.Service
// into a resolve.ContentResolver for /user/checkin (private, NoStore).
//
// Wiring notes for W07: resolve.matchRoute does not match /user — extend
// matchRoute (route.Kind == "user", or a dedicated checkin kind).
// resolve.PageData has no `Checkin` field yet. The member token must be added
// to resolve.Request and wired via TokenSource.
package checkin

import (
	"context"
	"errors"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/checkinpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type TokenSource func(req resolve.Request) string
type IdentityResolver func(ctx context.Context, memberToken string) (checkinpage.Identity, error)

type Resolver struct {
	checkin  *checkinpage.Service
	identity IdentityResolver
	token    TokenSource
	meta     Meta
}

func New(c *checkinpage.Service, identity IdentityResolver, token TokenSource, meta Meta) *Resolver {
	return &Resolver{checkin: c, identity: identity, token: token, meta: meta}
}

type fullResult struct {
	page    *resolve.Page
	checkin *checkinpage.CheckinData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "checkin" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveCheckin(ctx, site, req)
	if err != nil {
		return mapCheckinError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.checkin == nil {
		return fullResult{}, errors.New("pagewire/checkin: no checkin service wired")
	}
	return r.resolveCheckin(ctx, site, req)
}

func (r *Resolver) resolveCheckin(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	lang := r.effectiveLang(langFromPath(req.Path))
	identity, err := r.identityOf(ctx, req)
	if err != nil {
		return fullResult{}, err
	}
	data, err := r.checkin.Status(ctx, lang, identity)
	if err != nil {
		return fullResult{}, err
	}
	title := "签到"
	if r.meta.SiteName != "" {
		title = "签到 - " + r.meta.SiteName
	}
	return fullResult{
		page:    &resolve.Page{Template: r.theme(site) + "/checkin_index", Title: title, Canonical: r.langPrefix(lang) + "/user/checkin", Data: resolve.PageData{}},
		checkin: &data,
	}, nil
}

func (r *Resolver) identityOf(ctx context.Context, req resolve.Request) (checkinpage.Identity, error) {
	token := ""
	if r.token != nil {
		token = r.token(req)
	}
	if r.identity == nil {
		return checkinpage.Identity{}, errors.New("pagewire/checkin: no identity resolver wired")
	}
	return r.identity(ctx, token)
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

func mapCheckinError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, checkinpage.ErrUnauthorized):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusUnauthorized}, nil
	case errors.Is(err, checkinpage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	default:
		return resolve.Result{}, err
	}
}
