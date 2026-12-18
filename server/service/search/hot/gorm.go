// Production GORM adapter for the D04 hot-word Repository interface. It binds
// the hot slice to the real search_query_log table and the legacy.search_hot
// config key, replacing the synthetic repositories used only in tests
// (memRepo in hot_test.go, sqliteHotRepo in integration/contract1104). It
// mirrors v11 SearchService::hotWords() / configHotWords()
// (app/common/service/SearchService.php:649-749):
//
//   - LogRows reads search_query_log rows with created_at >= since (the
//     rolling window lower bound) and the non-empty-keyword filter pushed
//     down, returning exactly the keyword/created_at pair Aggregate needs.
//     The COUNT(*) / GROUP BY / ORDER BY / LIMIT stays in the pure Aggregate,
//     matching v11's fieldRaw('keyword, COUNT(*) AS cnt') shape.
//   - ConfigHotWords reads the single config row (scope='legacy',
//     name='search_hot'), a JSON string_list, and returns its raw items —
//     before the comma splitting / XSS cleaning / trimming in
//     ParseConfigWords.
//
// The adapter owns no schema: search_query_log and config are created by the
// migrations (owned elsewhere). It only expresses the read-only Repository
// contract over the documented column shape, using self-contained scan structs
// (the l2cache.GormStore / rebuild.GormProvider convention). No MySQL, network
// or real data is touched by this package.
package hot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// GormRepository adapts Repository to a *gorm.DB over the real search_query_log
// table and config table. It is strictly read-only.
type GormRepository struct {
	db *gorm.DB
}

// NewGormRepository returns a GormRepository backed by db. A nil db is a
// programming error and will panic on first use.
func NewGormRepository(db *gorm.DB) *GormRepository { return &GormRepository{db: db} }

// Compile-time assertion that GormRepository satisfies Repository.
var _ Repository = (*GormRepository)(nil)

// logRowScan is the GORM scan shape of one search_query_log row within the
// aggregation window (the keyword/created_at pair Aggregate consumes).
type logRowScan struct {
	Keyword   string    `gorm:"column:keyword"`
	CreatedAt time.Time `gorm:"column:created_at"`
}

// LogRows implements Repository: it reads search_query_log rows with
// created_at >= since, pushing down the non-empty-keyword predicate exactly as
// v11 hotWords() does (Aggregate also drops empty keywords defensively, so the
// result is correct either way). Rows are returned unordered; Aggregate does
// the counting, ordering and limit. created_at is the flush-time approximation
// stored in the column.
func (r *GormRepository) LogRows(ctx context.Context, since time.Time) ([]LogRow, error) {
	var scans []logRowScan
	if err := r.logRowsQuery(r.db.WithContext(ctx), since).Find(&scans).Error; err != nil {
		return nil, err
	}

	rows := make([]LogRow, len(scans))
	for i, s := range scans {
		rows[i] = LogRow{Keyword: s.Keyword, CreatedAt: s.CreatedAt}
	}
	return rows, nil
}

// logRowsQuery builds (without executing) the LogRows SELECT, so tests can
// capture the generated SQL (db.ToSQL) to assert the window and keyword
// predicates are pushed down.
func (r *GormRepository) logRowsQuery(tx *gorm.DB, since time.Time) *gorm.DB {
	return tx.Table("search_query_log").
		Select("keyword", "created_at").
		Where("created_at >= ?", since).
		Where("keyword <> ''")
}

// configValueScan is the GORM scan shape of the single config row's value
// column (native JSON on MySQL, TEXT on SQLite).
type configValueScan struct {
	Value *string `gorm:"column:value"`
}

// ConfigHotWords implements Repository: it reads the legacy.search_hot config
// row and returns its raw items (a JSON string_list). A missing row or a
// NULL / JSON-null value yields nil (no manual words); a malformed or
// wrong-typed value fails loudly rather than silently dropping the configured
// words, mirroring the config-store's read-side behavior.
func (r *GormRepository) ConfigHotWords(ctx context.Context) ([]string, error) {
	var row configValueScan
	err := r.configHotWordsQuery(r.db.WithContext(ctx)).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parseConfigHotWords(row.Value)
}

// configHotWordsQuery builds (without executing) the ConfigHotWords SELECT.
func (r *GormRepository) configHotWordsQuery(tx *gorm.DB) *gorm.DB {
	return tx.Table("config").
		Select("value").
		Where("scope = ? AND name = ?", "legacy", "search_hot")
}

// parseConfigHotWords decodes the stored JSON value of legacy.search_hot into
// the raw item list. The config schema stores it as a string_list (a JSON
// array of strings); NULL / empty / JSON-null decode to nil (no words). A
// top-level JSON string is accepted defensively as a single item (v11's
// `(array)` cast would wrap it). Any other top-level shape fails loudly rather
// than silently dropping the configured words.
func parseConfigHotWords(raw *string) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	s := *raw
	if s == "" || s == "null" {
		return nil, nil
	}

	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return nil, fmt.Errorf("hot: config legacy.search_hot: invalid JSON value: %w", err)
	}
	switch t := v.(type) {
	case []any:
		out := make([]string, 0, len(t))
		for _, e := range t {
			if w, ok := e.(string); ok {
				out = append(out, w)
			}
		}
		return out, nil
	case string:
		return []string{t}, nil
	default:
		return nil, fmt.Errorf("hot: config legacy.search_hot: unexpected JSON value type %T", v)
	}
}
