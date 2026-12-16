// Package deletecascade implements the D02 physical-delete split-table cascade:
// after the full-batch recycle gate passes, delete each selected vod's children
// rows by vod_id in v11's fixed order, then the main row.
//
// It owns exactly the cascade named in the task — "锁行校验全回收后，按 vod_id
// 先删 vod_play_source/url、vod_down_source/url、vod_plot、vod_person、
// vod_i18n 再删主表" — and nothing else. The eligibility rule (every selected
// row must already be in the recycle bin) stays in service/vod/recycle, which
// this slice reuses unchanged; the split-table models come from
// service/vod/entity. No cache, index, hook or disk-image side effects live
// here: those post-commit actions (cacheKey->bumpDomain, Meili sync,
// page-cache invalidation, deleteOwnDiskImages) belong to the 04/05/16 domains
// and are injected by the integrator.
//
// The v11 reference is VodService::delete
// (app/common/service/VodService.php:1693): it locks the rows, rejects the
// whole batch with vod_not_in_recycle if any row has recycled_at === null, then
// per row deletes vod_play_url → vod_play_source → vod_down_url →
// vod_down_source → vod_person → vod_plot → vod_i18n → vod, and returns
// count(rows). v11 additionally deletes the D03 catalog association rows
// `content_tag`/`content_class` (mid=1, rid=vodId) inside the same loop; those
// tables are owned by D03/catalog and have no Go model package yet, so they are
// intentionally left to the integrator — deleting them here would reach across
// the domain boundary and import an unowned model.
package deletecascade

import (
	"context"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/recycle"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Service is the physical-delete cascade executor. It opens one transaction,
// selects the target rows under an update lock, requires the whole batch to be
// in the recycle bin (delegating to service/vod/recycle.AssertDeleteEligible),
// then deletes the children split tables and finally the main rows. Unknown ids
// are not passed in (WHERE id IN (...) returns only existing rows), so a
// non-existent id is ignored by construction, exactly as v11 does.
type Service struct {
	db *gorm.DB
}

// New builds a Service on the given database handle.
func New(db *gorm.DB) *Service {
	return &Service{db: db}
}

// NotInRecycleCode returns the machine code of a delete-eligibility failure
// (vod_not_in_recycle), or "" when err is not one. It delegates to
// service/vod/recycle so callers and tests can assert on the code without a
// second import.
func NotInRecycleCode(err error) string { return recycle.NotInRecycleCode(err) }

// lockedRow is the minimal vod shape read under the row lock to decide
// eligibility and drive the cascade. Only id and recycled_at matter here.
type lockedRow struct {
	ID         int64      `gorm:"column:id;primaryKey"`
	RecycledAt *time.Time `gorm:"column:recycled_at"`
}

// TableName pins the row to the vod table.
func (lockedRow) TableName() string { return "vod" }

// Delete physically removes the rows among ids, cascading to their split-table
// children. It mirrors v11 VodService::delete: lock rows → require all recycled
// → per-row cascade delete children in v11's order → delete main rows. If any
// selected row is not recycled the whole batch is rejected with
// vod_not_in_recycle and nothing is deleted (the transaction rolls back); ids
// that do not exist are ignored. The returned count is the number of main-table
// rows actually deleted.
func (s *Service) Delete(ctx context.Context, ids []int64) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	deleted := 0
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rows []lockedRow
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
		for _, r := range rows {
			if err := deleteChildren(tx, r.ID); err != nil {
				return err
			}
		}
		res := tx.Where("id IN ?", ids).Delete(&entity.Vod{})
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

// deleteChildren removes one vod's split-table rows in v11's exact order
// (vod_play_url → vod_play_source → vod_down_url → vod_down_source →
// vod_person → vod_plot → vod_i18n). The D03 `content_tag`/`content_class`
// rows are out of scope (see package comment).
func deleteChildren(tx *gorm.DB, vodID int64) error {
	if err := tx.Where("vod_id = ?", vodID).Delete(&entity.VodPlayURL{}).Error; err != nil {
		return err
	}
	if err := tx.Where("vod_id = ?", vodID).Delete(&entity.VodPlaySource{}).Error; err != nil {
		return err
	}
	if err := tx.Where("vod_id = ?", vodID).Delete(&entity.VodDownURL{}).Error; err != nil {
		return err
	}
	if err := tx.Where("vod_id = ?", vodID).Delete(&entity.VodDownSource{}).Error; err != nil {
		return err
	}
	if err := tx.Where("vod_id = ?", vodID).Delete(&entity.VodPerson{}).Error; err != nil {
		return err
	}
	if err := tx.Where("vod_id = ?", vodID).Delete(&entity.VodPlot{}).Error; err != nil {
		return err
	}
	if err := tx.Where("vod_id = ?", vodID).Delete(&entity.VodI18n{}).Error; err != nil {
		return err
	}
	return nil
}
