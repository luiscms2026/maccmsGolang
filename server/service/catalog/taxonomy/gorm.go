package taxonomy

import (
	"context"
	"errors"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"time"
)

type GormStore struct{ DB *gorm.DB }

func (store GormStore) by(ctx context.Context, condition string, value any) (*Type, error) {
	var row Type
	err := store.DB.WithContext(ctx).Table("type").Where(condition, value).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &row, err
}
func (store GormStore) Find(ctx context.Context, id int32) (*Type, error) {
	return store.by(ctx, "id = ?", id)
}
func (store GormStore) FindByEn(ctx context.Context, en string) (*Type, error) {
	return store.by(ctx, "en = ?", en)
}
func (store GormStore) HasChildren(ctx context.Context, id int32) (bool, error) {
	var count int64
	err := store.DB.WithContext(ctx).Table("type").Where("pid = ?", id).Count(&count).Error
	return count > 0, err
}
func (store GormStore) Create(ctx context.Context, row *Type) (*Type, error) {
	err := store.DB.WithContext(ctx).Table("type").Create(row).Error
	return row, err
}
func (store GormStore) Update(ctx context.Context, row *Type) (*Type, error) {
	err := store.DB.WithContext(ctx).Table("type").Where("id = ?", row.ID).Updates(map[string]any{"name": row.Name, "en": row.En, "mid": row.Mid, "pid": row.Pid, "updated_at": time.Now()}).Error
	return row, err
}
func (store GormStore) SyncVodParent(ctx context.Context, id, parent int32) error {
	return store.DB.WithContext(ctx).Table("vod").Where("type_id = ?", id).Update("type_id_1", parent).Error
}

func (store GormStore) Delete(ctx context.Context, ids []int32) error {
	return store.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rows []Type
		if err := tx.Table("type").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id IN ? OR pid IN ?", ids, ids).Order("id").Find(&rows).Error; err != nil {
			return err
		}
		deleting := map[int32]bool{}
		for _, id := range ids {
			deleting[id] = true
		}
		found := 0
		for _, row := range rows {
			table := contentTableByMid[row.Mid]
			if deleting[row.ID] {
				found++
				if table != "" {
					var refs []int32
					if err := tx.Table(table).Clauses(clause.Locking{Strength: "UPDATE"}).Where("type_id = ?", row.ID).Limit(1).Pluck("id", &refs).Error; err != nil {
						return err
					}
					if len(refs) > 0 {
						return ErrTypeHasContent
					}
				}
				continue
			}
			if table != "" {
				if err := tx.Table(table).Where("type_id = ?", row.ID).Update("type_id_1", 0).Error; err != nil {
					return err
				}
			}
		}
		if found != len(ids) {
			return ErrNotFound
		}
		if err := tx.Table("type").Where("pid IN ?", ids).Update("pid", 0).Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM type_i18n WHERE type_id IN ?", ids).Error; err != nil {
			return err
		}
		return tx.Exec("DELETE FROM `type` WHERE id IN ?", ids).Error
	})
}
func (store GormStore) MoveContent(ctx context.Context, table string, ids []int32, targetID int32) (int64, error) {
	var affected int64
	err := store.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rows []Type
		if err := tx.Table("type").Clauses(clause.Locking{Strength: "SHARE"}).Where("id IN ? OR id = ?", ids, targetID).Order("id").Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) != len(ids)+1 {
			return ErrNotFound
		}
		var parent int32
		for _, row := range rows {
			if contentTableByMid[row.Mid] != table || table == "" {
				return ErrValidationFailed
			}
			if row.ID == targetID {
				parent = row.Pid
			}
		}
		result := tx.Table(table).Where("type_id IN ?", ids).Updates(map[string]any{"type_id": targetID, "type_id_1": parent})
		affected = result.RowsAffected
		return result.Error
	})
	return affected, err
}

type Admin struct {
	*Service
	DB *gorm.DB
}

func NewAdmin(db *gorm.DB) *Admin { return &Admin{New(GormStore{db}, DefaultPinyin), db} }
func (admin *Admin) write(ctx context.Context, save func(*Service) (*Type, error)) (*Type, error) {
	var row *Type
	err := admin.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var ids []int32
		if err := tx.Table("type").Clauses(clause.Locking{Strength: "UPDATE"}).Order("id").Pluck("id", &ids).Error; err != nil {
			return err
		}
		var err error
		row, err = save(New(GormStore{tx}, DefaultPinyin))
		return err
	})
	return row, err
}
func (admin *Admin) Create(ctx context.Context, input TypeCreateInput) (*Type, error) {
	return admin.write(ctx, func(service *Service) (*Type, error) { return service.Create(ctx, input) })
}
func (admin *Admin) Update(ctx context.Context, id int32, input TypeUpdateInput) (*Type, error) {
	return admin.write(ctx, func(service *Service) (*Type, error) { return service.Update(ctx, id, input) })
}
