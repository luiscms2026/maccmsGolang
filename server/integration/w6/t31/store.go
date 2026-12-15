// Package t31 is the wave-6 cross-package integration slice for the read-only
// module server/service/live/visibility (13 live domain, 上下架可见性 slice).
// It wires the visibility service — used strictly as a black box through its
// exported API — to a real SQLite-backed Store adapter speaking the real `live`
// table shape, then verifies the on/off-shelf contract end to end.
//
// The package owns only the persistence wiring (the Store adapter) and the
// integration tests. No business rule is re-implemented here: the visibility
// service keeps its single-condition rule (status==1) and its fold of
// "missing" and "off-shelf" into one invisible/ErrNotFound result; both are
// driven as-is over the adapter below. The adapter reads the real `live`
// columns, so the same SQL is portable to MySQL via GORM's dialect.
package t31

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/live/visibility"
	"gorm.io/gorm"
)

// sqliteStore adapts the real `live` table to visibility.Store. This is the
// GORM adapter the integrator wires in production (a sibling of the
// cataloglinks-style adapters). The status=1 filter does NOT live in the
// adapter — v11 visibility is applied by the service, not by SQL — so the
// adapter returns the raw status and lets the service decide.
type sqliteStore struct{ db *gorm.DB }

// NewStore returns a visibility.Store backed by db.
func NewStore(db *gorm.DB) visibility.Store { return &sqliteStore{db: db} }

// FindStatus implements visibility.Store: SELECT status FROM live WHERE id=?.
// A missing row yields (0, false, nil) — gorm.ErrRecordNotFound folded into
// found=false, mirroring v11 `Db::name('live')->where('id',$id)->find()` plus
// the `$row !== null` check. cate_id and is_locked are intentionally NOT
// selected: v11 visibility is `status==1` alone.
func (s *sqliteStore) FindStatus(ctx context.Context, id uint32) (visibility.Status, bool, error) {
	var row struct {
		Status int8 `gorm:"column:status"`
	}
	err := s.db.WithContext(ctx).Table("live").
		Select("status").
		Where("id = ?", id).
		Take(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, false, nil
		}
		return 0, false, err
	}
	return visibility.Status(row.Status), true, nil
}
