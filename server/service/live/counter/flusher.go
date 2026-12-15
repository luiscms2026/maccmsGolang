package counter

import (
	"context"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/live/hits"
	"gorm.io/gorm"
)

// SQLFlusher is the GORM adapter for the shared ContentHitsFlusher(rolling=
// false) flush of the live table: it persists each id→n buffered chunk with
// the non-rolling merge (hits.Merge) and drops ids that no longer exist
// (v11 UPDATE ... JOIN never re-inserts a deleted channel). The merge
// arithmetic and uint32 saturation come from hits.Merge, so the adapter only
// owns the read/modify/write against the real `live` columns.
//
// The v11 ContentHitsFlusher emits one atomic UPDATE ... JOIN (VALUES ...)
// statement for a whole chunk. SQLite has no MySQL VALUES-join and no
// LEAST/CAST(x AS SIGNED), so the adapter applies the same per-row result with
// a read (SELECT the five counter columns) + hits.Merge + UPDATE, wrapped in
// one transaction. The column cap is applied by hits.Merge's saturation, so
// the SQL stays a plain SET and is portable to MySQL via GORM's dialect.
type SQLFlusher struct {
	db  *gorm.DB
	now func() time.Time
}

// NewSQLFlusher returns a Flusher backed by db, using now as the flush time
// (v11 NOW()).
func NewSQLFlusher(db *gorm.DB, now func() time.Time) *SQLFlusher {
	return &SQLFlusher{db: db, now: now}
}

// UpsertChunk implements Flusher.
func (f *SQLFlusher) UpsertChunk(ctx context.Context, chunks map[uint32]uint32) error {
	if len(chunks) == 0 {
		return nil
	}
	return f.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for id, n := range chunks {
			if n == 0 {
				// v11 upsertChunk skips rows whose increment is not positive
				// (`if ($n <= 0) continue`), so no column — including
				// hits_at — is touched for n==0.
				continue
			}
			snap, ok, err := findSnapshot(tx, ctx, id)
			if err != nil {
				return err
			}
			if !ok {
				// A deleted channel is dropped, not re-inserted: v11
				// `UPDATE live JOIN (VALUES ...) ON live.id = src.id`
				// never inserts a missing row.
				continue
			}
			merged := hits.Merge(snap, n, f.now())
			if err := tx.Exec(
				`UPDATE live SET hits = ?, hits_day = ?, hits_week = ?, hits_month = ?, hits_at = ? WHERE id = ?`,
				merged.Hits, merged.HitsDay, merged.HitsWeek, merged.HitsMonth,
				time.Unix(merged.HitsAt, 0).UTC(), id,
			).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// findSnapshot reads the five counter columns for id and reports whether the
// row exists. A missing row yields (zero, false, nil); only a storage failure
// yields a non-nil error. This mirrors the SELECT the shared flusher would
// JOIN against, and keeps the "missing vs zero" distinction that hits.Store
// deliberately folds away.
func findSnapshot(db *gorm.DB, ctx context.Context, id uint32) (hits.Snapshot, bool, error) {
	var row struct {
		Hits      uint32     `gorm:"column:hits"`
		HitsDay   uint32     `gorm:"column:hits_day"`
		HitsWeek  uint32     `gorm:"column:hits_week"`
		HitsMonth uint32     `gorm:"column:hits_month"`
		HitsAt    *time.Time `gorm:"column:hits_at"`
	}
	err := db.WithContext(ctx).Table("live").
		Select("hits", "hits_day", "hits_week", "hits_month", "hits_at").
		Where("id = ?", id).
		Take(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return hits.Snapshot{}, false, nil
		}
		return hits.Snapshot{}, false, err
	}
	return hits.Snapshot{
		Hits:      row.Hits,
		HitsDay:   row.HitsDay,
		HitsWeek:  row.HitsWeek,
		HitsMonth: row.HitsMonth,
		HitsAt:    unixOrZero(row.HitsAt),
	}, true, nil
}

// unixOrZero converts an optional DATETIME to a unix timestamp in seconds;
// nil (hits_at NULL) maps to 0, mirroring v11 HitsRoller::unixTs.
func unixOrZero(t *time.Time) int64 {
	if t == nil {
		return 0
	}
	return t.Unix()
}
