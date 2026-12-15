// Package t56 is the wave-6 cross-package integration slice for the read-only
// module server/service/live/hits (13 live domain, 直播频道计数快照与缓冲合并规则).
// It wires the hits service — used strictly as a black box through its exported
// API — to a real SQLite-backed Store adapter speaking the real `live` table
// shape, then verifies the counter snapshot read and the two buffer-merge rules
// (Roll echo / Merge non-rolling flush) end to end.
//
// The package owns only the persistence wiring (the Store adapter) and the
// integration tests. No business rule is re-implemented here: the hits service
// keeps its snapshot read and its asymmetric Roll/Merge transforms; both are
// driven as-is over the adapter below. The adapter reads the real `live`
// columns and converts the DATETIME hits_at to the unix timestamp the service
// expects (v11 HitsRoller::snapshot strtotime), so the same SQL is portable to
// MySQL via GORM's dialect.
//
// Out of scope (待联调, owned elsewhere): the flush write SQL
// (ContentHitsFlusher::upsertChunk, the shared 16-domain flusher), the
// CounterBuffer peek/incr, the visibility gate (service/live/visibility) and
// the HTTP route/controller. This slice never writes the counters; it only
// verifies the read adapter and the transforms the flusher will apply.
package t56

import (
	"context"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/live/hits"
	"gorm.io/gorm"
)

// sqliteStore adapts the real `live` table to hits.Store. This is the GORM
// adapter the integrator wires in production (a sibling of the
// cataloglinks-style adapters). It selects only the five counter columns the
// snapshot needs (hits, hits_day, hits_week, hits_month, hits_at); the rest of
// the `live` row carries no information for this slice.
type sqliteStore struct{ db *gorm.DB }

// NewStore returns a hits.Store backed by db.
func NewStore(db *gorm.DB) hits.Store { return &sqliteStore{db: db} }

// FindSnapshot implements hits.Store: SELECT hits, hits_day, hits_week,
// hits_month, hits_at FROM live WHERE id=?. A missing row yields the zero
// Snapshot with a nil error — gorm.ErrRecordNotFound folded into the zero
// default, mirroring v11 HitsRoller::snapshot's `?? 0` — and a NULL hits_at
// maps to HitsAt=0 (v11 unixTs false branch). Only a storage error yields a
// non-nil error.
func (s *sqliteStore) FindSnapshot(ctx context.Context, id uint32) (hits.Snapshot, error) {
	var row struct {
		Hits      uint32     `gorm:"column:hits"`
		HitsDay   uint32     `gorm:"column:hits_day"`
		HitsWeek  uint32     `gorm:"column:hits_week"`
		HitsMonth uint32     `gorm:"column:hits_month"`
		HitsAt    *time.Time `gorm:"column:hits_at"`
	}
	err := s.db.WithContext(ctx).Table("live").
		Select("hits", "hits_day", "hits_week", "hits_month", "hits_at").
		Where("id = ?", id).
		Take(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return hits.Snapshot{}, nil
		}
		return hits.Snapshot{}, err
	}
	return hits.Snapshot{
		Hits:      row.Hits,
		HitsDay:   row.HitsDay,
		HitsWeek:  row.HitsWeek,
		HitsMonth: row.HitsMonth,
		HitsAt:    unixOrZero(row.HitsAt),
	}, nil
}

// unixOrZero converts an optional DATETIME to a unix timestamp in seconds;
// nil (hits_at NULL) maps to 0, mirroring v11 HitsRoller::unixTs.
func unixOrZero(t *time.Time) int64 {
	if t == nil {
		return 0
	}
	return t.Unix()
}
