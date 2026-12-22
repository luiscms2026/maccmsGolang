package tags

import (
	"context"
	"errors"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// tagRow is the GORM shape of the `tag` table (see service/schema/tag for the
// owned DDL). uk_name / uk_slug are the unique keys the service maps to
// ErrNameConflict / ErrSlugConflict.
type tagRow struct {
	ID       int32  `gorm:"column:id;primaryKey;autoIncrement"`
	Name     string `gorm:"column:name"`
	Slug     string `gorm:"column:slug"`
	UseCount int32  `gorm:"column:use_count"`
}

// TableName pins the v11 table name.
func (tagRow) TableName() string { return "tag" }

// contentTagRow is the GORM shape of the `content_tag` table (the write-back
// SetRefs needs).
type contentTagRow struct {
	Mid   int8  `gorm:"column:mid;primaryKey"`
	Rid   int32 `gorm:"column:rid;primaryKey"`
	TagID int32 `gorm:"column:tag_id;primaryKey"`
	Sort  int16 `gorm:"column:sort"`
}

// TableName pins the v11 table name.
func (contentTagRow) TableName() string { return "content_tag" }

// GormStore adapts Store + SyncStore + Lister to a *gorm.DB over the `tag` and
// `content_tag` tables. A nil db fails closed.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a Store (and SyncStore, and Lister) backed by db.
func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

var (
	_ Store     = (*GormStore)(nil)
	_ SyncStore = (*GormStore)(nil)
	_ Lister    = (*GormStore)(nil)
)

var errMissingDependency = errors.New("tags: gorm store missing database dependency")

// isDuplicate returns the conflict kind for a MySQL 1062 duplicate-key error on
// the tag uk_name / uk_slug indexes.
func isDuplicate(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if strings.Contains(msg, "uk_name") {
		return ErrNameConflict
	}
	if strings.Contains(msg, "uk_slug") {
		return ErrSlugConflict
	}
	// Duplicate but the index name is not in the error text: report a slug
	// conflict (the service retries the slug) so the caller still converges.
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return ErrSlugConflict
	}
	return nil
}

func (g *GormStore) FindByName(ctx context.Context, name string) (*Tag, bool, error) {
	if g == nil || g.db == nil {
		return nil, false, errMissingDependency
	}
	var r tagRow
	err := g.db.WithContext(ctx).Where("name = ?", name).First(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &Tag{ID: r.ID, Name: r.Name, Slug: r.Slug, UseCount: r.UseCount}, true, nil
}

func (g *GormStore) FindByID(ctx context.Context, id int32) (*Tag, bool, error) {
	if g == nil || g.db == nil {
		return nil, false, errMissingDependency
	}
	var r tagRow
	err := g.db.WithContext(ctx).Where("id = ?", id).First(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &Tag{ID: r.ID, Name: r.Name, Slug: r.Slug, UseCount: r.UseCount}, true, nil
}

func (g *GormStore) Insert(ctx context.Context, name, slug string) (*Tag, error) {
	if g == nil || g.db == nil {
		return nil, errMissingDependency
	}
	r := tagRow{Name: name, Slug: slug}
	if err := g.db.WithContext(ctx).Create(&r).Error; err != nil {
		if c := isDuplicate(err); c != nil {
			return nil, c
		}
		return nil, err
	}
	return &Tag{ID: r.ID, Name: r.Name, Slug: r.Slug, UseCount: r.UseCount}, nil
}

func (g *GormStore) Update(ctx context.Context, id int32, name, slug string) (*Tag, error) {
	if g == nil || g.db == nil {
		return nil, errMissingDependency
	}
	err := g.db.WithContext(ctx).Model(&tagRow{}).Where("id = ?", id).
		Updates(map[string]any{"name": name, "slug": slug}).Error
	if err != nil {
		if c := isDuplicate(err); c != nil {
			return nil, c
		}
		return nil, err
	}
	t, found, err := g.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}
	return t, nil
}

func (g *GormStore) Referenced(ctx context.Context, ids []int32) (bool, error) {
	if g == nil || g.db == nil {
		return false, errMissingDependency
	}
	var count int64
	err := g.db.WithContext(ctx).Model(&contentTagRow{}).
		Where("tag_id IN ?", ids).Count(&count).Error
	return count > 0, err
}

func (g *GormStore) CountReferences(ctx context.Context) (map[int32]int32, error) {
	if g == nil || g.db == nil {
		return nil, errMissingDependency
	}
	type row struct {
		TagID int32
		N     int32
	}
	var rows []row
	err := g.db.WithContext(ctx).Model(&contentTagRow{}).
		Select("tag_id", "COUNT(*) AS n").
		Group("tag_id").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[int32]int32, len(rows))
	for _, r := range rows {
		out[r.TagID] = r.N
	}
	return out, nil
}

func (g *GormStore) SetUseCounts(ctx context.Context, counts map[int32]int32) error {
	if g == nil || g.db == nil {
		return errMissingDependency
	}
	return g.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&tagRow{}).Where("id > 0").Update("use_count", 0).Error; err != nil {
			return err
		}
		for id, n := range counts {
			if err := tx.Model(&tagRow{}).Where("id = ?", id).Update("use_count", n).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (g *GormStore) Delete(ctx context.Context, ids []int32) error {
	if g == nil || g.db == nil {
		return errMissingDependency
	}
	return g.db.WithContext(ctx).Where("id IN ?", ids).Delete(&tagRow{}).Error
}

func (g *GormStore) SetRefs(ctx context.Context, mid int8, rid int32, tagIDs []int32) error {
	if g == nil || g.db == nil {
		return errMissingDependency
	}
	return g.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("mid = ? AND rid = ?", mid, rid).Delete(&contentTagRow{}).Error; err != nil {
			return err
		}
		for i, tid := range tagIDs {
			row := contentTagRow{Mid: mid, Rid: rid, TagID: tid, Sort: int16(i + 1)}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (g *GormStore) List(ctx context.Context, page, perPage int) ([]Tag, int, error) {
	if g == nil || g.db == nil {
		return nil, 0, errMissingDependency
	}
	db := g.db.WithContext(ctx).Model(&tagRow{})
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	var rows []tagRow
	if err := db.Order("id ASC").Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	out := make([]Tag, 0, len(rows))
	for _, r := range rows {
		out = append(out, Tag{ID: r.ID, Name: r.Name, Slug: r.Slug, UseCount: r.UseCount})
	}
	return out, int(total), nil
}
