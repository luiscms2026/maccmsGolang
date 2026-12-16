package publiccategory

import (
	"context"

	"gorm.io/gorm"
)

// GormStore adapts Store to a *gorm.DB over the live_category table. It is a
// plain read adapter: it never applies visibility or the business ordering
// (the Service owns both) — it only returns the raw rows with their status and
// sort so the service can filter status==1 and order sort ASC/id ASC.
//
// The adapter is self-contained: it maps a minimal local read model rather than
// importing the sibling live/gorm package, and it is read-only (no AutoMigrate,
// no writes), so it can sit alongside the livegorm.LiveCategory model without
// touching the migration path.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

var _ Store = (*GormStore)(nil)

// categoryModel is the minimal GORM read model for live_category used by
// GormStore. It maps only the columns this read slice needs (id/sort/status/
// name/en/pic) — the SELECT touches those six columns and nothing else, which
// is exactly the v11 `field(['id','name','en','pic'])` projection plus the two
// assembly columns (sort/status). It is deliberately not exported and not
// registered with any AutoMigrate list: the adapter is read-only.
type categoryModel struct {
	ID     uint32 `gorm:"column:id;primaryKey"`
	Name   string `gorm:"column:name"`
	En     string `gorm:"column:en"`
	Pic    string `gorm:"column:pic"`
	Sort   uint16 `gorm:"column:sort"`
	Status uint8  `gorm:"column:status"`
}

// TableName implements gorm.Tabler.
func (categoryModel) TableName() string { return "live_category" }

// List implements Store. It returns every live_category row ordered by id for
// a deterministic underlying collection; visibility and ordering are the
// service's job.
func (s *GormStore) List(ctx context.Context) ([]CategoryRow, error) {
	var models []categoryModel
	if err := s.db.WithContext(ctx).Order("id ASC").Find(&models).Error; err != nil {
		return nil, err
	}
	rows := make([]CategoryRow, 0, len(models))
	for i := range models {
		m := &models[i]
		rows = append(rows, CategoryRow{
			ID:     m.ID,
			Sort:   uint32(m.Sort),
			Status: m.Status,
			Name:   m.Name,
			En:     m.En,
			Pic:    m.Pic,
		})
	}
	return rows, nil
}
