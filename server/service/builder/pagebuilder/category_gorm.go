package pagebuilder

import (
	"context"
	"fmt"
	"sync"

	channelstrip "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-channel_strip-template-twig"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
	"gorm.io/gorm"
)

// typeRow is the minimal projection of the `type` table the channel nav reads
// (id / name / en / mid / pid / status / sort), mirroring the v11 taxonomy
// migration (database/migrations/20260910000003_create_taxonomy_tables.php).
// It intentionally reads only the columns mac_type / mac_top_types need; the
// full catalog GORM model stays with the D03 catalog slice.
type typeRow struct {
	ID     int32  `gorm:"column:id"`
	Name   string `gorm:"column:name"`
	En     string `gorm:"column:en"`
	Mid    int8   `gorm:"column:mid"`
	Pid    int32  `gorm:"column:pid"`
	Status int8   `gorm:"column:status"`
	Sort   int16  `gorm:"column:sort"`
}

// TableName returns the v11 `type` table name.
func (typeRow) TableName() string { return "type" }

// GormCategoryResolver is the production CategoryResolver: it resolves
// mac_type / mac_top_types over the `type` table with the v11 visibility filter
// (status = 1) and the v11 ordering (sort, id). The type URL is the factory
// url_rule default /type/{en}.html (id_mode=0, KindType "/type/{en}.html");
// a customized url_rule is the urlrule service's concern, not this read model.
type GormCategoryResolver struct {
	db *gorm.DB

	// hasType caches whether the `type` table exists so a missing table (the
	// taxonomy migration not yet run / a partial test schema) degrades to the
	// empty "no category data" state instead of failing every page resolve.
	once    sync.Once
	hasType bool
}

// NewGormCategoryResolver returns a GormCategoryResolver over db. A nil db
// degrades every read to empty (the "no category data" state), never an error.
func NewGormCategoryResolver(db *gorm.DB) *GormCategoryResolver {
	return &GormCategoryResolver{db: db}
}

// typeTableExists reports whether the `type` table exists (cached once). A nil
// db or a missing table is treated as "no category data", not an error: the
// channel nav then renders without chips, which is the correct empty-database
// behaviour rather than a 502.
func (r *GormCategoryResolver) typeTableExists() bool {
	r.once.Do(func() {
		if r.db == nil {
			return
		}
		r.hasType = r.db.Migrator().HasTable("type")
	})
	return r.hasType
}

func (r *GormCategoryResolver) query(ctx context.Context) *gorm.DB {
	q := r.db.WithContext(ctx).Where("TRIM(name) <> ?", "")
	if s := visibility.From(ctx); s != nil {
		return visibility.Exclude(q, "id", s.PublicIDs())
	}
	return q
}

// TypesByIDs implements CategoryResolver: mac_type({ids, num:0}) rows in the
// requested id order. v11 macType for explicit ids ignores the mid argument and
// resolves cross-module (issue #1612), so the mid parameter is accepted but not
// used as a filter — a navbar can mix vod/art/manga categories.
func (r *GormCategoryResolver) TypesByIDs(ctx context.Context, ids []int, _ int) ([]channelstrip.TypeRow, error) {
	if r.db == nil || len(ids) == 0 || !r.typeTableExists() {
		return nil, nil
	}
	var rows []typeRow
	if err := r.query(ctx).
		Where("id IN ? AND status = 1", ids).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	byID := make(map[int32]typeRow, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}
	out := make([]channelstrip.TypeRow, 0, len(ids))
	for _, id := range ids {
		if row, ok := byID[int32(id)]; ok {
			out = append(out, channelstrip.TypeRow{
				TypeID:   id,
				TypeName: row.Name,
				TypePID:  int(row.Pid),
				URL:      typeRowURL(int(row.ID)),
			})
		}
	}
	return out, nil
}

// TopTypes implements CategoryResolver: mac_top_types(mid, limit) — the
// top-level (pid=0), visible rows of mid, ordered by sort then id, limited.
func (r *GormCategoryResolver) TopTypes(ctx context.Context, mid int, limit int) ([]channelstrip.TypeRow, error) {
	if r.db == nil || limit <= 0 || !r.typeTableExists() {
		return nil, nil
	}
	var rows []typeRow
	if err := r.query(ctx).
		Where("pid = 0 AND mid = ? AND status = 1", mid).
		Order("sort ASC, id ASC").
		Limit(limit).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]channelstrip.TypeRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, channelstrip.TypeRow{
			TypeID:   int(row.ID),
			TypeName: row.Name,
			TypePID:  0,
			URL:      typeRowURL(int(row.ID)),
		})
	}
	return out, nil
}

// typeRowURL is the factory url_rule default mac_url_type(t) target
// (/type/{id}.html under type_id_mode=0, v11 UrlRuleService::resolveAlias mode
// 0 -> the numeric id). It is deterministic and carries no user input.
func typeRowURL(id int) string {
	return fmt.Sprintf("/type/%d.html", id)
}
