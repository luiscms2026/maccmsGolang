package websiterepeat

import (
	"context"
	"errors"
	"sort"
	"time"

	"gorm.io/gorm"
)

// gormStore is the GORM Store adapter over the real `website` table and its
// related rows. Purge reuses the same related-row cascade as v11
// WebsiteService::deleteRelatedRows (website_i18n / content_tag / content_class
// by mid=11) plus the main-row delete, inside one transaction.
type gormStore struct {
	db *gorm.DB
}

// NewGormStore returns a Store backed by db.
func NewGormStore(db *gorm.DB) Store { return &gormStore{db: db} }

var _ Store = (*gormStore)(nil)

var errMissingDependency = errors.New("websiterepeat: gorm store missing database dependency")

// NonRecycled implements Store.
func (s *gormStore) NonRecycled(ctx context.Context) ([]Row, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	type row struct {
		ID         int32
		Name       string
		TypeID     int32
		RecycledAt *time.Time
	}
	var rows []row
	err := s.db.WithContext(ctx).Table("website").
		Select("id", "name", "type_id", "recycled_at").
		Where("recycled_at IS NULL").
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]Row, 0, len(rows))
	for _, r := range rows {
		out = append(out, Row{ID: r.ID, Name: r.Name, TypeID: r.TypeID, RecycledAt: r.RecycledAt})
	}
	return out, nil
}

// Purge implements Store: physically deletes the given website ids and their
// related rows in one transaction, returning the ids actually deleted.
func (s *gormStore) Purge(ctx context.Context, ids []int32) ([]int32, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	if len(ids) == 0 {
		return nil, nil
	}
	var deleted []int32
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, id := range ids {
			var count int64
			if err := tx.Table("website").Where("id = ?", id).Count(&count).Error; err != nil {
				return err
			}
			if count == 0 {
				continue
			}
			if err := tx.Exec("DELETE FROM website_i18n WHERE website_id = ?", id).Error; err != nil {
				return err
			}
			if err := tx.Exec("DELETE FROM content_tag WHERE mid = ? AND rid = ?", 11, id).Error; err != nil {
				return err
			}
			if err := tx.Exec("DELETE FROM content_class WHERE mid = ? AND rid = ?", 11, id).Error; err != nil {
				return err
			}
			if err := tx.Exec("DELETE FROM website WHERE id = ?", id).Error; err != nil {
				return err
			}
			deleted = append(deleted, id)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(deleted, func(i, j int) bool { return deleted[i] < deleted[j] })
	return deleted, nil
}
