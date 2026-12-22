// Package invite is the pagewire adapter for the INVITE01 member-invite
// service (server/service/ssr/invitepage). It turns invitepage.Service into a
// resolve.ContentResolver for /user/invite (private, NoStore).
package invite

import (
	"context"
	"errors"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/invitepage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type TokenSource func(req resolve.Request) string
type IdentityResolver func(ctx context.Context, memberToken string) (invitepage.Identity, error)

type Resolver struct {
	invite   *invitepage.Service
	identity IdentityResolver
	token    TokenSource
	meta     Meta
}

func New(i *invitepage.Service, identity IdentityResolver, token TokenSource, meta Meta) *Resolver {
	return &Resolver{invite: i, identity: identity, token: token, meta: meta}
}

type fullResult struct {
	page   *resolve.Page
	invite *invitepage.InviteData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "invite" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveInvite(ctx, site, req)
	if err != nil {
		return mapInviteError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.invite == nil {
		return fullResult{}, errors.New("pagewire/invite: no service wired")
	}
	return r.resolveInvite(ctx, site, req)
}

func (r *Resolver) resolveInvite(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	lang := r.effectiveLang(langFromPath(req.Path))
	identity, err := r.identityOf(ctx, req)
	if err != nil {
		return fullResult{}, err
	}
	data, err := r.invite.Status(ctx, lang, identity)
	if err != nil {
		return fullResult{}, err
	}
	title := "邀请好友"
	if r.meta.SiteName != "" {
		title = "邀请好友 - " + r.meta.SiteName
	}
	return fullResult{
		page:   &resolve.Page{Template: r.theme(site) + "/invite_index", Title: title, Canonical: r.langPrefix(lang) + "/user/invite", Data: resolve.PageData{}},
		invite: &data,
	}, nil
}

func (r *Resolver) identityOf(ctx context.Context, req resolve.Request) (invitepage.Identity, error) {
	token := ""
	if r.token != nil {
		token = r.token(req)
	}
	if r.identity == nil {
		return invitepage.Identity{}, errors.New("pagewire/invite: no identity resolver wired")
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

func mapInviteError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, invitepage.ErrUnauthorized):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusUnauthorized}, nil
	case errors.Is(err, invitepage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	default:
		return resolve.Result{}, err
	}
}
