// Package play is the pagewire adapter for the PLAY01 play/download service
// (server/service/ssr/playpage). It turns playpage.Service into a
// resolve.ContentResolver for /play/{id}/{sid}/{nid} and /down/{id}/{sid}/{nid}.
//
// Wiring notes for W07: resolve.matchRoute matches /play and /down as detail
// kinds, so route.Kind == "play" / "down". resolve.PageData has no `Play` field.
package play

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/playpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type TokenSource func(req resolve.Request) string
type IdentityResolver func(ctx context.Context, memberToken string) (playpage.Identity, error)

type Resolver struct {
	play     *playpage.Service
	identity IdentityResolver
	token    TokenSource
	meta     Meta
}

func New(p *playpage.Service, identity IdentityResolver, token TokenSource, meta Meta) *Resolver {
	return &Resolver{play: p, identity: identity, token: token, meta: meta}
}

type fullResult struct {
	page *resolve.Page
	play *playpage.PlayData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "play" && route.Kind != "down" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolvePlay(ctx, site, req, route.Kind)
	if err != nil {
		return mapPlayError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.play == nil {
		return fullResult{}, errors.New("pagewire/play: no service wired")
	}
	kind := "play"
	if strings.Contains(req.Path, "/down/") {
		kind = "down"
	}
	return r.resolvePlay(ctx, site, req, kind)
}

func (r *Resolver) resolvePlay(ctx context.Context, site *resolve.Site, req resolve.Request, kind string) (fullResult, error) {
	lang := r.effectiveLang(langFromPath(req.Path))
	identity, err := r.identityOf(ctx, req)
	if err != nil {
		return fullResult{}, err
	}
	rest := stripLangPrefix(req.Path)
	segs := strings.Split(strings.TrimPrefix(rest, "/"), "/")
	if len(segs) != 4 {
		return fullResult{}, playpage.ErrNotFound
	}
	id := segs[1]
	sid, e1 := strconv.Atoi(segs[2])
	nid, e2 := strconv.Atoi(segs[3])
	if e1 != nil || e2 != nil {
		return fullResult{}, playpage.ErrNotFound
	}

	var data playpage.PlayData
	if kind == "down" {
		data, err = r.play.Down(ctx, lang, id, sid, nid, identity)
	} else {
		data, err = r.play.Play(ctx, lang, id, sid, nid, identity)
	}
	if err != nil {
		return fullResult{}, err
	}
	title := "播放"
	if kind == "down" {
		title = "下载"
	}
	if r.meta.SiteName != "" {
		title = title + " - " + r.meta.SiteName
	}
	return fullResult{
		page: &resolve.Page{Template: r.theme(site) + "/play_index", Title: title, Canonical: r.langPrefix(lang) + "/" + kind + "/" + id + "/" + strconv.Itoa(sid) + "/" + strconv.Itoa(nid), Data: resolve.PageData{}},
		play: &data,
	}, nil
}

func (r *Resolver) identityOf(ctx context.Context, req resolve.Request) (playpage.Identity, error) {
	token := ""
	if r.token != nil {
		token = r.token(req)
	}
	if r.identity == nil {
		if token == "" {
			return playpage.Guest, nil
		}
		return playpage.Identity{}, errors.New("pagewire/play: no identity resolver wired")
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

func mapPlayError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, playpage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	case errors.Is(err, playpage.ErrForbidden):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusForbidden}, nil
	default:
		return resolve.Result{}, err
	}
}
