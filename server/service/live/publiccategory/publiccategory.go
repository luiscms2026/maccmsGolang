// Package publiccategory implements the D13 live-category public read slice:
// LiveCategoryPublicService.List (v11
// app/common/service/LiveCategoryPublicService.php) — the data assembly behind
// GET /api/live-categories.
//
// It owns exactly the rules named in the task and nothing else:
//
//   - the list-query validation (page/per_page are the only allowed top-level
//     keys; any unknown key → validation_failed 422; page ∈ [1, PageMax];
//     per_page ∈ [1, 100]);
//   - the public visibility decision, a single condition — status == 1 — with
//     no dependence on anything else (live_category has no recycled_at, so
//     there is no soft-delete condition either);
//   - the field trimming to id/name/en/pic only (Sort/Status are assembly
//     inputs and are dropped from the public item);
//   - the ordering sort ASC, id ASC;
//   - the 300s list cache (v11 CacheKey) applied to pages 1..MaxCachedPage;
//     pages above MaxCachedPage are built directly without touching the cache.
//
// It is deliberately distinct from the sibling live/category package (the
// admin CRUD slice) and live/gorm's CategoryStore: both of those List methods
// return ALL categories without a status filter, because the admin list must
// show disabled categories. This package is the public read slice that filters
// status==1 and trims the fields.
//
// The package is self-contained and side-effect free. Persistence is expressed
// through the Store interface and the cache through the Cache interface, so a
// GORM adapter (gorm_store.go in this package) and a Valkey CacheKey adapter
// can be plugged in by the integrator without touching this package; until
// then tests run against an in-memory store and cache with synthetic values.
// The HTTP/route 422 mapping and the shared response envelope are left to the
// integrator.
package publiccategory

import (
	"context"
	"sort"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/sources"
)

// CodeValidationFailed is the generic 422 machine code for every list-query
// validation rejection in this slice (v11 ErrorCode::ValidationFailed). It is
// aliased from the shared vod/sources guard package to keep one definition.
const CodeValidationFailed = sources.CodeValidationFailed

// ValidationError is a structured validation failure carrying the single
// machine code CodeValidationFailed.
type ValidationError = sources.ValidationError

// ValidationCode returns the machine code of a ValidationError, or "" if err is
// not one. It is the cheap assertion hook for tests and HTTP adapters.
func ValidationCode(err error) string {
	return sources.ValidationCode(err)
}

// Code returns the v11 machine code for err: "validation_failed" for a
// ValidationError, and "" otherwise (so a store error stays a 500, never a
// 422). This slice has no 404 (there is no category detail endpoint, only the
// list).
func Code(err error) string {
	return ValidationCode(err)
}

// Pagination bounds, defaults and cache knobs mirroring v11 Pagination and
// LiveCategoryPublicService constants.
const (
	// PageMax is the `page` upper bound (v11 Pagination::PAGE_MAX, issue #1249).
	PageMax = 1000000000
	// PageDefault is the `page` value when the key is absent.
	PageDefault = 1
	// PerPageMax is the `per_page` upper bound (v11 `between:1,100`).
	PerPageMax = 100
	// PerPageDefault is the `per_page` value when the key is absent.
	PerPageDefault = 20
	// MaxCachedPage is the highest page served from the cache (v11
	// LiveCategoryPublicService::MAX_CACHED_PAGE); pages above it are built
	// directly without a cache round-trip.
	MaxCachedPage = 10
	// CacheTTL is the list cache TTL (v11
	// LiveCategoryPublicService::CACHE_TTL = 300 seconds).
	CacheTTL = 300 * time.Second
)

// Status is the two-state on/off-shelf status of a live category
// (live_category.status, tinyint: 0=停用/disabled, 1=启用/enabled).
const (
	// StatusDisabled is 停用 (0): the category is disabled and invisible on the
	// public API.
	StatusDisabled uint8 = 0
	// StatusEnabled is 启用 (1): the category is enabled and publicly visible.
	StatusEnabled uint8 = 1
)

// visibleCategory reports whether a category is publicly visible: status==1.
// This is the ONLY condition v11 applies (LiveCategoryPublicService::buildList
// is `Db::name('live_category')->where('status', 1)`), with no recycled_at
// soft-delete condition because live_category has no such column.
func visibleCategory(status uint8) bool {
	return status == StatusEnabled
}

// listAllowedKeys are the only top-level keys accepted by
// GET /api/live-categories (v11
// LiveCategoryPublicService::ALLOWED_QUERY_KEYS).
var listAllowedKeys = map[string]struct{}{
	"page": {}, "per_page": {},
}

// PublicCategory is the public list-item shape (v11 buildList's items mapping:
// id, name, en, pic). Field names mirror the v11 JSON keys; Sort and Status are
// assembly inputs and are deliberately absent so the public item carries
// exactly the four keys.
type PublicCategory struct {
	ID   uint32 `json:"id"`
	Name string `json:"name"`
	En   string `json:"en"`
	Pic  string `json:"pic"`
}

// PublicCategoryPage is the public list result (v11 list()'s
// {items,total,page,per_page}).
type PublicCategoryPage struct {
	Items   []PublicCategory `json:"items"`
	Total   int              `json:"total"`
	Page    int              `json:"page"`
	PerPage int              `json:"per_page"`
}

// ListQuery is the normalized, validated list query. Page and PerPage are
// already within their bounds.
type ListQuery struct {
	Page    int
	PerPage int
}

// CategoryRow is the raw live_category row this slice reads. Sort and Status
// are carried so the service can apply the single visibility condition and the
// sort ASC/id ASC ordering; they are dropped from the public item.
type CategoryRow struct {
	ID     uint32
	Sort   uint32
	Status uint8
	Name   string
	En     string
	Pic    string
}

// Store is the persistence boundary for the public category read slice. A GORM
// adapter (GormStore in this package) implements it in production against the
// live_category table; MemoryStore backs tests and local dev.
type Store interface {
	// List returns every live_category row. It does NOT apply visibility or
	// ordering: visibility is the service's rule (status==1) and the list
	// ordering (sort ASC, id ASC) is assembly, owned by the service. Rows carry
	// Status and Sort so the service can apply both.
	List(ctx context.Context) ([]CategoryRow, error)
}

// Cache is the 300s list cache (v11 CacheKey make/get/put in
// LiveCategoryPublicService::list), keyed by (page, perPage). Get returns
// (value, found) so a cached empty page stays distinguishable from "not
// cached"; Set stores for CacheTTL. A cache read failure is a miss (v11
// CacheKey::get returns null on Valkey failure) and a cache write failure is
// silently dropped (v11 CacheKey::put) — the adapter owns that degradation, so
// neither method returns an error. The production adapter is the 16-domain
// Valkey CacheKey keyed live_category:v<ver>:_:list:<page>:<per_page>;
// MemoryCache backs tests.
type Cache interface {
	Get(ctx context.Context, page, perPage int) (*PublicCategoryPage, bool)
	Set(ctx context.Context, page, perPage int, value PublicCategoryPage)
}

// Service implements the D13 live-category public read slice
// (LiveCategoryPublicService.List).
type Service struct {
	store Store
	cache Cache
}

// New returns a Service backed by the given store and cache. A nil cache is
// accepted (every List then builds directly, never caching) so a caller that
// has not wired a cache adapter yet still gets correct results.
func New(store Store, cache Cache) *Service {
	return &Service{store: store, cache: cache}
}

// NormalizeListQuery validates and normalizes the raw GET /api/live-categories
// query parameters (v11 LiveCategoryPublicListValidate +
// LiveCategoryPublicService::list's cast). raw maps query keys to their single
// string values. Rules:
//
//   - any key outside page/per_page is rejected with validation_failed (v11
//     assertNoUnknownKeys);
//   - page defaults to 1 and must be in [1, PageMax];
//   - per_page defaults to 20 and must be in [1, PerPageMax].
//
// Every rejection carries the single machine code validation_failed (422). The
// returned query is the validated input for Service.List.
func NormalizeListQuery(raw map[string]string) (ListQuery, error) {
	if err := assertNoUnknownKeys(raw); err != nil {
		return ListQuery{}, err
	}

	page, err := intParam(raw, "page", PageDefault, 1, PageMax)
	if err != nil {
		return ListQuery{}, err
	}

	perPage, err := intParam(raw, "per_page", PerPageDefault, 1, PerPageMax)
	if err != nil {
		return ListQuery{}, err
	}

	return ListQuery{Page: page, PerPage: perPage}, nil
}

// List returns one page of visible live categories. q must be a validated query
// from NormalizeListQuery (the HTTP adapter maps the validation error to 422
// before calling here, matching v11's controller→service split). Visibility is
// the single reused condition (status==1); ordering is sort ASC, id ASC; items
// are trimmed to id/name/en/pic. Pages 1..MaxCachedPage are served through the
// cache (300s TTL); pages above MaxCachedPage are built directly.
func (s *Service) List(ctx context.Context, q ListQuery) (PublicCategoryPage, error) {
	if q.Page > MaxCachedPage || s.cache == nil {
		return s.buildList(ctx, q.Page, q.PerPage)
	}

	if cached, ok := s.cache.Get(ctx, q.Page, q.PerPage); ok {
		return *cached, nil
	}

	result, err := s.buildList(ctx, q.Page, q.PerPage)
	if err != nil {
		return PublicCategoryPage{}, err
	}
	s.cache.Set(ctx, q.Page, q.PerPage, result)
	return result, nil
}

// buildList assembles one page from the store: filter status==1, order
// sort ASC/id ASC, count the total over the visible set, paginate and trim
// fields (v11 LiveCategoryPublicService::buildList).
func (s *Service) buildList(ctx context.Context, page, perPage int) (PublicCategoryPage, error) {
	rows, err := s.store.List(ctx)
	if err != nil {
		return PublicCategoryPage{}, err
	}

	visible := make([]CategoryRow, 0, len(rows))
	for _, r := range rows {
		if visibleCategory(r.Status) {
			visible = append(visible, r)
		}
	}

	orderRows(visible)
	total := len(visible)

	return PublicCategoryPage{
		Items:   paginate(visible, page, perPage),
		Total:   total,
		Page:    page,
		PerPage: perPage,
	}, nil
}

// assertNoUnknownKeys mirrors LiveCategoryPublicService::assertNoUnknownKeys:
// any top-level key outside page/per_page is rejected.
func assertNoUnknownKeys(raw map[string]string) error {
	for k := range raw {
		if _, ok := listAllowedKeys[k]; !ok {
			return &ValidationError{Code: CodeValidationFailed}
		}
	}
	return nil
}

// intParam parses a single query integer with v11 Pagination semantics: an
// absent key yields def, a present key must be an integer within [min, max].
// Go parses strictly (strconv.Atoi); PHP's loose is_numeric coercion of
// "1.5"/"1e2" and its empty-string→0 cast are typing artifacts this slice does
// not reproduce (matching the pagination and live/public slices).
func intParam(raw map[string]string, key string, def, min, max int) (int, error) {
	v, present := raw[key]
	if !present {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < min || n > max {
		return 0, &ValidationError{Code: CodeValidationFailed}
	}
	return n, nil
}

// orderRows orders rows in place to mirror v11 buildList's ORDER BY sort ASC,
// id ASC. It is a stable sort so an adapter that already ordered in SQL keeps
// its order.
func orderRows(rows []CategoryRow) {
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Sort != rows[j].Sort {
			return rows[i].Sort < rows[j].Sort
		}
		return rows[i].ID < rows[j].ID
	})
}

// paginate slices the already-ordered visible rows into one page. page is
// 1-based and validated; an out-of-range page yields an empty slice with the
// correct total preserved by the caller.
func paginate(rows []CategoryRow, page, perPage int) []PublicCategory {
	start := (page - 1) * perPage
	if start >= len(rows) {
		return []PublicCategory{}
	}
	end := start + perPage
	if end > len(rows) {
		end = len(rows)
	}
	items := make([]PublicCategory, 0, end-start)
	for _, r := range rows[start:end] {
		items = append(items, toPublic(r))
	}
	return items
}

// toPublic maps a raw row to its public item, trimming to exactly id/name/en/pic
// (v11 buildList's items mapping). Sort/Status are dropped.
func toPublic(r CategoryRow) PublicCategory {
	return PublicCategory{ID: r.ID, Name: r.Name, En: r.En, Pic: r.Pic}
}
