// Package manga is the pagewire adapter for the MANGA01 manga browsing service
// (server/service/ssr/mangapage). It turns the mangapage.Service into a
// resolve.ContentResolver for the manga index (/manga), detail (/manga/{id})
// and chapter (/manga/{id}/{sid}/{nid}) routes.
//
// Manga has no show verification wall; the detail password wall and the
// chapter read permission are pre-checked inside mangapage. This adapter only
// does route dispatch + SEO + error mapping.
//
// Wiring notes for W07: resolve.matchRoute only matches the two-segment detail
// shape, so `/manga` (index) and `/manga/{id}/{sid}/{nid}` (chapter) 404 before
// any ContentResolver is reached — the integrator must extend matchRoute.
// resolve.PageData has no `Mangas` field yet.
package manga

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/mangapage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type TokenSource func(req resolve.Request) string
type IdentityResolver func(ctx context.Context, memberToken string) (mangapage.Identity, error)

type Resolver struct {
	manga    *mangapage.Service
	identity IdentityResolver
	token    TokenSource
	meta     Meta
}

func New(manga *mangapage.Service, identity IdentityResolver, token TokenSource, meta Meta) *Resolver {
	return &Resolver{manga: manga, identity: identity, token: token, meta: meta}
}

type fullResult struct {
	page  *resolve.Page
	manga *mangapage.MangaData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "manga" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveManga(ctx, site, req)
	if err != nil {
		return mapMangaError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.manga == nil {
		return fullResult{}, errors.New("pagewire/manga: no manga service wired")
	}
	return r.resolveManga(ctx, site, req)
}

func (r *Resolver) resolveManga(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	kind, id, sid, nid, ok := parseMangaPath(req.Path)
	if !ok {
		return fullResult{}, mangapage.ErrNotFound
	}
	lang := r.effectiveLang(langFromPath(req.Path))

	switch kind {
	case mangaKindList:
		return r.list(ctx, site, lang, req)
	case mangaKindChapter:
		return r.chapter(ctx, site, lang, id, sid, nid, req)
	default:
		return r.detail(ctx, site, lang, id, req)
	}
}

func (r *Resolver) list(ctx context.Context, site *resolve.Site, lang string, req resolve.Request) (fullResult, error) {
	identity, err := r.identityOf(ctx, req)
	if err != nil {
		return fullResult{}, err
	}
	data, err := r.manga.List(ctx, lang, req.Query, identity)
	if err != nil {
		return fullResult{}, err
	}
	title := "漫画"
	if r.meta.SiteName != "" {
		title = "漫画 - " + r.meta.SiteName
	}
	canonical := r.langPrefix(lang) + "/manga"
	if len(data.ListQuery) > 0 {
		canonical = canonical + "?" + listQueryString(data.ListQuery)
	}
	return fullResult{
		page:  &resolve.Page{Template: r.theme(site) + "/manga_index", Title: title, Canonical: canonical, Data: resolve.PageData{}},
		manga: &data,
	}, nil
}

func (r *Resolver) detail(ctx context.Context, site *resolve.Site, lang, id string, req resolve.Request) (fullResult, error) {
	identity, err := r.identityOf(ctx, req)
	if err != nil {
		return fullResult{}, err
	}
	data, err := r.manga.Detail(ctx, lang, id, identity)
	if err != nil {
		return fullResult{}, err
	}
	title, description, canonical := "", "", ""
	if data.Manga != nil {
		title = data.Manga.Name
		description = data.Manga.Blurb
		canonical = r.langPrefix(lang) + data.Manga.URL
	}
	if title != "" && r.meta.SiteName != "" {
		title = title + " - " + r.meta.SiteName
	}
	return fullResult{
		page:  &resolve.Page{Template: r.theme(site) + "/manga_detail", Title: title, Description: description, Canonical: canonical, Data: resolve.PageData{}},
		manga: &data,
	}, nil
}

func (r *Resolver) chapter(ctx context.Context, site *resolve.Site, lang, id string, sid, nid int, req resolve.Request) (fullResult, error) {
	identity, err := r.identityOf(ctx, req)
	if err != nil {
		return fullResult{}, err
	}
	data, err := r.manga.Chapter(ctx, lang, id, sid, nid, identity)
	if err != nil {
		return fullResult{}, err
	}
	title := ""
	if data.Manga != nil {
		title = data.Manga.Name
	}
	if title != "" && r.meta.SiteName != "" {
		title = title + " - " + r.meta.SiteName
	}
	canonical := r.langPrefix(lang) + "/manga/" + id + "/" + strconv.Itoa(sid) + "/" + strconv.Itoa(nid)
	return fullResult{
		page:  &resolve.Page{Template: r.theme(site) + "/manga_chapter", Title: title, Canonical: canonical, Data: resolve.PageData{}},
		manga: &data,
	}, nil
}

func (r *Resolver) identityOf(ctx context.Context, req resolve.Request) (mangapage.Identity, error) {
	token := ""
	if r.token != nil {
		token = r.token(req)
	}
	if r.identity == nil {
		if token == "" {
			return mangapage.Guest, nil
		}
		return mangapage.Identity{}, errors.New("pagewire/manga: no identity resolver wired")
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

type mangaKind int

const (
	mangaKindList mangaKind = iota
	mangaKindDetail
	mangaKindChapter
)

func parseMangaPath(path string) (mangaKind, string, int, int, bool) {
	rest := stripLangPrefix(path)
	segs := strings.Split(strings.TrimPrefix(rest, "/"), "/")
	if len(segs) == 0 || segs[0] != "manga" {
		return mangaKindList, "", 0, 0, false
	}
	switch len(segs) {
	case 1:
		return mangaKindList, "", 0, 0, true
	case 2:
		id := strings.TrimSuffix(segs[1], ".html")
		if id == "" {
			return mangaKindDetail, "", 0, 0, false
		}
		return mangaKindDetail, id, 0, 0, true
	case 4:
		id := segs[1]
		sid, e1 := strconv.Atoi(segs[2])
		nid, e2 := strconv.Atoi(segs[3])
		if e1 != nil || e2 != nil || id == "" {
			return mangaKindChapter, "", 0, 0, false
		}
		return mangaKindChapter, id, sid, nid, true
	default:
		return mangaKindList, "", 0, 0, false
	}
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

func mapMangaError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, mangapage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	case errors.Is(err, mangapage.ErrForbidden):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusForbidden}, nil
	case errors.Is(err, mangapage.ErrValidationFailed):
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
