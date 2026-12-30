// Package live is the pagewire adapter for the LIVE01 live-channel browsing
// service (server/service/ssr/livepage). It turns the livepage.Service into a
// resolve.ContentResolver for the live index (/live, /{lang}/live) and live
// detail (/live/{id}, /{lang}/live/{id}) routes.
//
// Live has no show verification wall, no identity/permission boundary and no
// multilingual data (only the URL/canonical vary by language), so this adapter
// is thin: route dispatch + SEO + error mapping only.
//
// Wiring notes for W07:
//
//  1. Routes: resolve.matchRoute only matches the two-segment detail shape.
//     The index route `/live` (and `/{lang}/live`) 404s before any
//     ContentResolver is reached. The integrator must extend matchRoute so
//     `/live` routes to this Resolver with route.Kind == "live".
//  2. Page data: resolve.PageData has no `Lives` field yet. The integrator
//     must add `Lives *livepage.LiveData` (JSON tag `lives`) and map it to
//     page.data.lives. Until then ResolveFull carries the data.
//  3. Tables: the `live` main table has no Go schema slice yet (see handoff).
package live

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/livepage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

// listSize mirrors v11 Live::LIST_SIZE (48).
const listSize = 48

// pickerSize mirrors v11 Live::PICKER_SIZE (100).
const pickerSize = 100

// Meta is the page-level SEO context the Resolver needs.
type Meta struct {
	SiteName    string
	DefaultLang string
}

// Resolver adapts livepage.Service to resolve.ContentResolver.
type Resolver struct {
	live *livepage.Service
	meta Meta
}

// New returns a Resolver.
func New(live *livepage.Service, meta Meta) *Resolver {
	return &Resolver{live: live, meta: meta}
}

// fullResult is the adapter's full projection: the shared resolve.Page SEO
// envelope plus the Live data model (page.data.lives).
type fullResult struct {
	page *resolve.Page
	live *livepage.LiveData
}

// Resolve implements resolve.ContentResolver for the live routes.
func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "live" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveLive(ctx, site, req)
	if err != nil {
		return mapLiveError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

// ResolveFull returns the full projection (page + live data) for tests and for
// the integrator's resolve.PageData.Lives glue.
func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.live == nil {
		return fullResult{}, errors.New("pagewire/live: no live service wired")
	}
	return r.resolveLive(ctx, site, req)
}

func (r *Resolver) resolveLive(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	kind, id, ok := parseLivePath(req.Path)
	if !ok {
		return fullResult{}, livepage.ErrNotFound
	}
	lang := r.effectiveLang(langFromPath(req.Path))

	if kind == liveKindList {
		return r.list(ctx, site, lang, req)
	}
	return r.detail(ctx, site, lang, id)
}

func (r *Resolver) list(ctx context.Context, site *resolve.Site, lang string, req resolve.Request) (fullResult, error) {
	// validate keys cate_id/page/per_page.
	for k := range req.Query {
		if k != "cate_id" && k != "page" && k != "per_page" {
			return fullResult{}, livepage.ErrValidationFailed
		}
	}
	categories, err := r.live.Categories(ctx)
	if err != nil {
		return fullResult{}, err
	}

	cateID := (*int32)(nil)
	if v := firstQuery(req.Query, "cate_id"); v != "" {
		n, err := strconv.ParseInt(v, 10, 32)
		if err != nil || n <= 0 {
			return fullResult{}, livepage.ErrValidationFailed
		}
		x := int32(n)
		cateID = &x
	}
	if cateID == nil && len(categories) > 0 {
		x := int32(categories[0].ID)
		cateID = &x
	}

	page := 1
	if v := firstQuery(req.Query, "page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return fullResult{}, livepage.ErrValidationFailed
		}
		page = n
	}
	perPage := listSize
	if v := firstQuery(req.Query, "per_page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return fullResult{}, livepage.ErrValidationFailed
		}
		perPage = n
	}

	result, err := r.live.List(ctx, cateID, page, perPage)
	if err != nil {
		return fullResult{}, err
	}

	effectiveCateID := 0
	if cateID != nil {
		effectiveCateID = int(*cateID)
	}

	data := livepage.LiveData{
		SiteName:       r.meta.SiteName,
		Lang:           lang,
		LiveCategories: categories,
		CateID:         effectiveCateID,
		Items:          result.Items,
		Pagination: livepage.LivePagination{
			Page:       result.Page,
			PerPage:    result.PerPage,
			Total:      result.Total,
			TotalPages: totalPages(result.Total, result.PerPage),
		},
		Alternates: []livepage.LiveAlternate{{Lang: r.meta.DefaultLang, Href: "/live"}},
	}

	title := "直播"
	if r.meta.SiteName != "" {
		title = "直播 - " + r.meta.SiteName
	}
	canonical := r.langPrefix(lang) + "/live"
	return fullResult{
		page: &resolve.Page{
			Template:  r.theme(site) + "/live_index",
			Title:     title,
			Canonical: canonical,
			Data:      resolve.PageData{},
		},
		live: &data,
	}, nil
}

func (r *Resolver) detail(ctx context.Context, site *resolve.Site, lang, id string) (fullResult, error) {
	card, err := r.live.Detail(ctx, id)
	if err != nil {
		return fullResult{}, err
	}

	categories, err := r.live.Categories(ctx)
	if err != nil {
		return fullResult{}, err
	}

	// Channels in the same category (picker).
	var channels []livepage.LiveCard
	if card.CateID > 0 {
		cid := int32(card.CateID)
		res, err := r.live.List(ctx, &cid, 1, pickerSize)
		if err != nil {
			return fullResult{}, err
		}
		channels = res.Items
	}

	data := livepage.LiveData{
		SiteName:       r.meta.SiteName,
		Lang:           lang,
		Live:           card,
		LiveCategories: categories,
		Channels:       channels,
		Alternates:     []livepage.LiveAlternate{{Lang: r.meta.DefaultLang, Href: card.URL}},
	}

	title := card.Name
	if title != "" && r.meta.SiteName != "" {
		title = title + " - " + r.meta.SiteName
	}
	return fullResult{
		page: &resolve.Page{
			Template:    r.theme(site) + "/live_detail",
			Title:       title,
			Description: card.Blurb,
			Canonical:   r.langPrefix(lang) + card.URL,
			Data:        resolve.PageData{},
		},
		live: &data,
	}, nil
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

// --- route parsing ---

type liveKind int

const (
	liveKindList liveKind = iota
	liveKindDetail
)

func parseLivePath(path string) (liveKind, string, bool) {
	rest := stripLangPrefix(path)
	segs := strings.Split(strings.TrimPrefix(rest, "/"), "/")
	if len(segs) == 0 || segs[0] != "live" {
		return liveKindList, "", false
	}
	switch len(segs) {
	case 1:
		return liveKindList, "", true
	case 2:
		id := strings.TrimSuffix(segs[1], ".html")
		if id == "" {
			return liveKindDetail, "", false
		}
		return liveKindDetail, id, true
	default:
		return liveKindList, "", false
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

// --- error mapping ---

func mapLiveError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, livepage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	case errors.Is(err, livepage.ErrValidationFailed):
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

func totalPages(total int64, perPage int) int {
	if perPage <= 0 {
		return 0
	}
	return int((total + int64(perPage) - 1) / int64(perPage))
}
