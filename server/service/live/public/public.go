// Package public implements the D13 live public read slice: LivePublicService
// List/Detail/WebDetail (v11 app/common/service/LivePublicService.php) — the
// data assembly shared by GET /api/lives, GET /api/lives/{id} and the SSR
// live detail/list pages.
//
// It owns exactly the rules named in the task and nothing else:
//
//   - the list-query validation (cate_id gt:0, page ≤ PAGE_MAX, per_page 1–100,
//     unknown top-level keys rejected — v11 LivePublicListValidate +
//     LivePublicService::assertNoUnknownKeys);
//   - the public visibility decision, which is a single reused condition —
//     visibility.Visible(status) — with no dependence on the owning category's
//     status, on whether the channel has a category (cate_id=0 is still
//     visible, issue #1388) or on is_locked;
//   - the detail assembly whose urls are ordered by sort ASC and returned
//     as-is (the persisted sort values are kept verbatim, gaps are not
//     compressed — 保号语义);
//   - the single 404 for a missing or off-shelf channel, deliberately
//     indistinguishable (visibility.ErrNotFound).
//
// The visibility predicate and the 404 sentinel are reused from the sibling
// live/visibility package — this package never re-implements status==1 and
// never distinguishes "not exists" from "exists but disabled". The counter
// rules (Roll/Merge/snapshot) belong to the sibling live/hits package and are
// out of scope here: the list item only reads the four persisted hit columns
// as plain values.
//
// The package is self-contained and side-effect free. Persistence is expressed
// through the Store interface so a GORM adapter can plug the `live` and
// `live_url` tables without touching this package; until then tests run against
// an in-memory store with synthetic values. No database, cache or network is
// touched. The 300s Valkey list/detail cache (v11 CacheKey), the page-cache
// tags and the `hit` counter buffer are left to the integrator.
package public

import (
	"context"
	"errors"
	"sort"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/service/live/visibility"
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

// CodeNotFound is the v11 machine code for the 404 raised by the public detail
// and web-detail paths when a channel is missing or off-shelf.
const CodeNotFound = visibility.CodeNotFound

// ErrNotFound mirrors v11 ErrorCode::NotFound (404) for a missing or off-shelf
// channel. It is reused from live/visibility so the two failures stay a single
// indistinguishable result across the whole live domain.
var ErrNotFound = visibility.ErrNotFound

// Code returns the v11 machine code for err: "validation_failed" for a
// ValidationError, "not_found" for ErrNotFound, and "" otherwise (so a store
// error stays a 500, never a 404/422).
func Code(err error) string {
	if c := ValidationCode(err); c != "" {
		return c
	}
	if errors.Is(err, ErrNotFound) {
		return CodeNotFound
	}
	return ""
}

// Pagination bounds and defaults mirroring v11 Pagination constants (the same
// values the ssr/pagination and search/query slices use; this slice keeps its
// own copy so it stays self-contained and does not import the ssr tree).
const (
	// PageMax is the `page` upper bound (v11 Pagination::PAGE_MAX, issue #1249).
	PageMax = 1000000000
	// PageDefault is the `page` value when the key is absent.
	PageDefault = 1
	// PerPageMax is the `per_page` upper bound (v11 `between:1,100`).
	PerPageMax = 100
	// PerPageDefault is the `per_page` value when the key is absent.
	PerPageDefault = 20
)

// listAllowedKeys are the only top-level keys accepted by GET /api/lives
// (v11 LivePublicService::ALLOWED_QUERY_KEYS).
var listAllowedKeys = map[string]struct{}{
	"cate_id": {}, "page": {}, "per_page": {},
}

// PublicLiveListItem is the public list-item shape (v11
// LivePublicService::formatListItem). Field names mirror the v11 JSON keys;
// the HTTP adapter owns the JSON tag mapping.
type PublicLiveListItem struct {
	ID        uint32
	CateID    uint32
	Name      string
	Sub       string
	En        string
	Pic       string
	Blurb     string
	Hits      uint32
	HitsDay   uint32
	HitsWeek  uint32
	HitsMonth uint32
	// UpdatedAt is the raw persisted timestamp string (v11 passes the DATETIME
	// through unchanged).
	UpdatedAt string
}

// PublicLiveURL is one live_url row in the public detail output (v11
// buildDetail's urls mapping: sort, quality, protocol, url). Sort is the
// persisted value kept verbatim — gaps are not compressed.
type PublicLiveURL struct {
	Sort     int
	Quality  string
	Protocol string
	URL      string
}

// PublicLive is the public detail shape (v11 buildDetail): the list-item
// fields plus content and the sort-ASC-ordered urls. Embedding the list item
// mirrors v11's array_merge(formatListItem(...), [...]) — the fields flatten
// to one object.
type PublicLive struct {
	PublicLiveListItem
	Content string
	URLs    []PublicLiveURL
}

// PublicLivePage is the public list result (v11 LivePublicService::list's
// {items,total,page,per_page}).
type PublicLivePage struct {
	Items   []PublicLiveListItem
	Total   int
	Page    int
	PerPage int
}

// LivePublicListQuery is the normalized, validated list query. CateID is the
// category filter; nil means "no filter" (absent cate_id), and a non-nil value
// is guaranteed > 0 (cate_id=0 is rejected as validation_failed). Page and
// PerPage are already within their bounds.
type LivePublicListQuery struct {
	CateID  *uint32
	Page    int
	PerPage int
}

// LiveRow is the raw live-channel row this slice reads. Status is the
// visibility.Status the service feeds to visibility.Visible; it must be present
// because the store deliberately does NOT apply the status filter — visibility
// is the service's single reused condition, not SQL.
type LiveRow struct {
	ID        uint32
	CateID    uint32
	Status    visibility.Status
	Sort      uint32
	Name      string
	Sub       string
	En        string
	Pic       string
	Blurb     string
	Content   string
	Hits      uint32
	HitsDay   uint32
	HitsWeek  uint32
	HitsMonth uint32
	UpdatedAt string
}

// Store is the persistence boundary for the public read slice. A GORM adapter
// implements it in production against the `live` and `live_url` tables;
// MemoryStore backs tests and local dev.
type Store interface {
	// List returns every live row matching the optional category filter (nil =
	// no filter). It does NOT apply visibility or ordering: visibility is the
	// service's rule (visibility.Visible) and the list ordering (sort DESC/id
	// ASC when filtered, updated_at DESC/id DESC otherwise) is assembly, owned
	// by the service. Rows carry Status so the service can apply the predicate.
	List(ctx context.Context, cateID *uint32) ([]LiveRow, error)
	// Detail returns the live row for id, or (nil, nil) when no such row
	// exists. It does NOT apply visibility.
	Detail(ctx context.Context, id uint32) (*LiveRow, error)
	// URLs returns the persisted live_url rows for id. The sort values are
	// returned as-is (no gap compression); the service orders them by sort ASC.
	URLs(ctx context.Context, id uint32) ([]PublicLiveURL, error)
}

// Service implements the D13 live public read slice (LivePublicService
// List/Detail/WebDetail).
type Service struct {
	store Store
}

// New returns a Service backed by the given store.
func New(store Store) *Service {
	return &Service{store: store}
}

// NormalizeListQuery validates and normalizes the raw GET /api/lives query
// parameters (v11 LivePublicListValidate + LivePublicService::list's cast).
// raw maps query keys to their single string values. Rules:
//
//   - any key outside cate_id/page/per_page is rejected with validation_failed
//     (v11 assertNoUnknownKeys);
//   - cate_id, when present, must be an integer > 0 (gt:0); a value that is not
//     a positive uint32 — 0, negative, non-integer, or beyond the INT UNSIGNED
//     column width — is rejected;
//   - page defaults to 1 and must be in [1, PageMax];
//   - per_page defaults to 20 and must be in [1, PerPageMax].
//
// Every rejection carries the single machine code validation_failed (422). The
// returned query is the validated input for Service.List.
func NormalizeListQuery(raw map[string]string) (LivePublicListQuery, error) {
	if err := assertNoUnknownKeys(raw); err != nil {
		return LivePublicListQuery{}, err
	}

	cateID, err := parseCateID(raw)
	if err != nil {
		return LivePublicListQuery{}, err
	}

	page, err := intParam(raw, "page", PageDefault, 1, PageMax)
	if err != nil {
		return LivePublicListQuery{}, err
	}

	perPage, err := intParam(raw, "per_page", PerPageDefault, 1, PerPageMax)
	if err != nil {
		return LivePublicListQuery{}, err
	}

	return LivePublicListQuery{CateID: cateID, Page: page, PerPage: perPage}, nil
}

// List returns one page of visible live channels. q must be a validated query
// from NormalizeListQuery (the HTTP adapter maps the validation error to 422
// before calling here, matching v11's controller→service split). Visibility is
// the single reused condition visibility.Visible(status); the optional cate_id
// filter and the two orderings mirror v11 buildList.
func (s *Service) List(ctx context.Context, q LivePublicListQuery) (PublicLivePage, error) {
	rows, err := s.store.List(ctx, q.CateID)
	if err != nil {
		return PublicLivePage{}, err
	}

	visible := make([]LiveRow, 0, len(rows))
	for _, r := range rows {
		if visibility.Visible(r.Status) {
			visible = append(visible, r)
		}
	}

	orderListRows(visible, q.CateID != nil)
	total := len(visible)

	return PublicLivePage{
		Items:   paginate(visible, q.Page, q.PerPage),
		Total:   total,
		Page:    q.Page,
		PerPage: q.PerPage,
	}, nil
}

// Detail returns the full public detail for id, or ErrNotFound when the channel
// does not exist or is off-shelf — the two failures are deliberately
// indistinguishable (v11 buildDetail returns null for both and detail() raises
// ErrorCode::NotFound). urls are ordered by sort ASC with their persisted sort
// values kept verbatim (gaps not compressed).
func (s *Service) Detail(ctx context.Context, id uint32) (PublicLive, error) {
	row, err := s.store.Detail(ctx, id)
	if err != nil {
		return PublicLive{}, err
	}
	if row == nil || !visibility.Visible(row.Status) {
		return PublicLive{}, ErrNotFound
	}

	urls, err := s.store.URLs(ctx, id)
	if err != nil {
		return PublicLive{}, err
	}
	sortURLs(urls)

	return PublicLive{
		PublicLiveListItem: toListItem(*row),
		Content:            row.Content,
		URLs:               urls,
	}, nil
}

// WebDetail returns the public detail for the SSR live page, or (nil, nil) when
// the channel is missing or off-shelf (the controller then maps nil to 404 —
// v11 webDetail returns ?array). A storage error is returned as-is.
func (s *Service) WebDetail(ctx context.Context, id uint32) (*PublicLive, error) {
	d, err := s.Detail(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// assertNoUnknownKeys mirrors LivePublicService::assertNoUnknownKeys: any
// top-level key outside cate_id/page/per_page is rejected.
func assertNoUnknownKeys(raw map[string]string) error {
	for k := range raw {
		if _, ok := listAllowedKeys[k]; !ok {
			return &ValidationError{Code: CodeValidationFailed}
		}
	}
	return nil
}

// parseCateID parses the optional cate_id key. An absent key yields nil (no
// filter); a present key must be an integer > 0 within the INT UNSIGNED column
// width (v11 `integer|gt:0`). ParseUint(…, 10, 32) rejects negatives, signs,
// fractions, non-digits and >uint32 values in one step.
func parseCateID(raw map[string]string) (*uint32, error) {
	v, present := raw["cate_id"]
	if !present {
		return nil, nil
	}
	n, err := strconv.ParseUint(v, 10, 32)
	if err != nil || n == 0 {
		return nil, &ValidationError{Code: CodeValidationFailed}
	}
	id := uint32(n)
	return &id, nil
}

// intParam parses a single query integer with v11 Pagination semantics: an
// absent key yields def, a present key must be an integer within [min, max].
// Go parses strictly (strconv.Atoi); PHP's loose is_numeric coercion of
// "1.5"/"1e2" and its empty-string→0 cast are typing artifacts this slice does
// not reproduce (matching the search/query and pagination slices).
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

// orderListRows orders rows in place to mirror v11 buildList: with a cate_id
// filter — sort DESC, id ASC (issue #810, the v10 选台器 order); without —
// updated_at DESC, id DESC. It is a stable sort so an adapter that already
// ordered in SQL keeps its order.
func orderListRows(rows []LiveRow, byCate bool) {
	if byCate {
		sort.SliceStable(rows, func(i, j int) bool {
			if rows[i].Sort != rows[j].Sort {
				return rows[i].Sort > rows[j].Sort
			}
			return rows[i].ID < rows[j].ID
		})
		return
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].UpdatedAt != rows[j].UpdatedAt {
			return rows[i].UpdatedAt > rows[j].UpdatedAt
		}
		return rows[i].ID > rows[j].ID
	})
}

// sortURLs orders urls in place by sort ASC (v11 ORDER BY sort ASC) while
// keeping every persisted sort value verbatim — gaps are never compressed or
// renumbered. It is stable so equal-sort rows keep their relative order.
func sortURLs(urls []PublicLiveURL) {
	sort.SliceStable(urls, func(i, j int) bool {
		return urls[i].Sort < urls[j].Sort
	})
}

// paginate slices the already-ordered visible rows into one page. page is
// 1-based and validated; an out-of-range page yields an empty slice with the
// correct total preserved by the caller.
func paginate(rows []LiveRow, page, perPage int) []PublicLiveListItem {
	start := (page - 1) * perPage
	if start >= len(rows) {
		return []PublicLiveListItem{}
	}
	end := start + perPage
	if end > len(rows) {
		end = len(rows)
	}
	items := make([]PublicLiveListItem, 0, end-start)
	for _, r := range rows[start:end] {
		items = append(items, toListItem(r))
	}
	return items
}

// toListItem maps a raw row to its public list-item shape (v11
// formatListItem): identity, category, display fields, the four hit counters
// and the raw updated_at. Status/Sort/Content are read-only assembly inputs and
// are dropped.
func toListItem(r LiveRow) PublicLiveListItem {
	return PublicLiveListItem{
		ID:        r.ID,
		CateID:    r.CateID,
		Name:      r.Name,
		Sub:       r.Sub,
		En:        r.En,
		Pic:       r.Pic,
		Blurb:     r.Blurb,
		Hits:      r.Hits,
		HitsDay:   r.HitsDay,
		HitsWeek:  r.HitsWeek,
		HitsMonth: r.HitsMonth,
		UpdatedAt: r.UpdatedAt,
	}
}
