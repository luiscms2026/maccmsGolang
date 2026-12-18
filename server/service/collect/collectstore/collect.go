package collectstore

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/collectcfg"
	"gorm.io/gorm"
)

// Find implements collectcfg.Store: reads the raw row (plaintext AppKey) or
// collectcfg.ErrNotFound.
func (s *Store) Find(ctx context.Context, id int64) (*collectcfg.Row, error) {
	var m Collect
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, collectcfg.ErrNotFound
		}
		return nil, err
	}
	row := s.collectToRow(m)
	return &row, nil
}

// Insert implements collectcfg.Store: persists a new row and returns its
// assigned id. The adapter owns created_at/updated_at.
func (s *Store) Insert(ctx context.Context, row collectcfg.Row) (int64, error) {
	m := s.rowToCollect(row)
	if err := s.db.WithContext(ctx).Create(&m).Error; err != nil {
		return 0, err
	}
	return m.ID, nil
}

// Update implements collectcfg.Store: writes only the non-nil fields of patch
// and returns collectcfg.ErrNotFound when the row does not exist. The adapter
// owns updated_at. The write is a single UPDATE (atomic); the RowsAffected==0
// branch re-checks existence so a no-op update (e.g. MySQL reporting 0 changed
// rows for identical values) is not misreported as not_found.
func (s *Store) Update(ctx context.Context, id int64, patch collectcfg.Write) error {
	updates := map[string]any{}
	if patch.Name != nil {
		updates["name"] = *patch.Name
	}
	if patch.URL != nil {
		updates["url"] = *patch.URL
	}
	if patch.Type != nil {
		updates["type"] = *patch.Type
	}
	if patch.Mid != nil {
		updates["mid"] = *patch.Mid
	}
	if patch.AppID != nil {
		updates["appid"] = *patch.AppID
	}
	if patch.AppKey != nil {
		updates["appkey"] = *patch.AppKey
	}
	if patch.Param != nil {
		updates["param"] = *patch.Param
	}
	if patch.Filter != nil {
		updates["filter"] = *patch.Filter
	}
	if patch.FilterFrom != nil {
		updates["filter_from"] = marshalJSON(*patch.FilterFrom)
	}
	if patch.FilterYear != nil {
		updates["filter_year"] = marshalJSON(*patch.FilterYear)
	}
	if patch.Opt != nil {
		updates["opt"] = *patch.Opt
	}
	if patch.SyncPicOpt != nil {
		updates["sync_pic_opt"] = *patch.SyncPicOpt
	}
	if patch.InRule != nil {
		updates["inrule"] = marshalJSON(*patch.InRule)
	}
	if patch.UpRule != nil {
		updates["uprule"] = marshalJSON(*patch.UpRule)
	}
	if patch.URLRole != nil {
		updates["urlrole"] = *patch.URLRole
	}
	updates["updated_at"] = s.nowString()

	res := s.db.WithContext(ctx).Model(&Collect{}).Where("id = ?", id).Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		var count int64
		if err := s.db.WithContext(ctx).Model(&Collect{}).Where("id = ?", id).Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			return collectcfg.ErrNotFound
		}
	}
	return nil
}

// Delete implements collectcfg.Store: removes the row, or
// collectcfg.ErrNotFound when it does not exist.
func (s *Store) Delete(ctx context.Context, id int64) error {
	res := s.db.WithContext(ctx).Where("id = ?", id).Delete(&Collect{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return collectcfg.ErrNotFound
	}
	return nil
}

// List implements collectcfg.Store: rows newest-first (id desc), page is
// 1-based, plus the total count.
func (s *Store) List(ctx context.Context, page, perPage int) ([]collectcfg.Row, int64, error) {
	var total int64
	if err := s.db.WithContext(ctx).Model(&Collect{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	var rows []Collect
	if err := s.db.WithContext(ctx).
		Order("id DESC").
		Offset((page - 1) * perPage).
		Limit(perPage).
		Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	out := make([]collectcfg.Row, 0, len(rows))
	for i := range rows {
		out = append(out, s.collectToRow(rows[i]))
	}
	return out, total, nil
}
