package livegorm

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/live/visibility"
	"gorm.io/gorm"
)

// VisibilityStore adapts visibility.Store to a *gorm.DB over the live table:
// a status-only read that folds "missing" into (0, false, nil).
type VisibilityStore struct {
	db *gorm.DB
}

// NewVisibilityStore returns a VisibilityStore backed by db.
func NewVisibilityStore(db *gorm.DB) *VisibilityStore {
	return &VisibilityStore{db: db}
}

var _ visibility.Store = (*VisibilityStore)(nil)

// FindStatus implements visibility.Store.
func (s *VisibilityStore) FindStatus(ctx context.Context, id uint32) (visibility.Status, bool, error) {
	var m Live
	err := s.db.WithContext(ctx).Select("status").Where("id = ?", id).Take(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return visibility.Status(m.Status), true, nil
}
