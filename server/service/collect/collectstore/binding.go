package collectstore

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/binding"
	"gorm.io/gorm"
)

// Collect implements binding.Store: reads the collect row's mid and its
// binding map (collect.binding JSON column), or binding.ErrNotFound.
func (s *Store) Collect(ctx context.Context, id int64) (int8, map[string]int64, error) {
	var m Collect
	if err := s.db.WithContext(ctx).
		Select("id", "mid", "binding").
		Where("id = ?", id).
		First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, nil, binding.ErrNotFound
		}
		return 0, nil, err
	}
	return int8(m.Mid), decodeJSONMap(m.Binding), nil
}

// TypeExists implements binding.Store: reports whether a local `type` row with
// the given id and mid exists (the catalog table owned by D03, read-only here).
func (s *Store) TypeExists(ctx context.Context, typeID int64, mid int8) (bool, error) {
	var count int64
	if err := s.db.WithContext(ctx).
		Table("type").
		Where("id = ? AND mid = ?", typeID, int(mid)).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// SaveBinding implements binding.Store: persists the binding map to the
// collect.binding JSON column, or binding.ErrNotFound for a missing row. The
// write is a single atomic UPDATE; the RowsAffected==0 branch re-checks
// existence (see collectcfg.Update).
func (s *Store) SaveBinding(ctx context.Context, id int64, bindings map[string]int64) error {
	res := s.db.WithContext(ctx).Model(&Collect{}).Where("id = ?", id).Updates(map[string]any{
		"binding":    marshalJSON(bindings),
		"updated_at": s.nowString(),
	})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		var count int64
		if err := s.db.WithContext(ctx).Model(&Collect{}).Where("id = ?", id).Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			return binding.ErrNotFound
		}
	}
	return nil
}
