package vodpublishdue

import (
	"context"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	"gorm.io/gorm"
)

// GormStore adapts Store to a *gorm.DB over the `vod` table, reusing
// service/vod/entity.Vod. It owns no schema and performs no cache/index/hook
// side effects (the post-commit vod-domain bump is a separate injected
// DomainInvalidator).
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

// Compile-time assertion that GormStore satisfies Store.
var _ Store = (*GormStore)(nil)

// DueIDs implements Store: SELECT id FROM vod WHERE status IN (3,4) AND
// published_at <= now ORDER BY published_at ASC, id ASC LIMIT limit. The status
// literal matches v11 VodPublishService::publishDueLocked (whereIn status [3,4]);
// published_at IS NULL rows are excluded by SQL comparison semantics.
func (s *GormStore) DueIDs(ctx context.Context, now time.Time, limit int) ([]uint32, error) {
	var ids []uint32
	err := s.db.WithContext(ctx).
		Model(&entity.Vod{}).
		Where("status IN ? AND published_at <= ?", []int{statusDraft, statusScheduled}, now).
		Order("published_at ASC, id ASC").
		Limit(limit).
		Pluck("id", &ids).Error
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// PublishDueRow implements Store: the conditional update
//
//	UPDATE vod SET status=1, audit_remark='', published_at=NULL, updated_at=?
//	WHERE id = ? AND status IN (3,4) AND published_at <= ?
//
// returning whether a row actually transitioned (RowsAffected > 0). The
// conditional WHERE is the "每条只上架一次" guard: a concurrent instance that
// already published the row affects zero rows and is not counted again.
func (s *GormStore) PublishDueRow(ctx context.Context, id uint32, now time.Time) (bool, error) {
	res := s.db.WithContext(ctx).
		Model(&entity.Vod{}).
		Where("id = ? AND status IN ? AND published_at <= ?", id, []int{statusDraft, statusScheduled}, now).
		Updates(map[string]any{
			"status":       statusApproved,
			"audit_remark": "",
			"published_at": nil,
			"updated_at":   now,
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}
