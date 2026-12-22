// Package social is the pagewire adapter for the SOCIAL01 member social
// service (server/service/ssr/socialpage). It turns socialpage.Service into a
// resolve.ContentResolver for /user/social and /user/dynamics (private, NoStore).
package social

import (
	"context"
	"errors"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/socialpage"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type TokenSource func(req resolve.Request) string
type IdentityResolver func(ctx context.Context, memberToken string) (socialpage.Identity, error)

type Resolver struct {
	social   *socialpage.Service
	identity IdentityResolver
	token    TokenSource
	meta     Meta
}

func New(s *socialpage.Service, identity IdentityResolver, token TokenSource, meta Meta) *Resolver {
	return &Resolver{social: s, identity: identity, token: token, meta: meta}
}

type fullResult struct {
	page   *resolve.Page
	social *socialpage.SocialData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "social" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveSocial(ctx, site, req)
	if err != nil {
		return mapSocialError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.social == nil {
		return fullResult{}, errors.New("pagewire/social: no service wired")
	}
	return r.resolveSocial(ctx, site, req)
}

func (r *Resolver) resolveSocial(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	lang := r.effectiveLang(langFromPath(req.Path))
	identity, err := r.identityOf(ctx, req)
	if err != nil {
		return fullResult{}, err
	}
	data, err := r.social.Status(ctx, lang, identity)
	if err != nil {
		return fullResult{}, err
	}
	title := "我的社交"
	if r.meta.SiteName != "" {
		title = "我的社交 - " + r.meta.SiteName
	}
	return fullResult{
		page:   &resolve.Page{Template: r.theme(site) + "/social_index", Title: title, Canonical: r.langPrefix(lang) + "/user/social", Data: resolve.PageData{}},
		social: &data,
	}, nil
}

func (r *Resolver) identityOf(ctx context.Context, req resolve.Request) (socialpage.Identity, error) {
	token := ""
	if r.token != nil {
		token = r.token(req)
	}
	if r.identity == nil {
		return socialpage.Identity{}, errors.New("pagewire/social: no identity resolver wired")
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

func mapSocialError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, socialpage.ErrUnauthorized):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusUnauthorized}, nil
	case errors.Is(err, socialpage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	default:
		return resolve.Result{}, err
	}
}
