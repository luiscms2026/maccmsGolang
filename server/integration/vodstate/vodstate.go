// Package vodstate is the D02 integration slice that composes the publish
// status machine (service/vod/publish) with the recycle/delete eligibility
// rule (service/vod/recycle) over one shared vod row, pinning the three cross
// behaviors v11 establishes across VodService, RecycleBinService and
// VodPublishService (app/common/service/VodService.php,
// app/common/service/content/RecycleBinService.php,
// app/common/service/VodPublishService.php):
//
//  1. recycle/restore touch only recycled_at and never the publish dimension
//     (status, audit_remark, published_at) — the recycle bin is orthogonal to
//     the five-state publish machine, so a vod of any status can be recycled
//     and restored without its status changing;
//  2. physical delete eligibility depends only on recycled_at: every selected
//     row must already be recycled (recycled_at IS NOT NULL), whatever its
//     status, otherwise the whole batch is rejected with vod_not_in_recycle;
//  3. the scheduled publish sweep (vod:publish-due) promotes status IN (3,4)
//     with published_at <= now to status=1 and does NOT filter on recycled_at,
//     so recycling a scheduled vod does not cancel its pending publish.
//
// It owns only this orchestration. The status machine and the delete
// eligibility invariant stay in service/vod/publish and service/vod/recycle;
// persistence is GORM over the vod table (recycled_at timestamp soft delete,
// not GORM's deleted_at).
//
// Out of scope for this slice and left to the integrator: create/update field
// validation, the enabled-rule audit pass, Meili/cache/page invalidation, the
// due-scan Valkey lock, and the children-table cascades of the physical delete.
package vodstate

import (
	"context"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/publish"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/recycle"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Status is the five-state review/publish status, re-exported from
// service/vod/publish so this slice and its callers can name states without a
// second import.
type Status = publish.Status

// The five publish states (service/vod/publish.Status*).
const (
	StatusPending   = publish.StatusPending   // 0 待审
	StatusApproved  = publish.StatusApproved  // 1 已审
	StatusRejected  = publish.StatusRejected  // 2 驳回
	StatusDraft     = publish.StatusDraft     // 3 草稿
	StatusScheduled = publish.StatusScheduled // 4 定时
)

// Vod is the minimal vod row shape this slice reads and writes. It models only
// the columns the publish/recycle cross rules touch; the full vod table and its
// children are out of scope.
type Vod struct {
	ID          int64          `gorm:"column:id;primaryKey"`
	Status      publish.Status `gorm:"column:status"`
	AuditRemark string         `gorm:"column:audit_remark"`
	PublishedAt *time.Time     `gorm:"column:published_at"`
	RecycledAt  *time.Time     `gorm:"column:recycled_at"`
}

// TableName pins the table to v11's vod table name.
func (Vod) TableName() string { return "vod" }

// Service is the publish/recycle cross orchestration.
type Service struct {
	db  *gorm.DB
	now func() time.Time
}

// New builds a Service on the given database handle. Recycle timestamps use
// time.Now; tests in this package may override the unexported now field.
func New(db *gorm.DB) *Service {
	return &Service{db: db, now: time.Now}
}

// Recycle sets recycled_at = now on the non-recycled rows among ids and
// returns the number of rows actually updated. Rows already recycled and
// unknown ids are not counted (v11 RecycleBinService::recycle whereNull
// guard); status/published_at/audit_remark are left untouched.
func (s *Service) Recycle(ctx context.Context, ids []int64) (int, error) {
	return s.recycleAt(ctx, ids, s.now())
}

func (s *Service) recycleAt(ctx context.Context, ids []int64, at time.Time) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	res := s.db.WithContext(ctx).Model(&Vod{}).
		Where("id IN ? AND recycled_at IS NULL", ids).
		Update("recycled_at", at)
	if res.Error != nil {
		return 0, res.Error
	}
	return int(res.RowsAffected), nil
}

// Restore clears recycled_at on the recycled rows among ids and returns the
// number of rows actually updated (v11 RecycleBinService::restore whereNotNull
// guard). The publish dimension is left untouched.
func (s *Service) Restore(ctx context.Context, ids []int64) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	res := s.db.WithContext(ctx).Model(&Vod{}).
		Where("id IN ? AND recycled_at IS NOT NULL", ids).
		Update("recycled_at", nil)
	if res.Error != nil {
		return 0, res.Error
	}
	return int(res.RowsAffected), nil
}

// Delete physically removes the rows among ids. It mirrors v11 VodService::delete:
// select the rows under lock, require every selected row to be recycled
// (service/vod/recycle.AssertDeleteEligible), and only then delete. If any
// selected row is not recycled the whole batch is rejected with
// vod_not_in_recycle and nothing is deleted; ids that do not exist are ignored.
// The publish status plays no part in eligibility.
func (s *Service) Delete(ctx context.Context, ids []int64) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	deleted := 0
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rows []Vod
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id IN ?", ids).Order("id").Find(&rows).Error; err != nil {
			return err
		}
		elig := make([]recycle.Row, 0, len(rows))
		for _, r := range rows {
			elig = append(elig, recycle.Row{ID: r.ID, RecycledAt: r.RecycledAt})
		}
		if err := recycle.AssertDeleteEligible(elig); err != nil {
			return err
		}
		res := tx.Where("id IN ?", ids).Delete(&Vod{})
		if res.Error != nil {
			return res.Error
		}
		deleted = int(res.RowsAffected)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return deleted, nil
}

// PublishDue implements v11 VodPublishService::publishDue: it promotes rows
// with status IN (3,4) and published_at <= now to approved (status=1),
// clearing audit_remark and published_at. Each row is updated with a
// conditional UPDATE guarded by the same status/published_at predicate, so a
// concurrent promote cannot double-count (v11 per-row condition). The sweep
// deliberately does NOT filter on recycled_at: a scheduled/draft vod inside
// the recycle bin is still published, because the recycle bin only hides the
// row, it does not cancel the pending publish.
func (s *Service) PublishDue(ctx context.Context, now time.Time, limit int) (int, error) {
	if limit <= 0 {
		return 0, nil
	}
	statuses := []publish.Status{publish.StatusDraft, publish.StatusScheduled}
	var ids []int64
	if err := s.db.WithContext(ctx).Model(&Vod{}).
		Where("status IN ? AND published_at <= ?", statuses, now).
		Order("published_at asc").Order("id asc").
		Limit(limit).
		Pluck("id", &ids).Error; err != nil {
		return 0, err
	}

	count := 0
	for _, id := range ids {
		res := s.db.WithContext(ctx).Model(&Vod{}).
			Where("id = ? AND status IN ? AND published_at <= ?", id, statuses, now).
			Updates(map[string]interface{}{
				"status":       publish.StatusApproved,
				"audit_remark": "",
				"published_at": nil,
			})
		if res.Error != nil {
			return 0, res.Error
		}
		if res.RowsAffected > 0 {
			count++
		}
	}
	return count, nil
}

// NotInRecycleCode returns the machine code of a delete-eligibility failure
// (vod_not_in_recycle), or "" when err is not one. It delegates to
// service/vod/recycle so callers and tests can assert on the code without
// importing recycle directly.
func NotInRecycleCode(err error) string { return recycle.NotInRecycleCode(err) }
