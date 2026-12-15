// Package t26 is the D10 collect type-mapping (分类绑定) integration slice. It
// wires the existing service/collect/binding package — the read-only matching
// rules (exact → custom `collect.vod_type_map` → fuzzy) plus the binding column
// write semantics expressed through the Store interface — onto a real
// *gorm.DB, and drives the full auto-bind → persist → manual-bind/unbind
// pipeline exactly as an integrator would.
//
// The only production-grade code here is GormStore, the persistence adapter for
// binding.Store over the `type` and `collect` tables; the binding package stays
// persistence-agnostic and no matching rule is re-modeled here.
package t26

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/binding"
	"gorm.io/gorm"
)

// collectRow projects the `collect` columns this adapter touches (id, mid,
// binding). In v11 the binding column is JSON (MySQL); here it is stored as
// TEXT and (de)serialized with encoding/json, which is equivalent for the
// map[string]int64 (remote id -> local type id) shape this slice reads and
// writes.
type collectRow struct {
	ID      int64  `gorm:"column:id;primaryKey"`
	Mid     int8   `gorm:"column:mid"`
	Binding string `gorm:"column:binding"`
}

// TableName pins the `collect` table name.
func (collectRow) TableName() string { return "collect" }

// typeRow projects the `type` columns the adapter checks (id, mid). Name is not
// read by the Store contract — MatchUnbound consumes already-fetched LocalType
// values — but it is kept so the fixture can seed realistic rows.
type typeRow struct {
	ID   int64  `gorm:"column:id;primaryKey"`
	Name string `gorm:"column:name"`
	Mid  int8   `gorm:"column:mid"`
}

// TableName pins the `type` table name.
func (typeRow) TableName() string { return "type" }

// GormStore adapts binding.Store to a *gorm.DB over the real `type` and
// `collect` tables. It is the integration-layer adapter: the binding service
// keeps talking to the Store interface while this package owns the SQL mapping.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

// Collect implements binding.Store. It returns the collect row's mid and its
// binding map, or binding.ErrNotFound when the row does not exist.
func (s *GormStore) Collect(ctx context.Context, id int64) (int8, map[string]int64, error) {
	var row collectRow
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, nil, binding.ErrNotFound
	}
	if err != nil {
		return 0, nil, err
	}
	b := map[string]int64{}
	if row.Binding != "" {
		if err := json.Unmarshal([]byte(row.Binding), &b); err != nil {
			return 0, nil, err
		}
	}
	return row.Mid, b, nil
}

// TypeExists implements binding.Store. A type matches only when both its id and
// its mid equal the collect's mid (v11 bindMany guard).
func (s *GormStore) TypeExists(ctx context.Context, typeID int64, mid int8) (bool, error) {
	var n int64
	err := s.db.WithContext(ctx).Model(&typeRow{}).
		Where("id = ? AND mid = ?", typeID, mid).
		Count(&n).Error
	return n > 0, err
}

// SaveBinding implements binding.Store. It rewrites the binding JSON column for
// a row the service has already loaded; a missing row is still reported as
// binding.ErrNotFound to satisfy the contract.
func (s *GormStore) SaveBinding(ctx context.Context, id int64, b map[string]int64) error {
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	res := s.db.WithContext(ctx).Model(&collectRow{}).Where("id = ?", id).Update("binding", string(data))
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		var n int64
		if err := s.db.WithContext(ctx).Model(&collectRow{}).Where("id = ?", id).Count(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			return binding.ErrNotFound
		}
	}
	return nil
}
