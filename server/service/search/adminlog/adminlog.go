// Package adminlog implements the two remaining D04 SearchService methods left
// unwired in the search slice:
//
//   - AdminListLog — the read-only `GET /admin/search-logs` paginated list of
//     `search_query_log` rows (optional keyword/mid exact-match filters,
//     id DESC), mirroring v11 SearchService::adminListLog
//     (app/common/service/SearchService.php:850). This is the admin slice of
//     the query-log domain and is distinct from the sibling packages:
//     querylog owns only the async buffer + flusher + hot refresh (no list
//     method), history owns only the member history (no admin list), and hot
//     owns only the aggregation.
//   - AppendCollectedVod — the D10 collect-ingest callback that prepends a
//     newly collected vod into every matching `vod_search` second-level cache
//     row and bumps the `search` cache domain, mirroring v11
//     SearchService::appendCollectedVod (SearchService.php:1240) and its
//     private helpers vodMatchesWord / prependCachedId (SearchService.php:1290/
//     1308).
//
// The package is self-contained and side-effect free at the logic layer.
// Persistence is expressed through narrow interfaces — Repository (read-only
// `search_query_log`), Store (`vod_search` top-rows read + result_ids prepend)
// and DomainInvalidator (CacheKey::bumpDomain('search')) — so the integrator
// can bind the real tables and cache without editing this package; tests run
// against in-memory doubles plus a SQLite-backed GORM adapter for the read-only
// log list. No real database, cache, network or data is touched.
//
// Out of scope here and left to the integrator: the `search_log.read` permission
// gate and HTTP status/envelope mapping (trace V21496 — GET /admin/search-logs,
// bearerAuth, search_log.read, 200/401/403/422), the ChineseVariants t2s/s2t
// keyword expansion (needs the OpenCC tables; the default variants cover the
// trimmed word and its whitespace-compacted form), the collectTopRows 1-hour
// in-memory cache (a performance optimization only — reading fresh is always
// correct), and invoking AppendCollectedVod from the D10 ingest pipeline after
// a vod insert commits.
package adminlog

import (
	"context"
	"time"

	"gorm.io/gorm"
)

const (
	// DefaultPage is the page number applied when page < 1, mirroring the v11
	// controller default `$page = (int)($query['page'] ?? 1)`.
	DefaultPage = 1

	// DefaultPerPage is the page size applied when perPage < 1, mirroring the
	// v11 controller default `$perPage = (int)($query['per_page'] ?? 20)`.
	DefaultPerPage = 20

	// MinPerPage / MaxPerPage bound perPage to the v11 SearchLogListValidate
	// rule `between:1,100`.
	MinPerPage = 1
	MaxPerPage = 100
)

// LogFilter carries the optional exact-match filters for AdminListLog. Keyword
// is an exact match and is ignored when empty (v11 adminListLog skips an empty
// keyword). Mid is an exact match and nil means "no mid filter"; a non-nil Mid
// — including 0, the module=all extension value — is applied (v11
// isset($filters['mid']) semantics).
type LogFilter struct {
	Keyword string
	Mid     *int
}

// LogRow is one search_query_log row in the admin list shape, mirroring v11
// adminListLog's `{id, user_id, mid, keyword, lang, created_at}` projection.
// CreatedAt is nil when the underlying created_at column is NULL.
type LogRow struct {
	ID        int64
	UserID    int64
	Mid       int
	Keyword   string
	Lang      string
	CreatedAt *time.Time
}

// Page is the paginated admin log result: the items of the requested page plus
// the total number of matching rows (v11 adminListLog's `{items, total}`).
type Page struct {
	Items []LogRow
	Total int64
}

// Repository is the read-only persistence boundary for the admin log list. It
// exposes no write methods, so AdminListLog can never mutate search_query_log
// — the "只读不写" acceptance is enforced by the interface shape itself.
type Repository interface {
	// Count returns the number of rows matching f.
	Count(ctx context.Context, f LogFilter) (int64, error)

	// List returns up to limit rows matching f, ordered by id DESC, skipping
	// offset rows (the `ORDER BY id DESC LIMIT offset,limit` page). The adapter
	// may push the keyword/mid predicates and the ordering down to SQL.
	List(ctx context.Context, f LogFilter, offset, limit int) ([]LogRow, error)
}

// Service implements the AdminListLog slice.
type Service struct {
	repo Repository
}

// New returns a Service backed by repo.
func New(repo Repository) *Service { return &Service{repo: repo} }

// NormalizePage clamps page and perPage to the controller/validate contract:
// page >= 1 and 1 <= perPage <= 100, with perPage < 1 falling back to
// DefaultPerPage (the controller default for an absent per_page). It returns
// the normalized page and perPage.
func NormalizePage(page, perPage int) (int, int) {
	if page < DefaultPage {
		page = DefaultPage
	}
	if perPage < MinPerPage {
		perPage = DefaultPerPage
	} else if perPage > MaxPerPage {
		perPage = MaxPerPage
	}
	return page, perPage
}

// AdminListLog returns the paginated, filtered, id-DESC page of
// search_query_log rows and the total matching count. It performs no writes.
// page/perPage are normalized via NormalizePage.
func (s *Service) AdminListLog(ctx context.Context, f LogFilter, page, perPage int) (Page, error) {
	page, perPage = NormalizePage(page, perPage)

	total, err := s.repo.Count(ctx, f)
	if err != nil {
		return Page{}, err
	}

	items, err := s.repo.List(ctx, f, (page-1)*perPage, perPage)
	if err != nil {
		return Page{}, err
	}
	if items == nil {
		items = []LogRow{}
	}
	return Page{Items: items, Total: total}, nil
}

// gormLogRow is the GORM read shape of search_query_log, matching the v11
// migration (see querylog's Flusher for the write shape). It is unexported: the
// table is written only through querylog's Flusher; this package reads it.
type gormLogRow struct {
	ID        int64      `gorm:"column:id;primaryKey"`
	UserID    int64      `gorm:"column:user_id"`
	Mid       int        `gorm:"column:mid"`
	Keyword   string     `gorm:"column:keyword"`
	Lang      string     `gorm:"column:lang"`
	CreatedAt *time.Time `gorm:"column:created_at"`
}

// TableName pins the model to v11's search_query_log table name.
func (gormLogRow) TableName() string { return "search_query_log" }

// GormRepository is the GORM adapter binding Service to the real
// search_query_log table. It only reads (COUNT + SELECT with WHERE/ORDER BY/
// LIMIT), so it is read-only by construction.
type GormRepository struct {
	db *gorm.DB
}

// NewGormRepository returns a GormRepository backed by db.
func NewGormRepository(db *gorm.DB) *GormRepository { return &GormRepository{db: db} }

// Compile-time assertion that GormRepository satisfies Repository.
var _ Repository = (*GormRepository)(nil)

// Count implements Repository.
func (r *GormRepository) Count(ctx context.Context, f LogFilter) (int64, error) {
	var n int64
	if err := applyFilter(r.db.WithContext(ctx).Model(&gormLogRow{}), f).Count(&n).Error; err != nil {
		return 0, err
	}
	return n, nil
}

// List implements Repository.
func (r *GormRepository) List(ctx context.Context, f LogFilter, offset, limit int) ([]LogRow, error) {
	var rows []gormLogRow
	if err := applyFilter(r.db.WithContext(ctx).Model(&gormLogRow{}), f).
		Order("id DESC").
		Offset(offset).
		Limit(limit).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]LogRow, 0, len(rows))
	for _, m := range rows {
		out = append(out, LogRow{
			ID:        m.ID,
			UserID:    m.UserID,
			Mid:       m.Mid,
			Keyword:   m.Keyword,
			Lang:      m.Lang,
			CreatedAt: m.CreatedAt,
		})
	}
	return out, nil
}

// applyFilter applies the optional keyword/mid exact-match filters, mirroring
// v11 adminListLog's `where('keyword', ...)` / `where('mid', ...)`.
func applyFilter(q *gorm.DB, f LogFilter) *gorm.DB {
	if f.Keyword != "" {
		q = q.Where("keyword = ?", f.Keyword)
	}
	if f.Mid != nil {
		q = q.Where("mid = ?", *f.Mid)
	}
	return q
}
