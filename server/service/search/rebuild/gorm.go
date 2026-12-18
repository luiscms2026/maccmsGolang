package rebuild

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"
)

// GormProvider is the production GORM adapter for the Provider interface: it
// binds the D04 rebuild slice to the seven content tables
// (vod/art/manga/topic/actor/role/website) via Table(name) queries with
// self-contained scan structs, mirroring v11 SearchService::buildUnion /
// fetchRowsForPage (app/common/service/SearchService.php:1592/1486).
//
// The tables themselves are owned by the migrations/integrator, not this
// package — this adapter only performs the documented SELECT statements. It
// does not import any other domain's service or model: the scan structs below
// carry exactly the columns the slice needs, following the l2cache.GormStore
// pattern.
//
// Both methods push the shared visibility predicate (`status = 1 AND
// recycled_at IS NULL`) down into the WHERE clause for efficiency, mirroring
// v11's buildUnion / fetchRowsForPage, and still return the raw
// status/recycled_at values so the service's defensive second check
// (HitVisible / RowVisible) keeps working unchanged.
//
// LIKE filters carry the already-escaped pattern from LikePattern and are
// issued with an explicit `ESCAPE '!'` so `!%`/`!_`/`!!` match literally. The
// escape character is `!` rather than backslash: MySQL 8.4 treats `\` as an
// escape inside string literals (so `LIKE ? ESCAPE '\'` is a 1064 syntax
// error), while SQLite's LIKE has no default escape character — `!` keeps the
// same literal semantics portable and testable on both dialects (the same
// convention used by ops/accesslog and vod/auditrule).
type GormProvider struct {
	db *gorm.DB
}

// NewGormProvider returns a GormProvider backed by db.
func NewGormProvider(db *gorm.DB) *GormProvider { return &GormProvider{db: db} }

// Compile-time assertion that GormProvider satisfies the Provider interface.
var _ Provider = (*GormProvider)(nil)

// hitScan is the GORM scan shape of the buildUnion projection the service needs
// to merge and order: id, updated_at, and the visibility inputs
// (status, recycled_at). mid is not a column here — the provider fills it from
// its mid argument.
type hitScan struct {
	ID         int32      `gorm:"column:id"`
	UpdatedAt  *time.Time `gorm:"column:updated_at"`
	Status     int8       `gorm:"column:status"`
	RecycledAt *time.Time `gorm:"column:recycled_at"`
}

// rowScan is the GORM scan shape of the fetchRowsForPage envelope
// (v11 envelopeSelectList: id, type_id, name, pic, pic_thumb, remarks, score,
// hits, updated_at) plus the visibility inputs (status, recycled_at).
type rowScan struct {
	ID         int32      `gorm:"column:id"`
	TypeID     int16      `gorm:"column:type_id"`
	Name       string     `gorm:"column:name"`
	Pic        string     `gorm:"column:pic"`
	PicThumb   string     `gorm:"column:pic_thumb"`
	Remarks    string     `gorm:"column:remarks"`
	Score      float64    `gorm:"column:score"`
	Hits       int32      `gorm:"column:hits"`
	UpdatedAt  *time.Time `gorm:"column:updated_at"`
	Status     int8       `gorm:"column:status"`
	RecycledAt *time.Time `gorm:"column:recycled_at"`
}

// matchColumnsWhitelist restricts the LIKE columns to the fixed native match
// column set (name/en/sub), so integrator-supplied columns can never reach the
// SQL as arbitrary identifiers. The set is the exhaustive union of v11
// matchColumns()'s possible output (name always, plus en/sub when configured).
var matchColumnsWhitelist = map[string]struct{}{
	"name": {},
	"en":   {},
	"sub":  {},
}

// moduleHasTypeID mirrors v11 SearchService::HAS_TYPE_ID: role/topic have no
// type_id column, so the adapter omits the column and leaves the zero value
// (matching v11's `0 AS type_id` literal).
func moduleHasTypeID(mid int8) bool {
	switch ModuleForMid(mid) {
	case "vod", "art", "manga", "actor", "website":
		return true
	default:
		return false
	}
}

// moduleHasPicThumb mirrors v11 SearchService::HAS_PIC_THUMB: actor/role/
// website have no pic_thumb column, so the adapter omits it and leaves the zero
// value (matching v11's empty-string pic_thumb literal).
func moduleHasPicThumb(mid int8) bool {
	switch ModuleForMid(mid) {
	case "vod", "art", "manga", "topic":
		return true
	default:
		return false
	}
}

// filterMatchColumns drops any column outside the native match-column
// whitelist, preserving order. An empty result means "no usable column", which
// Search folds into an empty result (no rows, no error).
func filterMatchColumns(columns []string) []string {
	out := make([]string, 0, len(columns))
	for _, c := range columns {
		if _, ok := matchColumnsWhitelist[c]; ok {
			out = append(out, c)
		}
	}
	return out
}

// Search implements Provider: it live-queries one module's table for content
// whose match columns contain any of the LIKE patterns as a substring. The
// visibility predicate is pushed down (`status = 1 AND recycled_at IS NULL`);
// the returned Hit still carries the raw status/recycled_at so the service can
// apply its defensive second check. Unknown mids and empty column/pattern sets
// return no rows and no error.
func (p *GormProvider) Search(ctx context.Context, mid int8, columns, patterns []string) ([]Hit, error) {
	table := ModuleForMid(mid)
	if table == "" {
		return nil, nil
	}
	cols := filterMatchColumns(columns)
	if len(cols) == 0 || len(patterns) == 0 {
		return nil, nil
	}

	var scans []hitScan
	if err := p.searchQuery(p.db.WithContext(ctx), table, cols, patterns).Find(&scans).Error; err != nil {
		return nil, err
	}

	hits := make([]Hit, len(scans))
	for i, s := range scans {
		hits[i] = Hit{
			Mid:        mid,
			ID:         s.ID,
			UpdatedAt:  timeOrZero(s.UpdatedAt),
			Status:     s.Status,
			RecycledAt: s.RecycledAt,
		}
	}
	return hits, nil
}

// searchQuery builds (without executing) the Search SELECT, so tests can capture
// the generated SQL (db.ToSQL) to assert the visibility predicate and the LIKE
// ESCAPE semantics are pushed down.
func (p *GormProvider) searchQuery(tx *gorm.DB, table string, cols, patterns []string) *gorm.DB {
	conds := make([]string, 0, len(cols)*len(patterns))
	args := make([]any, 0, len(cols)*len(patterns))
	for _, pattern := range patterns {
		for _, col := range cols {
			// cols are whitelisted (name/en/sub), so no quoting is needed. The
			// explicit ESCAPE '!' makes the !-escaped LIKE pattern
			// (rebuild.LikePattern) behave identically on MySQL and SQLite.
			conds = append(conds, col+" LIKE ? ESCAPE '!'")
			args = append(args, pattern)
		}
	}
	return tx.Table(table).
		Select("id", "updated_at", "status", "recycled_at").
		Where("status = 1").
		Where("recycled_at IS NULL").
		Where("("+strings.Join(conds, " OR ")+")", args...)
}

// Rows implements Provider: it fetches the display rows for the given content
// ids in one module, projecting the v11 envelope columns (id/type_id/name/pic/
// pic_thumb/remarks/score/hits/updated_at) plus status/recycled_at. The
// visibility predicate is pushed down; rows for ids that do not exist are
// simply absent (the service re-establishes order and skips the gaps). Unknown
// mids and an empty id list return no rows and no error.
func (p *GormProvider) Rows(ctx context.Context, mid int8, ids []int32) ([]Row, error) {
	table := ModuleForMid(mid)
	if table == "" {
		return nil, nil
	}
	if len(ids) == 0 {
		return []Row{}, nil
	}

	var scans []rowScan
	if err := p.rowsQuery(p.db.WithContext(ctx), table, mid, ids).Find(&scans).Error; err != nil {
		return nil, err
	}

	rows := make([]Row, len(scans))
	for i, s := range scans {
		rows[i] = Row{
			Mid:        mid,
			ID:         s.ID,
			TypeID:     s.TypeID,
			Name:       s.Name,
			Pic:        s.Pic,
			PicThumb:   s.PicThumb,
			Remarks:    s.Remarks,
			Score:      s.Score,
			Hits:       s.Hits,
			UpdatedAt:  timeOrZero(s.UpdatedAt),
			Status:     s.Status,
			RecycledAt: s.RecycledAt,
		}
	}
	return rows, nil
}

// rowsQuery builds (without executing) the Rows SELECT, so tests can capture
// the generated SQL (db.ToSQL) to assert the visibility predicate push-down and
// the per-module type_id/pic_thumb column handling.
func (p *GormProvider) rowsQuery(tx *gorm.DB, table string, mid int8, ids []int32) *gorm.DB {
	sel := []string{"id", "name", "pic", "remarks", "score", "hits", "updated_at", "status", "recycled_at"}
	if moduleHasTypeID(mid) {
		sel = append(sel, "type_id")
	}
	if moduleHasPicThumb(mid) {
		sel = append(sel, "pic_thumb")
	}
	return tx.Table(table).
		Select(sel).
		Where("status = 1").
		Where("recycled_at IS NULL").
		Where("id IN ?", ids)
}

// timeOrZero maps a nullable scanned time to the domain's zero-value time, the
// convention used by Hit/Row (a NULL updated_at becomes time.Time{}).
func timeOrZero(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}
