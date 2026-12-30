// Package plot is the pagewire adapter for the PLOT01 episode-plot channel
// (server/service/ssr/plotpage). It turns the plotpage.Service into a
// resolve.ContentResolver for /plot (list), /plot/search (search) and
// /plot/{id} (detail).
//
// Wiring notes for W07: resolve.matchRoute only matches the two-segment detail
// shape, so /plot (list) and /plot/search 404 before any ContentResolver is
// reached — extend matchRoute. resolve.PageData has no `Plots` field yet.
package plot

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/plotpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type TokenSource func(req resolve.Request) string
type IdentityResolver func(ctx context.Context, memberToken string) (plotpage.Identity, error)

type Resolver struct {
	plot     *plotpage.Service
	identity IdentityResolver
	token    TokenSource
	meta     Meta
}

func New(plot *plotpage.Service, identity IdentityResolver, token TokenSource, meta Meta) *Resolver {
	return &Resolver{plot: plot, identity: identity, token: token, meta: meta}
}

type fullResult struct {
	page *resolve.Page
	plot *plotpage.PlotData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "plot" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolvePlot(ctx, site, req)
	if err != nil {
		return mapPlotError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.plot == nil {
		return fullResult{}, errors.New("pagewire/plot: no plot service wired")
	}
	return r.resolvePlot(ctx, site, req)
}

func (r *Resolver) resolvePlot(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	kind, id, ok := parsePlotPath(req.Path)
	if !ok {
		return fullResult{}, plotpage.ErrNotFound
	}
	lang := r.effectiveLang(langFromPath(req.Path))

	switch kind {
	case plotKindDetail:
		return r.detail(ctx, site, lang, id, req)
	default:
		return r.list(ctx, site, lang, req)
	}
}

func (r *Resolver) list(ctx context.Context, site *resolve.Site, lang string, req resolve.Request) (fullResult, error) {
	wd := strings.TrimSpace(firstQuery(req.Query, "wd"))
	page := 1
	if v := firstQuery(req.Query, "page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return fullResult{}, plotpage.ErrValidationFailed
		}
		page = n
	}
	identity, err := r.identityOf(ctx, req)
	if err != nil {
		return fullResult{}, err
	}
	data, err := r.plot.List(ctx, lang, page, 30, wd, identity)
	if err != nil {
		return fullResult{}, err
	}
	title := "剧情"
	if wd != "" {
		title = wd + " - 剧情"
	}
	if r.meta.SiteName != "" {
		title = title + " - " + r.meta.SiteName
	}
	canonical := r.langPrefix(lang) + "/plot"
	if wd != "" {
		canonical = canonical + "/search?wd=" + escape(wd)
	}
	return fullResult{
		page: &resolve.Page{Template: r.theme(site) + "/plot_index", Title: title, Canonical: canonical, Data: resolve.PageData{}},
		plot: &data,
	}, nil
}

func (r *Resolver) detail(ctx context.Context, site *resolve.Site, lang, id string, req resolve.Request) (fullResult, error) {
	identity, err := r.identityOf(ctx, req)
	if err != nil {
		return fullResult{}, err
	}
	data, err := r.plot.Detail(ctx, lang, id, identity)
	if err != nil {
		return fullResult{}, err
	}
	title := ""
	description := ""
	if data.Vod != nil {
		title = data.Vod.Name
		description = data.Vod.Blurb
	}
	if title != "" && r.meta.SiteName != "" {
		title = title + " - " + r.meta.SiteName
	}
	return fullResult{
		page: &resolve.Page{Template: r.theme(site) + "/plot_detail", Title: title, Description: description, Canonical: r.langPrefix(lang) + "/plot/" + id, Data: resolve.PageData{}},
		plot: &data,
	}, nil
}

func (r *Resolver) identityOf(ctx context.Context, req resolve.Request) (plotpage.Identity, error) {
	token := ""
	if r.token != nil {
		token = r.token(req)
	}
	if r.identity == nil {
		if token == "" {
			return plotpage.Guest, nil
		}
		return plotpage.Identity{}, errors.New("pagewire/plot: no identity resolver wired")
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

type plotKind int

const (
	plotKindList plotKind = iota
	plotKindDetail
)

func parsePlotPath(path string) (plotKind, string, bool) {
	rest := stripLangPrefix(path)
	segs := strings.Split(strings.TrimPrefix(rest, "/"), "/")
	if len(segs) == 0 || segs[0] != "plot" {
		return plotKindList, "", false
	}
	switch len(segs) {
	case 1: // /plot
		return plotKindList, "", true
	case 2: // /plot/search or /plot/{id}
		if segs[1] == "search" {
			return plotKindList, "", true
		}
		id := strings.TrimSuffix(segs[1], ".html")
		if id == "" {
			return plotKindDetail, "", false
		}
		return plotKindDetail, id, true
	default:
		return plotKindList, "", false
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

func mapPlotError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, plotpage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	case errors.Is(err, plotpage.ErrForbidden):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusForbidden}, nil
	case errors.Is(err, plotpage.ErrValidationFailed):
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
