// Package user is the pagewire adapter for the MEMBER01 member-center read
// service (server/service/ssr/userpage). It turns userpage.Service into a
// resolve.ContentResolver for the member-center routes (/user/...). The member
// center is private (authenticated) and never shared-cached (NoStore).
//
// Wiring notes for W07: resolve.matchRoute does not match /user — extend
// matchRoute (route.Kind == "user"). resolve.PageData has no `User` field yet.
// The member token must be added to resolve.Request and wired via TokenSource.
package user

import (
	"context"
	"errors"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/userpage"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type TokenSource func(req resolve.Request) string
type IdentityResolver func(ctx context.Context, memberToken string) (userpage.Identity, error)

type Resolver struct {
	user     *userpage.Service
	identity IdentityResolver
	token    TokenSource
	meta     Meta
}

func New(user *userpage.Service, identity IdentityResolver, token TokenSource, meta Meta) *Resolver {
	return &Resolver{user: user, identity: identity, token: token, meta: meta}
}

type fullResult struct {
	page *resolve.Page
	user *userpage.UserData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "user" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveUser(ctx, site, req)
	if err != nil {
		return mapUserError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.user == nil {
		return fullResult{}, errors.New("pagewire/user: no user service wired")
	}
	return r.resolveUser(ctx, site, req)
}

func (r *Resolver) resolveUser(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	lang := r.effectiveLang(langFromPath(req.Path))
	identity, err := r.identityOf(ctx, req)
	if err != nil {
		return fullResult{}, err
	}
	data, err := r.user.Profile(ctx, lang, identity)
	if err != nil {
		return fullResult{}, err
	}
	title := "会员中心"
	if r.meta.SiteName != "" {
		title = "会员中心 - " + r.meta.SiteName
	}
	return fullResult{
		page: &resolve.Page{Template: r.theme(site) + "/user_index", Title: title, Canonical: r.langPrefix(lang) + "/user", Data: resolve.PageData{}},
		user: &data,
	}, nil
}

func (r *Resolver) identityOf(ctx context.Context, req resolve.Request) (userpage.Identity, error) {
	token := ""
	if r.token != nil {
		token = r.token(req)
	}
	if r.identity == nil {
		return userpage.Identity{}, errors.New("pagewire/user: no identity resolver wired")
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

func mapUserError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, userpage.ErrUnauthorized):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusUnauthorized}, nil
	case errors.Is(err, userpage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	default:
		return resolve.Result{}, err
	}
}
