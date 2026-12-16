package livegorm

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/live/hits"
	"gorm.io/gorm"
)

// HitsStore adapts hits.Store to a *gorm.DB over the live table: a read of the
// five persisted counter columns that folds a missing row into a zero
// Snapshot (v11 HitsRoller::snapshot's `?? 0` zero default).
type HitsStore struct {
	db *gorm.DB
}

// NewHitsStore returns a HitsStore backed by db.
func NewHitsStore(db *gorm.DB) *HitsStore {
	return &HitsStore{db: db}
}

var _ hits.Store = (*HitsStore)(nil)

// FindSnapshot implements hits.Store.
func (s *HitsStore) FindSnapshot(ctx context.Context, id uint32) (hits.Snapshot, error) {
	var m Live
	err := s.db.WithContext(ctx).
		Select("hits", "hits_day", "hits_week", "hits_month", "hits_at").
		Where("id = ?", id).Take(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return hits.Snapshot{}, nil
	}
	if err != nil {
		return hits.Snapshot{}, err
	}
	return hits.Snapshot{
		Hits:      m.Hits,
		HitsDay:   m.HitsDay,
		HitsWeek:  m.HitsWeek,
		HitsMonth: m.HitsMonth,
		HitsAt:    unixOrZero(m.HitsAt),
	}, nil
}
