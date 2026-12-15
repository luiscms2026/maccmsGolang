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
//   - Delete (type_has_content + orphan promotion, TypeService.php:518) and
//     MoveContent (TypeService.php:644) are not implemented upstream yet —
//     taxonomy only ships Create/Update — so they are out of scope here and
//     reported as pending, not fabricated.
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
)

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

// toType converts a persisted row into the taxonomy view.
func toType(r typeRow) *taxonomy.Type {
	return &taxonomy.Type{ID: r.ID, Name: r.Name, En: r.En, Mid: r.Mid, Pid: r.Pid}
}
