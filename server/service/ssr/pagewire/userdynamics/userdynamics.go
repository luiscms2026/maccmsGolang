// Package userdynamics is the pagewire adapter for the USERDYNAMICS01 member
// dynamics service (server/service/ssr/userdynamicspage). It turns
// userdynamicspage.Service into a resolve.ContentResolver for /user/favs and
// /user/ulog (private, NoStore).
package userdynamics

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/userdynamicspage"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type TokenSource func(req resolve.Request) string
type IdentityResolver func(ctx context.Context, memberToken string) (userdynamicspage.Identity, error)

type Resolver struct {
	ud       *userdynamicspage.Service
	identity IdentityResolver
	token    TokenSource
	meta     Meta
}

func New(u *userdynamicspage.Service, identity IdentityResolver, token TokenSource, meta Meta) *Resolver {
	return &Resolver{ud: u, identity: identity, token: token, meta: meta}
}

type fullResult struct {
	page *resolve.Page
	ud   *userdynamicspage.RecordData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "userdynamics" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveUD(ctx, site, req)
	if err != nil {
		return mapUDError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.ud == nil {
		return fullResult{}, errors.New("pagewire/userdynamics: no service wired")
	}
	return r.resolveUD(ctx, site, req)
}

func (r *Resolver) resolveUD(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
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
	rest := stripLangPrefix(req.Path)
	segs := strings.Split(strings.TrimPrefix(rest, "/"), "/")
	isFavs := len(segs) >= 2 && segs[1] == "favs"

	var data userdynamicspage.RecordData
	if isFavs {
		data, err = r.ud.Favs(ctx, lang, identity, page, 20)
	} else {
		data, err = r.ud.History(ctx, lang, identity, page, 20)
	}
	if err != nil {
		return fullResult{}, err
	}
	title := "我的收藏"
	if !isFavs {
		title = "浏览记录"
	}
	if r.meta.SiteName != "" {
		title = title + " - " + r.meta.SiteName
	}
	canonical := r.langPrefix(lang) + "/user/ulog"
	if isFavs {
		canonical = r.langPrefix(lang) + "/user/favs"
	}
	return fullResult{
		page: &resolve.Page{Template: r.theme(site) + "/userdynamics_index", Title: title, Canonical: canonical, Data: resolve.PageData{}},
		ud:   &data,
	}, nil
}

func (r *Resolver) identityOf(ctx context.Context, req resolve.Request) (userdynamicspage.Identity, error) {
	token := ""
	if r.token != nil {
		token = r.token(req)
	}
	if r.identity == nil {
		return userdynamicspage.Identity{}, errors.New("pagewire/userdynamics: no identity resolver wired")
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

func mapUDError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, userdynamicspage.ErrUnauthorized):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusUnauthorized}, nil
	case errors.Is(err, userdynamicspage.ErrNotFound):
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
