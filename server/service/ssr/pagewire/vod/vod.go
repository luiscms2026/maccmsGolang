// Package vod is the pagewire adapter for the VOD01 video browsing service
// (server/service/ssr/vodpage). It turns the vodpage.Service into a
// resolve.ContentResolver for /vod (index), /vod/{id} (detail) and
// /play/{id}/{sid}/{nid} (play).
//
// Wiring notes for W07: resolve.matchRoute only matches the two-segment detail
// shape, so /vod (index) 404s before any ContentResolver is reached — extend
// matchRoute. resolve.PageData has no `Vods` field yet.
package vod

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/vodpage"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type TokenSource func(req resolve.Request) string
type IdentityResolver func(ctx context.Context, memberToken string) (vodpage.Identity, error)

type Resolver struct {
	vod      *vodpage.Service
	identity IdentityResolver
	token    TokenSource
	meta     Meta
}

func New(vod *vodpage.Service, identity IdentityResolver, token TokenSource, meta Meta) *Resolver {
	return &Resolver{vod: vod, identity: identity, token: token, meta: meta}
}

type fullResult struct {
	page *resolve.Page
	vod  *vodpage.VodData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "vod" && route.Kind != "play" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveVod(ctx, site, req)
	if err != nil {
		return mapVodError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.vod == nil {
		return fullResult{}, errors.New("pagewire/vod: no vod service wired")
	}
	return r.resolveVod(ctx, site, req)
}

func (r *Resolver) resolveVod(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	kind, id, sid, nid, ok := parseVodPath(req.Path)
	if !ok {
		return fullResult{}, vodpage.ErrNotFound
	}
	lang := r.effectiveLang(langFromPath(req.Path))

	switch kind {
	case vodKindPlay:
		return r.play(ctx, site, lang, id, sid, nid, req)
	case vodKindDetail:
		return r.detail(ctx, site, lang, id, req)
	default:
		return r.list(ctx, site, lang, req)
	}
}

func (r *Resolver) list(ctx context.Context, site *resolve.Site, lang string, req resolve.Request) (fullResult, error) {
	identity, err := r.identityOf(ctx, req)
	if err != nil {
		return fullResult{}, err
	}
	data, err := r.vod.List(ctx, lang, req.Query, identity)
	if err != nil {
		return fullResult{}, err
	}
	title := "视频"
	if r.meta.SiteName != "" {
		title = "视频 - " + r.meta.SiteName
	}
	canonical := r.langPrefix(lang) + "/vod"
	if len(data.ListQuery) > 0 {
		canonical = canonical + "?" + listQueryString(data.ListQuery)
	}
	return fullResult{page: &resolve.Page{Template: r.theme(site) + "/vod_index", Title: title, Canonical: canonical, Data: resolve.PageData{}}, vod: &data}, nil
}

func (r *Resolver) detail(ctx context.Context, site *resolve.Site, lang, id string, req resolve.Request) (fullResult, error) {
	identity, err := r.identityOf(ctx, req)
	if err != nil {
		return fullResult{}, err
	}
	data, err := r.vod.Detail(ctx, lang, id, identity)
	if err != nil {
		return fullResult{}, err
	}
	title, description, canonical := "", "", ""
	if data.Vod != nil {
		title = data.Vod.Name
		description = data.Vod.Blurb
		canonical = r.langPrefix(lang) + data.Vod.URL
	}
	if title != "" && r.meta.SiteName != "" {
		title = title + " - " + r.meta.SiteName
	}
	return fullResult{page: &resolve.Page{Template: r.theme(site) + "/vod_detail", Title: title, Description: description, Canonical: canonical, Data: resolve.PageData{}}, vod: &data}, nil
}

func (r *Resolver) play(ctx context.Context, site *resolve.Site, lang, id string, sid, nid int, req resolve.Request) (fullResult, error) {
	identity, err := r.identityOf(ctx, req)
	if err != nil {
		return fullResult{}, err
	}
	data, err := r.vod.Play(ctx, lang, id, sid, nid, identity)
	if err != nil {
		return fullResult{}, err
	}
	title := ""
	if data.Vod != nil {
		title = data.Vod.Name
	}
	if title != "" && r.meta.SiteName != "" {
		title = title + " - " + r.meta.SiteName
	}
	canonical := r.langPrefix(lang) + "/play/" + id + "/" + strconv.Itoa(sid) + "/" + strconv.Itoa(nid)
	return fullResult{page: &resolve.Page{Template: r.theme(site) + "/vod_play", Title: title, Canonical: canonical, Data: resolve.PageData{}}, vod: &data}, nil
}

func (r *Resolver) identityOf(ctx context.Context, req resolve.Request) (vodpage.Identity, error) {
	token := ""
	if r.token != nil {
		token = r.token(req)
	}
	if r.identity == nil {
		if token == "" {
			return vodpage.Guest, nil
		}
		return vodpage.Identity{}, errors.New("pagewire/vod: no identity resolver wired")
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

type vodKind int

const (
	vodKindList vodKind = iota
	vodKindDetail
	vodKindPlay
)

func parseVodPath(path string) (vodKind, string, int, int, bool) {
	rest := stripLangPrefix(path)
	segs := strings.Split(strings.TrimPrefix(rest, "/"), "/")
	if len(segs) == 0 {
		return vodKindList, "", 0, 0, false
	}
	switch segs[0] {
	case "vod":
		if len(segs) == 1 {
			return vodKindList, "", 0, 0, true
		}
		if len(segs) == 2 {
			id := strings.TrimSuffix(segs[1], ".html")
			if id == "" {
				return vodKindDetail, "", 0, 0, false
			}
			return vodKindDetail, id, 0, 0, true
		}
	case "play":
		if len(segs) == 4 {
			sid, e1 := strconv.Atoi(segs[2])
			nid, e2 := strconv.Atoi(segs[3])
			if e1 == nil && e2 == nil && segs[1] != "" {
				return vodKindPlay, segs[1], sid, nid, true
			}
		}
	}
	return vodKindList, "", 0, 0, false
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

func mapVodError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, vodpage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	case errors.Is(err, vodpage.ErrForbidden):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusForbidden}, nil
	case errors.Is(err, vodpage.ErrValidationFailed):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusUnprocessableEntity}, nil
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

func listQueryString(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(escape(m[k]))
	}
	return b.String()
}

func escape(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.':
			b.WriteByte(c)
		case c == ' ':
			b.WriteByte('+')
		default:
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0xf])
		}
	}
	return b.String()
}
