// Package notify is the pagewire adapter for the NOTIFY01 member notification
// read service (server/service/ssr/notifypage). It turns notifypage.Service
// into a resolve.ContentResolver for /user/notify (private, NoStore).
package notify

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/notifypage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type TokenSource func(req resolve.Request) string
type IdentityResolver func(ctx context.Context, memberToken string) (notifypage.Identity, error)

type Resolver struct {
	notify   *notifypage.Service
	identity IdentityResolver
	token    TokenSource
	meta     Meta
}

func New(n *notifypage.Service, identity IdentityResolver, token TokenSource, meta Meta) *Resolver {
	return &Resolver{notify: n, identity: identity, token: token, meta: meta}
}

type fullResult struct {
	page   *resolve.Page
	notify *notifypage.NotifyData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "notify" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveNotify(ctx, site, req)
	if err != nil {
		return mapNotifyError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.notify == nil {
		return fullResult{}, errors.New("pagewire/notify: no notify service wired")
	}
	return r.resolveNotify(ctx, site, req)
}

func (r *Resolver) resolveNotify(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	lang := r.effectiveLang(langFromPath(req.Path))
	identity, err := r.identityOf(ctx, req)
	if err != nil {
		return fullResult{}, err
	}
	page := 1
	if v := firstQuery(req.Query, "page"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			page = n
		}
	}
	data, err := r.notify.List(ctx, lang, identity, page, 20)
	if err != nil {
		return fullResult{}, err
	}
	title := "通知中心"
	if r.meta.SiteName != "" {
		title = "通知中心 - " + r.meta.SiteName
	}
	return fullResult{
		page:   &resolve.Page{Template: r.theme(site) + "/notify_index", Title: title, Canonical: r.langPrefix(lang) + "/user/notify", Data: resolve.PageData{}},
		notify: &data,
	}, nil
}

func (r *Resolver) identityOf(ctx context.Context, req resolve.Request) (notifypage.Identity, error) {
	token := ""
	if r.token != nil {
		token = r.token(req)
	}
	if r.identity == nil {
		return notifypage.Identity{}, errors.New("pagewire/notify: no identity resolver wired")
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

func mapNotifyError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, notifypage.ErrUnauthorized):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusUnauthorized}, nil
	case errors.Is(err, notifypage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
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
