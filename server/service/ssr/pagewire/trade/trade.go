// Package trade is the pagewire adapter for the TRADE01 member trade/pay-config
// service (server/service/ssr/tradepage). It turns tradepage.Service into a
// resolve.ContentResolver for /user/trade and /user/pay (private, NoStore).
package trade

import (
	"context"
	"errors"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/tradepage"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type TokenSource func(req resolve.Request) string
type IdentityResolver func(ctx context.Context, memberToken string) (tradepage.Identity, error)

type Resolver struct {
	trade    *tradepage.Service
	identity IdentityResolver
	token    TokenSource
	meta     Meta
}

func New(t *tradepage.Service, identity IdentityResolver, token TokenSource, meta Meta) *Resolver {
	return &Resolver{trade: t, identity: identity, token: token, meta: meta}
}

type fullResult struct {
	page  *resolve.Page
	trade *tradepage.TradeData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "trade" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveTrade(ctx, site, req)
	if err != nil {
		return mapTradeError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.trade == nil {
		return fullResult{}, errors.New("pagewire/trade: no service wired")
	}
	return r.resolveTrade(ctx, site, req)
}

func (r *Resolver) resolveTrade(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	lang := r.effectiveLang(langFromPath(req.Path))
	identity, err := r.identityOf(ctx, req)
	if err != nil {
		return fullResult{}, err
	}
	data, err := r.trade.Balance(ctx, lang, identity)
	if err != nil {
		return fullResult{}, err
	}
	title := "我的钱包"
	if r.meta.SiteName != "" {
		title = "我的钱包 - " + r.meta.SiteName
	}
	return fullResult{
		page:  &resolve.Page{Template: r.theme(site) + "/trade_index", Title: title, Canonical: r.langPrefix(lang) + "/user/trade", Data: resolve.PageData{}},
		trade: &data,
	}, nil
}

func (r *Resolver) identityOf(ctx context.Context, req resolve.Request) (tradepage.Identity, error) {
	token := ""
	if r.token != nil {
		token = r.token(req)
	}
	if r.identity == nil {
		return tradepage.Identity{}, errors.New("pagewire/trade: no identity resolver wired")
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

func mapTradeError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, tradepage.ErrUnauthorized):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusUnauthorized}, nil
	case errors.Is(err, tradepage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	default:
		return resolve.Result{}, err
	}
}
