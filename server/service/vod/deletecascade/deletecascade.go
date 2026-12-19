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
// vod_down_source → vod_person → vod_plot → vod_i18n → content_tag →
// content_class → vod, and returns count(rows). v11 deletes the two D03 catalog
// association tables content_tag/content_class (mid=1, rid=vodId) inside the
// same loop; this package performs that same cleanup using the minimal local
// GORM models declared in catalog_links.go (the full D03 models/migration stay
// D03-owned), so the whole batch remains one transaction.
//
// Those two D03 tables are created by the separately wired TagClassMigrations()
// in this package (D03-owned; see catalog_links.go). Because that migration is
// wired by the integrator, not here, the cascade checks table presence once per
// batch and deletes content_tag/content_class only when they exist — an absent
// table can hold no rows, so skipping it is the same vacuous cleanup v11 gets
// from its always-present tables. This keeps the D02 vod delete from
// hard-failing on an absent D03 table before the migration lands.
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
		// The two D03 catalog association tables are created by the separately
		// wired TagClassMigrations() (D03-owned). Until that migration lands the
		// tables are absent, which by construction means there are no rows to
		// clean; the cascade therefore deletes them only when they exist so the
		// D02 vod delete never hard-fails on an absent D03 table. Presence is
		// checked once per batch (table existence is stable within a delete).
		hasTagTable := tx.Migrator().HasTable(contentTagTable)
		hasClassTable := tx.Migrator().HasTable(contentClassTable)
		for _, r := range rows {
			if err := deleteChildren(tx, r.ID, hasTagTable, hasClassTable); err != nil {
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

// deleteChildren removes one vod's rows in v11's exact order: the seven split
// tables (vod_play_url → vod_play_source → vod_down_url → vod_down_source →
// vod_person → vod_plot → vod_i18n), then the two D03 catalog association
// tables content_tag → content_class (mid=1, rid=vodId), matching v11
// VodService::delete. The main row is deleted by the caller after every child
// is gone. hasTagTable/hasClassTable tell the cascade whether those two D03
// tables currently exist (checked once per batch by the caller); an absent
// table is skipped because it can hold no rows, while a present table is
// deleted in full. Any failure bubbles up and rolls back the whole transaction,
// so a partial cascade never leaves association rows behind.
func deleteChildren(tx *gorm.DB, vodID int64, hasTagTable, hasClassTable bool) error {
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
	if hasTagTable {
		if err := tx.Where("mid = ? AND rid = ?", midVod, vodID).Delete(&contentTag{}).Error; err != nil {
			return err
		}
	}
	if hasClassTable {
		if err := tx.Where("mid = ? AND rid = ?", midVod, vodID).Delete(&contentClass{}).Error; err != nil {
			return err
		}
	}
	return nil
}
