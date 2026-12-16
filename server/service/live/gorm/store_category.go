package livegorm

import (
	"context"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/live/category"
	"gorm.io/gorm"
)

// CategoryStore adapts category.Store to a *gorm.DB over the live_category and
// live tables. DeleteMigratesChannels runs in one transaction (v11
// DeadlockRetry + Db::transaction): find the category, move its channels to
// cate_id=0 (touching updated_at, v11 LiveCategoryService::delete:207), then
// delete the category row — atomically.
type CategoryStore struct {
	db  *gorm.DB
	now func() time.Time
}

// NewCategoryStore returns a CategoryStore backed by db.
func NewCategoryStore(db *gorm.DB) *CategoryStore {
	return &CategoryStore{db: db, now: time.Now}
}

var _ category.Store = (*CategoryStore)(nil)

// Find implements category.Store.
func (s *CategoryStore) Find(ctx context.Context, id uint32) (*category.Category, error) {
	var m LiveCategory
	err := s.db.WithContext(ctx).Where("id = ?", id).Take(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c := modelToCategory(&m)
	return &c, nil
}

// Create implements category.Store.
func (s *CategoryStore) Create(ctx context.Context, c *category.Category) (*category.Category, error) {
	now := s.now()
	m := LiveCategory{
		Name: c.Name, En: c.En, Pic: c.Pic,
		Sort: uint16(c.Sort), Status: c.Status,
		Created: &now, Updated: &now,
	}
	if err := s.db.WithContext(ctx).Create(&m).Error; err != nil {
		return nil, err
	}
	out := modelToCategory(&m)
	return &out, nil
}

// Update implements category.Store. It re-reads the row after the UPDATE so a
// missing row still reports (nil, nil): RowsAffected==0 is ambiguous on MySQL
// (a no-op update also reports 0), so existence is decided by the follow-up
// read, not by the affected-row count.
func (s *CategoryStore) Update(ctx context.Context, c *category.Category) (*category.Category, error) {
	now := s.now()
	res := s.db.WithContext(ctx).Model(&LiveCategory{}).Where("id = ?", c.ID).Updates(map[string]any{
		"name": c.Name, "en": c.En, "pic": c.Pic,
		"sort": uint16(c.Sort), "status": c.Status,
		"updated_at": now,
	})
	if res.Error != nil {
		return nil, res.Error
	}
	m, err := s.findModel(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	if m == nil {
		return nil, nil
	}
	out := modelToCategory(m)
	return &out, nil
}

// DeleteMigratesChannels implements category.Store.
func (s *CategoryStore) DeleteMigratesChannels(ctx context.Context, id uint32) (int, bool, error) {
	var (
		moved int64
		found bool
	)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cnt int64
		if err := tx.Model(&LiveCategory{}).Where("id = ?", id).Count(&cnt).Error; err != nil {
			return err
		}
		if cnt == 0 {
			return nil
		}
		found = true

		// v11 LiveCategoryService::delete:207 — move the channels to cate_id=0
		// and touch updated_at, in the same transaction.
		now := s.now()
		res := tx.Model(&Live{}).Where("cate_id = ?", id).
			Updates(map[string]any{"cate_id": uint32(0), "updated_at": now})
		if res.Error != nil {
			return res.Error
		}
		moved = res.RowsAffected

		if err := tx.Where("id = ?", id).Delete(&LiveCategory{}).Error; err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return 0, false, err
	}
	return int(moved), found, nil
}

// List implements category.Store: sort ASC, id ASC, plus the total count.
func (s *CategoryStore) List(ctx context.Context, page, perPage int) ([]category.Category, int, error) {
	db := s.db.WithContext(ctx).Model(&LiveCategory{})
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		return []category.Category{}, int(total), nil
	}
	var models []LiveCategory
	err := db.Order("sort ASC, id ASC").
		Offset((page - 1) * perPage).Limit(perPage).
		Find(&models).Error
	if err != nil {
		return nil, 0, err
	}
	items := make([]category.Category, 0, len(models))
	for i := range models {
		items = append(items, modelToCategory(&models[i]))
	}
	return items, int(total), nil
}

// findModel loads a category row or returns (nil, nil) when it does not exist.
func (s *CategoryStore) findModel(ctx context.Context, id uint32) (*LiveCategory, error) {
	var m LiveCategory
	err := s.db.WithContext(ctx).Where("id = ?", id).Take(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func modelToCategory(m *LiveCategory) category.Category {
	return category.Category{
		ID: m.ID, Name: m.Name, En: m.En, Pic: m.Pic,
		Sort: uint32(m.Sort), Status: m.Status,
	}
}
