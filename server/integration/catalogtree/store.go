// Package catalogtree is the D03 catalog integration slice for parent
// migration and derived-parent consistency (父级迁移及关联一致性). It wires the
// existing service/catalog/taxonomy package — whose Update path already models
// v11 TypeService::update's parent move (pid change) plus the vod.type_id_1
// derived-parent sync and the parent/child mid-consistency guards
// (TypeService.php:383, assertParentValid) — onto a real *gorm.DB, and drives
// it through the same call surface an integrator would use.
//
// The only production-grade code here is GormStore, the persistence adapter for
// taxonomy.Store over the `type` and `vod` tables; the taxonomy service itself
// stays persistence-agnostic (Store interface). No rule is re-modeled here.
//
// Scope / 待联调 (pending wiring):
//
//   - This slice is service-level only. No HTTP routes, permissions or error
//     mapping are mounted; no MySQL+Valkey TestD03 acceptance runs here — only
//     isolated synthetic SQLite integration tests.
//   - Delete (type_has_content + orphan promotion, TypeService.php:518) is
//     wired through taxonomy.Deleter: GormStore.Delete runs the whole slice in
//     one transaction with `SELECT ... FOR UPDATE` row locks, so a cross-table
//     failure rolls the batch back atomically. MoveContent (TypeService.php:644)
//     is not implemented upstream yet, so it stays out of scope and reported
//     as pending, not fabricated.
//   - v11 runs the type.pid update and the vod.type_id_1 sync inside one
//     Db::transaction. taxonomy.Store exposes them as two separate calls
//     (Update then SyncVodParent), so GormStore.Update performs the type row
//     update and the conditional derived-parent sync atomically in one
//     transaction (the subsequent SyncVodParent call is idempotent). This
//     preserves type.pid / vod.type_id_1 consistency if the vod update fails.
//   - The service-level Find/validation is still outside GormStore.Update's
//     transaction, so MySQL/InnoDB row locking (v11 lock(true)) and validation
//     under the locked transaction remain production wiring work (待联调).
package catalogtree

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/taxonomy"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// contentTableByMid maps a type mid to its content table, mirroring v11
// TypeService::CONTENT_TABLES (app/common/service/TypeService.php). Mids
// without a mapping (3=topic, 9=role) have no content table, so their types
// never block deletion and their orphans have no derived-parent reset. This is
// the integration-layer copy of taxonomy's unexported table; the GormStore owns
// the SQL table mapping, so it is authoritative here.
var contentTableByMid = map[int8]string{
	1:  "vod",
	2:  "art",
	8:  "actor",
	11: "website",
	12: "manga",
}

// typeRow is the projection of the `type` columns this adapter touches
// (id, name, en, mid, pid). It intentionally omits status/sort/tpl and i18n
// columns: parent migration and derived-parent sync never read or write them,
// mirroring the minimal view in taxonomy.Type.
type typeRow struct {
	ID   int32  `gorm:"column:id;primaryKey;autoIncrement"`
	Name string `gorm:"column:name"`
	En   string `gorm:"column:en"`
	Mid  int8   `gorm:"column:mid"`
	Pid  int32  `gorm:"column:pid"`
}

// TableName pins the `type` table name.
func (typeRow) TableName() string { return "type" }

// vodRow is the projection of the `vod` columns touched by SyncVodParent
// (type_id, type_id_1); the full vod column set is not needed here.
type vodRow struct {
	ID      int32 `gorm:"column:id;primaryKey;autoIncrement"`
	TypeID  int32 `gorm:"column:type_id"`
	TypeID1 int32 `gorm:"column:type_id_1"`
}

// TableName pins the `vod` table name.
func (vodRow) TableName() string { return "vod" }

// GormStore adapts taxonomy.Store to a *gorm.DB over the real `type` and `vod`
// tables. It is the integration-layer adapter: the taxonomy service keeps
// talking to the Store interface while this package owns the SQL mapping.
//
// The `type.en` lookup mirrors the `utf8mb4_0900_ai_ci` column collation with a
// case-insensitive LOWER(en) = LOWER(?) comparison (aliases are a-z0-9- after
// resolveEn, so the ASCII-only LOWER is equivalent for this slice).
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

// FindByEn implements taxonomy.Store. A missing row is reported as (nil, nil),
// matching the service's "not found" convention.
func (s *GormStore) FindByEn(ctx context.Context, en string) (*taxonomy.Type, error) {
	var row typeRow
	err := s.db.WithContext(ctx).Where("LOWER(en) = LOWER(?)", en).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return toType(row), nil
}

// Find implements taxonomy.Store. A missing row is reported as (nil, nil).
func (s *GormStore) Find(ctx context.Context, id int32) (*taxonomy.Type, error) {
	var row typeRow
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return toType(row), nil
}

// HasChildren implements taxonomy.Store.
func (s *GormStore) HasChildren(ctx context.Context, id int32) (bool, error) {
	var n int64
	if err := s.db.WithContext(ctx).Model(&typeRow{}).Where("pid = ?", id).Count(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}

// Create implements taxonomy.Store. It inserts the row and returns it with the
// database-assigned id populated.
func (s *GormStore) Create(ctx context.Context, t *taxonomy.Type) (*taxonomy.Type, error) {
	row := typeRow{Name: t.Name, En: t.En, Mid: t.Mid, Pid: t.Pid}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return nil, err
	}
	return toType(row), nil
}

// Update implements taxonomy.Store. It rewrites the row identified by t.ID and
// re-reads it; a row that no longer exists yields (nil, nil) (the service maps
// that to ErrNotFound).
//
// In the same transaction it applies the v11 TypeService::update derived-parent
// sync when a mid=1 type's pid actually changes (oldMid=1, newMid=1,
// oldPid!=newPid). The service still calls SyncVodParent afterwards on the
// same condition; repeating the UPDATE with the same value is idempotent, while
// doing it here guarantees a failure in the vod update rolls back type.pid
// instead of leaving the two tables divergent.
func (s *GormStore) Update(ctx context.Context, t *taxonomy.Type) (*taxonomy.Type, error) {
	var updated *taxonomy.Type
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var old typeRow
		if err := tx.Where("id = ?", t.ID).First(&old).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		if err := tx.Model(&typeRow{}).
			Where("id = ?", t.ID).
			Updates(map[string]any{
				"name": t.Name,
				"en":   t.En,
				"mid":  t.Mid,
				"pid":  t.Pid,
			}).Error; err != nil {
			return err
		}
		if old.Mid == 1 && t.Mid == 1 && old.Pid != t.Pid {
			if err := tx.Exec(
				`UPDATE vod SET type_id_1 = ? WHERE type_id = ?`,
				t.Pid, t.ID,
			).Error; err != nil {
				return err
			}
		}
		var row typeRow
		if err := tx.Where("id = ?", t.ID).First(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		updated = toType(row)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// SyncVodParent implements taxonomy.Store, mirroring v11 TypeService::update's
// `Db::name('vod')->where('type_id', $id)->update(['type_id_1' => $pid])`.
func (s *GormStore) SyncVodParent(ctx context.Context, typeID, parentID int32) error {
	return s.db.WithContext(ctx).Exec(
		`UPDATE vod SET type_id_1 = ? WHERE type_id = ?`,
		parentID, typeID,
	).Error
}

// Delete implements taxonomy.Deleter, mirroring v11 TypeService::delete
// (app/common/service/TypeService.php:518). It runs the whole slice inside one
// transaction and row-locks the affected type rows (`lock(true)` → SELECT ...
// FOR UPDATE), so the existence check, the per-mid content check, the orphan
// promotion and the row removal are atomic: a failure on any cross-table step
// (e.g. the orphan's content-derived-parent reset) rolls the whole batch back.
//
// ids must already be normalized (non-empty, positive, de-duplicated) by
// taxonomy.Service.Delete.
func (s *GormStore) Delete(ctx context.Context, ids []int32) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 1. Lock the rows being deleted and require every id to exist
		// (Type::whereIn('id', $ids)->lock(true); count mismatch → not_found).
		var rows []typeRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id IN ?", ids).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) != len(ids) {
			return taxonomy.ErrNotFound
		}

		// 2. Content check per deleted row: any content row with type_id or
		// type_id_1 equal to it (in the table mapped by its mid) blocks the
		// whole batch (type_has_content).
		for _, row := range rows {
			table := contentTableByMid[row.Mid]
			if table == "" {
				continue
			}
			var cc int64
			if err := tx.Table(table).
				Where("type_id = ? OR type_id_1 = ?", row.ID, row.ID).
				Count(&cc).Error; err != nil {
				return err
			}
			if cc > 0 {
				return taxonomy.ErrTypeHasContent
			}
		}

		// 3. Orphan promotion: surviving children (pid in ids, id not in ids)
		// are locked, their content rows' derived parent is reset to 0 (= new
		// pid), and then the child is promoted to top-level.
		var orphans []typeRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("pid IN ? AND id NOT IN ?", ids, ids).
			Find(&orphans).Error; err != nil {
			return err
		}
		for _, orphan := range orphans {
			table := contentTableByMid[orphan.Mid]
			if table != "" {
				if err := tx.Table(table).
					Where("type_id = ?", orphan.ID).
					Update("type_id_1", 0).Error; err != nil {
					return err
				}
			}
		}
		if len(orphans) > 0 {
			orphanIDs := make([]int32, 0, len(orphans))
			for _, orphan := range orphans {
				orphanIDs = append(orphanIDs, orphan.ID)
			}
			if err := tx.Model(&typeRow{}).
				Where("id IN ?", orphanIDs).
				Update("pid", 0).Error; err != nil {
				return err
			}
		}

		// 4. Remove the deleted rows.
		return tx.Where("id IN ?", ids).Delete(&typeRow{}).Error
	})
}

// Compile-time guarantee that GormStore satisfies taxonomy.Deleter, so
// taxonomy.Service.Delete routes to the real transaction/row-lock path instead
// of ErrDeleteUnsupported.
var _ taxonomy.Deleter = (*GormStore)(nil)

// toType converts a persisted row into the taxonomy view.
func toType(r typeRow) *taxonomy.Type {
	return &taxonomy.Type{ID: r.ID, Name: r.Name, En: r.En, Mid: r.Mid, Pid: r.Pid}
}
