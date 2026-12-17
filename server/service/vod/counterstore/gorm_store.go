// Package counterstore is the production persistence adapter for the D02
// 「播放计数与顶踩/评分」 hit-count slice: it binds counter.VisibilityStore and
// counter.SnapshotStore to the real `vod` table.
//
// The counter slice splits persistence across two boundaries, both expressed as
// interfaces in the sibling counter package (only Memory implementations exist
// there):
//
//   - VisibilityStore.Find — SELECT status, recycled_at to decide whether a
//     film is visible for hit counting (v11 VodCounterService::isVisible:
//     status==1 AND recycled_at IS NULL); a missing row folds to
//     (0, nil, false, nil).
//   - SnapshotStore.FindSnapshot / WriteSnapshot — read the four persisted
//     counter columns plus hits_at (v11 HitsRoller::snapshot, `?? 0` zero
//     default), and write the merged snapshot back (the ContentHitsFlusher
//     UPDATE ... JOIN, which never re-inserts a missing row).
//
// The merge arithmetic (counter.Merge / counter.MergeTotal), the uint32
// saturation clamp (counter.MaxCount) and the drain-before-write idempotency
// all live in the counter package; this adapter only owns the read/write
// against the real columns. The Buffer (Valkey) half is owned by
// service/jobs/buffer + service/jobs/bufferflush — this package is the missing
// DB read/write counterpart, not a second flusher.
//
// The adapter owns no schema: the vod table is created by the migrations owned
// elsewhere (entity.Vod models the full row). WriteSnapshot writes hits_at as
// NULL when snap.HitsAt == 0 — a never-hit row keeps hits_at NULL rather than
// being rewritten to 1970-01-01, mirroring v11's total-only flusher which never
// touches hits_at.
package counterstore

import (
	"context"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/counter"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/publish"
	"gorm.io/gorm"
)

// GormVisibilityStore adapts counter.VisibilityStore to a *gorm.DB over the vod
// table: a status/recycled_at read that folds a missing row into
// (0, nil, false, nil), the exact v11 `where('id', id)->field(['status','recycled_at'])->find()`
// + `$row !== null` shape consumed by VodCounterService::isVisible / hitTotal.
type GormVisibilityStore struct {
	db *gorm.DB
}

// NewGormVisibilityStore returns a GormVisibilityStore backed by db.
func NewGormVisibilityStore(db *gorm.DB) *GormVisibilityStore {
	return &GormVisibilityStore{db: db}
}

// Compile-time assertion that GormVisibilityStore satisfies counter.VisibilityStore.
var _ counter.VisibilityStore = (*GormVisibilityStore)(nil)

// Find implements counter.VisibilityStore.
func (s *GormVisibilityStore) Find(ctx context.Context, id int64) (publish.Status, *time.Time, bool, error) {
	var row struct {
		Status     int        `gorm:"column:status"`
		RecycledAt *time.Time `gorm:"column:recycled_at"`
	}
	err := s.db.WithContext(ctx).
		Table("vod").
		Select("status", "recycled_at").
		Where("id = ?", id).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, nil, false, nil
	}
	if err != nil {
		return 0, nil, false, err
	}
	return publish.Status(row.Status), row.RecycledAt, true, nil
}

// GormSnapshotStore adapts counter.SnapshotStore to a *gorm.DB over the vod
// table: a read of the five persisted counter columns (a missing row folds to a
// zero Snapshot) and a write of the merged snapshot back.
type GormSnapshotStore struct {
	db *gorm.DB
}

// NewGormSnapshotStore returns a GormSnapshotStore backed by db.
func NewGormSnapshotStore(db *gorm.DB) *GormSnapshotStore {
	return &GormSnapshotStore{db: db}
}

// Compile-time assertion that GormSnapshotStore satisfies counter.SnapshotStore.
var _ counter.SnapshotStore = (*GormSnapshotStore)(nil)

// FindSnapshot implements counter.SnapshotStore: it reads hits, hits_day,
// hits_week, hits_month and hits_at for id. A missing row yields a zero
// Snapshot with a nil error (v11 HitsRoller::snapshot's `?? 0` zero default);
// only a storage failure yields a non-nil error.
func (s *GormSnapshotStore) FindSnapshot(ctx context.Context, id int64) (counter.Snapshot, error) {
	var row struct {
		Hits      uint32     `gorm:"column:hits"`
		HitsDay   uint32     `gorm:"column:hits_day"`
		HitsWeek  uint32     `gorm:"column:hits_week"`
		HitsMonth uint32     `gorm:"column:hits_month"`
		HitsAt    *time.Time `gorm:"column:hits_at"`
	}
	err := s.db.WithContext(ctx).
		Table("vod").
		Select("hits", "hits_day", "hits_week", "hits_month", "hits_at").
		Where("id = ?", id).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return counter.Snapshot{}, nil
	}
	if err != nil {
		return counter.Snapshot{}, err
	}
	return counter.Snapshot{
		Hits:      row.Hits,
		HitsDay:   row.HitsDay,
		HitsWeek:  row.HitsWeek,
		HitsMonth: row.HitsMonth,
		HitsAt:    unixOrZero(row.HitsAt),
	}, nil
}

// WriteSnapshot implements counter.SnapshotStore: it writes the four counter
// columns plus hits_at for id. hits_at is written as NULL when snap.HitsAt == 0
// (a never-hit row keeps hits_at NULL, never 1970-01-01), and as a UTC DATETIME
// otherwise. A row that no longer exists is not re-inserted — v11 UPDATE ...
// JOIN never inserts a missing row — so the UPDATE affects 0 rows without
// error.
func (s *GormSnapshotStore) WriteSnapshot(ctx context.Context, id int64, snap counter.Snapshot) error {
	var hitsAt *time.Time
	if snap.HitsAt != 0 {
		t := time.Unix(snap.HitsAt, 0).UTC()
		hitsAt = &t
	}
	return s.db.WithContext(ctx).Exec(
		"UPDATE vod SET hits = ?, hits_day = ?, hits_week = ?, hits_month = ?, hits_at = ? WHERE id = ?",
		snap.Hits, snap.HitsDay, snap.HitsWeek, snap.HitsMonth, hitsAt, id,
	).Error
}

// unixOrZero converts an optional DATETIME to a unix timestamp in seconds; nil
// (hits_at NULL) maps to 0, mirroring v11 HitsRoller::unixTs.
func unixOrZero(t *time.Time) int64 {
	if t == nil {
		return 0
	}
	return t.Unix()
}
