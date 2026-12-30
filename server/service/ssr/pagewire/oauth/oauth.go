// Package oauth is the pagewire adapter for the OAUTH01 member binding service
// (server/service/ssr/oauthpage). It turns oauthpage.Service into a
// resolve.ContentResolver for /user/oauth and /user/bind (private, NoStore).
package oauth

import (
	"context"
	"errors"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/oauthpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type TokenSource func(req resolve.Request) string
type IdentityResolver func(ctx context.Context, memberToken string) (oauthpage.Identity, error)

type Resolver struct {
	oauth    *oauthpage.Service
	identity IdentityResolver
	token    TokenSource
	meta     Meta
}

func New(o *oauthpage.Service, identity IdentityResolver, token TokenSource, meta Meta) *Resolver {
	return &Resolver{oauth: o, identity: identity, token: token, meta: meta}
}

type fullResult struct {
	page  *resolve.Page
	oauth *oauthpage.OAuthData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "oauth" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveOAuth(ctx, site, req)
	if err != nil {
		return mapOAuthError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.oauth == nil {
		return fullResult{}, errors.New("pagewire/oauth: no service wired")
	}
	return r.resolveOAuth(ctx, site, req)
}

func (r *Resolver) resolveOAuth(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	lang := r.effectiveLang(langFromPath(req.Path))
	identity, err := r.identityOf(ctx, req)
	if err != nil {
		return fullResult{}, err
	}
	data, err := r.oauth.Bindings(ctx, lang, identity)
	if err != nil {
		return fullResult{}, err
	}
	title := "账号绑定"
	if r.meta.SiteName != "" {
		title = "账号绑定 - " + r.meta.SiteName
	}
	return fullResult{
		page:  &resolve.Page{Template: r.theme(site) + "/oauth_index", Title: title, Canonical: r.langPrefix(lang) + "/user/oauth", Data: resolve.PageData{}},
		oauth: &data,
	}, nil
}

func (r *Resolver) identityOf(ctx context.Context, req resolve.Request) (oauthpage.Identity, error) {
	token := ""
	if r.token != nil {
		token = r.token(req)
	}
	if r.identity == nil {
		return oauthpage.Identity{}, errors.New("pagewire/oauth: no identity resolver wired")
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

func mapOAuthError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, oauthpage.ErrUnauthorized):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusUnauthorized}, nil
	case errors.Is(err, oauthpage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	default:
		return resolve.Result{}, err
	}
}
