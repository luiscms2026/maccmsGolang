// Package usergroup is the pagewire adapter for the USERGROUP01 member group
// service (server/service/ssr/usergrouppage). It turns usergrouppage.Service
// into a resolve.ContentResolver for the member group/permission page
// (private, NoStore).
package usergroup

import (
	"context"
	"errors"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/usergrouppage"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type TokenSource func(req resolve.Request) string
type IdentityResolver func(ctx context.Context, memberToken string) (usergrouppage.Identity, error)

type Resolver struct {
	ug       *usergrouppage.Service
	identity IdentityResolver
	token    TokenSource
	meta     Meta
}

func New(u *usergrouppage.Service, identity IdentityResolver, token TokenSource, meta Meta) *Resolver {
	return &Resolver{ug: u, identity: identity, token: token, meta: meta}
}

type fullResult struct {
	page *resolve.Page
	ug   *usergrouppage.UserGroupData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "usergroup" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveUserGroup(ctx, site, req)
	if err != nil {
		return mapUserGroupError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.ug == nil {
		return fullResult{}, errors.New("pagewire/usergroup: no service wired")
	}
	return r.resolveUserGroup(ctx, site, req)
}

func (r *Resolver) resolveUserGroup(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	lang := r.effectiveLang(langFromPath(req.Path))
	identity, err := r.identityOf(ctx, req)
	if err != nil {
		return fullResult{}, err
	}
	data, err := r.ug.Groups(ctx, lang, identity)
	if err != nil {
		return fullResult{}, err
	}
	title := "用户组"
	if r.meta.SiteName != "" {
		title = "用户组 - " + r.meta.SiteName
	}
	return fullResult{
		page: &resolve.Page{Template: r.theme(site) + "/usergroup_index", Title: title, Canonical: r.langPrefix(lang) + "/user/group", Data: resolve.PageData{}},
		ug:   &data,
	}, nil
}

func (r *Resolver) identityOf(ctx context.Context, req resolve.Request) (usergrouppage.Identity, error) {
	token := ""
	if r.token != nil {
		token = r.token(req)
	}
	if r.identity == nil {
		return usergrouppage.Identity{}, errors.New("pagewire/usergroup: no identity resolver wired")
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

func mapUserGroupError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, usergrouppage.ErrUnauthorized):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusUnauthorized}, nil
	case errors.Is(err, usergrouppage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	default:
		return resolve.Result{}, err
	}
}
