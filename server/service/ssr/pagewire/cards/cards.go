// Package cards is the pagewire adapter for the CARDS01 member-card service
// (server/service/ssr/cardspage). It turns cardspage.Service into a
// resolve.ContentResolver for /user/cards (private, NoStore).
package cards

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cardspage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type TokenSource func(req resolve.Request) string
type IdentityResolver func(ctx context.Context, memberToken string) (cardspage.Identity, error)

type Resolver struct {
	cards    *cardspage.Service
	identity IdentityResolver
	token    TokenSource
	meta     Meta
}

func New(c *cardspage.Service, identity IdentityResolver, token TokenSource, meta Meta) *Resolver {
	return &Resolver{cards: c, identity: identity, token: token, meta: meta}
}

type fullResult struct {
	page  *resolve.Page
	cards *cardspage.CardsData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "cards" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveCards(ctx, site, req)
	if err != nil {
		return mapCardsError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.cards == nil {
		return fullResult{}, errors.New("pagewire/cards: no service wired")
	}
	return r.resolveCards(ctx, site, req)
}

func (r *Resolver) resolveCards(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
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
	data, err := r.cards.Cards(ctx, lang, identity, page, 20)
	if err != nil {
		return fullResult{}, err
	}
	title := "卡券"
	if r.meta.SiteName != "" {
		title = "卡券 - " + r.meta.SiteName
	}
	return fullResult{
		page:  &resolve.Page{Template: r.theme(site) + "/cards_index", Title: title, Canonical: r.langPrefix(lang) + "/user/cards", Data: resolve.PageData{}},
		cards: &data,
	}, nil
}

func (r *Resolver) identityOf(ctx context.Context, req resolve.Request) (cardspage.Identity, error) {
	token := ""
	if r.token != nil {
		token = r.token(req)
	}
	if r.identity == nil {
		return cardspage.Identity{}, errors.New("pagewire/cards: no identity resolver wired")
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

func mapCardsError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, cardspage.ErrUnauthorized):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusUnauthorized}, nil
	case errors.Is(err, cardspage.ErrNotFound):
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
