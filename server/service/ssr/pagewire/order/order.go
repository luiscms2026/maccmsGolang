// Package order is the pagewire adapter for the ORDER01 member-order read
// service (server/service/ssr/orderpage). It turns orderpage.Service into a
// resolve.ContentResolver for /user/orders and /user/order_info (private,
// NoStore). Payment is config-only.
package order

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/orderpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type TokenSource func(req resolve.Request) string
type IdentityResolver func(ctx context.Context, memberToken string) (orderpage.Identity, error)

type Resolver struct {
	order    *orderpage.Service
	identity IdentityResolver
	token    TokenSource
	meta     Meta
}

func New(o *orderpage.Service, identity IdentityResolver, token TokenSource, meta Meta) *Resolver {
	return &Resolver{order: o, identity: identity, token: token, meta: meta}
}

type fullResult struct {
	page  *resolve.Page
	order *orderpage.OrderData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "order" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveOrder(ctx, site, req)
	if err != nil {
		return mapOrderError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.order == nil {
		return fullResult{}, errors.New("pagewire/order: no order service wired")
	}
	return r.resolveOrder(ctx, site, req)
}

func (r *Resolver) resolveOrder(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	lang := r.effectiveLang(langFromPath(req.Path))
	identity, err := r.identityOf(ctx, req)
	if err != nil {
		return fullResult{}, err
	}
	rest := stripLangPrefix(req.Path)
	segs := strings.Split(strings.TrimPrefix(rest, "/"), "/")

	var data orderpage.OrderData
	canonical := r.langPrefix(lang) + "/user/orders"
	if len(segs) >= 3 && segs[0] == "user" && segs[1] == "order_info" {
		data, err = r.order.Detail(ctx, lang, segs[2], identity)
		canonical = r.langPrefix(lang) + "/user/order_info/" + segs[2]
	} else {
		data, err = r.order.List(ctx, lang, identity)
	}
	if err != nil {
		return fullResult{}, err
	}
	title := "我的订单"
	if r.meta.SiteName != "" {
		title = "我的订单 - " + r.meta.SiteName
	}
	return fullResult{
		page:  &resolve.Page{Template: r.theme(site) + "/order_index", Title: title, Canonical: canonical, Data: resolve.PageData{}},
		order: &data,
	}, nil
}

func (r *Resolver) identityOf(ctx context.Context, req resolve.Request) (orderpage.Identity, error) {
	token := ""
	if r.token != nil {
		token = r.token(req)
	}
	if r.identity == nil {
		return orderpage.Identity{}, errors.New("pagewire/order: no identity resolver wired")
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

func mapOrderError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, orderpage.ErrUnauthorized):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusUnauthorized}, nil
	case errors.Is(err, orderpage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	default:
		return resolve.Result{}, err
	}
}
