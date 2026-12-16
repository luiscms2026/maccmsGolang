// Package mappage implements the D05 HTML map page model service: the /map and
// /:lang/map routes that list every category's vod, newest-update first, 120
// per page (05-ssr.md A5). It mirrors v11 app/web/controller/Map.php:44-76.
//
// The slice is a pure model builder over a single dependency boundary — the
// public vod read service (VodPublicService::list with order=time, the same
// source as GET /api/vods?order=time). It never touches the database, the
// cache store or the HTTP layer itself: it turns (lang, page) into the page
// model that the SSR template renders and that the cache gate consumes, and it
// carries the page type "category" and the invalidation tag HOME_TAG that the
// gate needs.
//
// An empty database is not an error: the read boundary returns zero items and
// the model is still renderable (an empty list, not a failure), exactly like
// v11, where a site with no vod still serves /map with an empty listing. The
// only failures that escape Build are a read error from the boundary and an
// out-of-bounds page, mirroring v11's Pagination::assertPageWithinMax.
//
// "All categories" is the absence of a type_id filter: the boundary is called
// with exactly order=time, page and per_page=120 and no type filter, matching
// v11 Map::index which passes ['order'=>'time', 'page'=>$page, 'per_page'=>120]
// and no type_id to VodPublicService::list.
package mappage

import (
	"context"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachepolicy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagination"
)

// Page, order and route constants mirroring v11 app/web/controller/Map.php.
const (
	// PerPage is the fixed page size of the HTML map page (Map::PER_PAGE = 120).
	PerPage = 120

	// OrderTime is the fixed list order: "time" maps to updated_at descending
	// (v11 ContentListOrder::COLUMNS['time'] = 'updated_at', sort desc).
	OrderTime = "time"

	// Route is the canonical cache-key route segment for /map. The language
	// prefix is split off before the route (so /zh-Hans/map and /map both key
	// on /map with a separate lang component).
	Route = "/map"

	// Module and ChannelBase are the template payload fields Map::index passes
	// to ThemeRenderer::render('map/index', ...).
	Module      = "map"
	ChannelBase = "/map"
)

// HomeTag is the page-cache invalidation tag of the map page, mirroring
// v11 PageCacheInvalidator::HOME_TAG ('home'): every content save/delete that
// invalidates the home/listing also invalidates /map, so the map page shares
// the home tag with the vod list pages (Map.php:76).
const HomeTag = "home"

// AllowedKeys is the query-key whitelist that survives into the map page's
// cache key (v11 Map::index passes ['page'] to PageCacheGate::remember).
var AllowedKeys = []string{"page"}

// Item is one vod in the map list. The map slice owns only the minimal fields
// it needs to prove ordering (the updated_at sort key) and render a list
// entry; the production public-vod read adapter maps its richer card shape
// onto this struct at the boundary.
type Item struct {
	ID        uint32    `json:"id"`
	Name      string    `json:"name"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Query is the read request the map service sends through the VodPublic
// boundary. It mirrors the array Map::index passes to VodPublicService::list
// (order/page/per_page) plus the resolved active language.
type Query struct {
	Order   string
	Page    int
	PerPage int
	Lang    string
}

// Result is the read boundary's reply, mirroring VodPublicService::list's
// {items, total, page, per_page} shape.
type Result struct {
	Items   []Item
	Total   int
	Page    int
	PerPage int
}

// VodLister is the VodPublic read boundary the map page consumes — the same
// source as GET /api/vods?order=time. The map service never reads the vod
// table directly; a production adapter wires this interface to the public vod
// read service (GORM + list cache). Returning (Result{Items: empty, Total: 0},
// nil) models an empty database, not an error.
type VodLister interface {
	List(ctx context.Context, q Query) (Result, error)
}

// Pagination is the template-facing page metadata (v11 ResolvesPageContext::
// paginationOf): page, per_page, total and ceil(total/per_page).
type Pagination struct {
	Page       int `json:"page"`
	PerPage    int `json:"per_page"`
	Total      int `json:"total"`
	TotalPages int `json:"total_pages"`
}

// Model is the /map page model. It carries both halves the page needs:
//
//   - the cache-gate half (page type, invalidation tags, route, language and
//     query-key whitelist) so the integrator can hand it straight to the
//     cache gate and licence issuer;
//   - the template half (module, channel base, items, pagination) so the SSR
//     can render map/index.
type Model struct {
	// Cache-gate metadata.
	PageType    cachepolicy.PageType `json:"page_type"`
	Tags        []string             `json:"tags,omitempty"`
	Route       string               `json:"route"`
	Lang        string               `json:"lang"`
	AllowedKeys []string             `json:"allowed_keys,omitempty"`

	// Template data.
	Module      string     `json:"module"`
	ChannelBase string     `json:"channel_base"`
	Items       []Item     `json:"items"`
	Pagination  Pagination `json:"pagination"`
}

// Service builds the /map page model through a VodPublic read boundary.
type Service struct {
	list VodLister
}

// New returns a map Service over the given read boundary. A nil lister models
// an empty database (the same degradation the resolve slice applies to a nil
// content provider): Build returns a renderable empty model rather than an
// error, so a missing production adapter can never take the map page down.
func New(list VodLister) *Service {
	return &Service{list: list}
}

// Build resolves (lang, page) into the /map page model. page is clamped to at
// least 1 (v11 max(1, (int)$page)) and bounded by pagination.PageMax; the read
// request is order=time with PerPage=120. An empty result is a renderable
// empty list, never an error; a read error is passed through untouched.
func (s *Service) Build(ctx context.Context, lang string, page int) (Model, error) {
	if page < 1 {
		page = 1
	}
	if err := pagination.AssertPageWithinMax(page); err != nil {
		return Model{}, err
	}

	if s.list == nil {
		return s.model(lang, page, Result{}), nil
	}
	res, err := s.list.List(ctx, Query{Order: OrderTime, Page: page, PerPage: PerPage, Lang: lang})
	if err != nil {
		return Model{}, err
	}
	return s.model(lang, page, res), nil
}

// model assembles the Model from the read result. It always returns an empty
// (non-nil) item slice so the template's for-range over items renders nothing
// instead of erroring, and it derives the cache-gate metadata from the fixed
// page constants rather than any caller input.
func (s *Service) model(lang string, page int, res Result) Model {
	items := res.Items
	if items == nil {
		items = []Item{}
	}
	total := res.Total
	if total < 0 {
		total = 0
	}
	return Model{
		PageType:    cachepolicy.PageCategory,
		Tags:        []string{HomeTag},
		Route:       Route,
		Lang:        lang,
		AllowedKeys: AllowedKeys,
		Module:      Module,
		ChannelBase: ChannelBase,
		Items:       items,
		Pagination: Pagination{
			Page:       page,
			PerPage:    PerPage,
			Total:      total,
			TotalPages: totalPages(total, PerPage),
		},
	}
}

// totalPages mirrors v11 ResolvesPageContext::paginationOf():
// ceil(total / perPage), 0 when perPage is not positive.
func totalPages(total, perPage int) int {
	if perPage <= 0 {
		return 0
	}
	return (total + perPage - 1) / perPage
}
