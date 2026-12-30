package classes

import (
	"context"
	"errors"
	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type GormStore struct{ DB *gorm.DB }

func (store GormStore) find(ctx context.Context, condition string, args ...any) (*Class, bool, error) {
	var row Class
	err := store.DB.WithContext(ctx).Table("class").Where(condition, args...).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	return &row, err == nil, err
}
func (store GormStore) FindByName(ctx context.Context, mid Mid, name string) (*Class, bool, error) {
	return store.find(ctx, "mid=? AND name=?", mid, name)
}
func (store GormStore) FindByID(ctx context.Context, id int32) (*Class, bool, error) {
	return store.find(ctx, "id=?", id)
}
func (store GormStore) List(ctx context.Context, mid *Mid) ([]Class, error) {
	query := store.DB.WithContext(ctx).Table("class")
	if mid != nil {
		query = query.Where("mid=?", *mid)
	}
	var rows []Class
	err := query.Order("use_count DESC,id DESC").Find(&rows).Error
	return rows, err
}
func classError(err error) error {
	var duplicate *mysql.MySQLError
	if errors.As(err, &duplicate) && duplicate.Number == 1062 {
		return ErrNameConflict
	}
	return err
}
func (store GormStore) Insert(ctx context.Context, name string, mid Mid) (*Class, error) {
	row := Class{Name: name, Mid: mid}
	err := store.DB.WithContext(ctx).Table("class").Create(&row).Error
	return &row, classError(err)
}
func (store GormStore) Update(ctx context.Context, id int32, name string, mid Mid) (*Class, error) {
	var row Class
	err := store.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Table("class").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=?", id).Take(&row).Error; err != nil {
			return err
		}
		if row.Mid != mid {
			used, err := (GormStore{tx}).Referenced(ctx, []int32{id})
			if err != nil {
				return err
			}
			if used {
				return ErrClassMidLocked
			}
		}
		row.Name = name
		row.Mid = mid
		return tx.Table("class").Where("id=?", id).Updates(map[string]any{"name": name, "mid": mid}).Error
	})
	return &row, classError(err)
}
func (store GormStore) Referenced(ctx context.Context, ids []int32) (bool, error) {
	var count int64
	err := store.DB.WithContext(ctx).Table("content_class").Where("class_id IN ?", ids).Count(&count).Error
	return count > 0, err
}
func (store GormStore) Delete(ctx context.Context, ids []int32) error {
	return store.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var refs []int32
		if err := tx.Table("content_class").Clauses(clause.Locking{Strength: "UPDATE"}).Where("class_id IN ?", ids).Limit(1).Pluck("class_id", &refs).Error; err != nil {
			return err
		}
		if len(refs) > 0 {
			return ErrClassInUse
		}
		return tx.Exec("DELETE FROM class WHERE id IN ?", ids).Error
	})
}
