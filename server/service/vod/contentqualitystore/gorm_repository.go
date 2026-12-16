// Package contentqualitystore is the production persistence adapter for the D02
// 「内容质量分」 read-only backend slice: it binds
// contentquality.Repository to the real `content_quality_score` table (primary
// key (mid, rid), merged v11 DDL — see
// 20260920000401_create_content_quality_score_table.php +
// 20261010190001_add_v10_scores_to_content_quality_score.php) plus the
// vod/art/manga name lookup v11 ContentQualityService::attachNames does.
//
// The slice is strictly read-only. The four admin operations — ListRanking,
// Distribution, Detail and MarkRecommend — never recompute a score and never
// write a recommend flag (v11/issue #738: the recommend flag is only ever set
// by a human on the content edit page, and the table itself is only ever
// written by `php think quality:rebuild`). This adapter therefore only reads:
//
//   - HasScoreRow — one existence count on (mid, rid), consumed by
//     quality.Service.MarkRecommend to confirm a score row exists;
//   - List — every score row, optionally restricted to one mid; filtering,
//     sorting and pagination stay in contentquality.Service;
//   - Find — one score row by (mid, rid), or nil when absent;
//   - Names — the content name for each rid of one mid in a single
//     `WHERE id IN (...)` query against vod/art/manga (v11 attachNames: one IN
//     query per mid, never N+1). A physically-deleted content simply yields no
//     name, mirroring v11 which leaves the name as "".
//
// The name lookup maps mid to its table with the same constants v11
// MeiliMid/TABLE_BY_MID use: 1→vod, 2→art, 12→manga. Unknown mids (the score
// table can never legitimately contain one, but the guard is cheap) resolve to
// no names rather than an error, exactly as v11's attachNames skips them.
package contentqualitystore

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/contentquality"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/quality"
	"gorm.io/gorm"
)

// GormRepository adapts contentquality.Repository to a *gorm.DB over the real
// content_quality_score table and the vod/art/manga name tables. It owns no
// schema: the tables are created by the migrations (owned elsewhere); this
// adapter only expresses the read-only Repository contract over that column
// shape.
type GormRepository struct {
	db *gorm.DB
}

// NewGormRepository returns a GormRepository backed by db.
func NewGormRepository(db *gorm.DB) *GormRepository {
	return &GormRepository{db: db}
}

// Compile-time assertion that GormRepository satisfies contentquality.Repository.
var _ contentquality.Repository = (*GormRepository)(nil)

// HasScoreRow implements quality.Repository: it reports whether a
// content_quality_score row exists for (mid, rid). This is the read the
// recommend confirmation performs — it writes nothing.
func (r *GormRepository) HasScoreRow(ctx context.Context, mid, rid int) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).
		Model(&contentquality.Score{}).
		Where("mid = ? AND rid = ?", mid, rid).
		Count(&n).Error
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// List implements Repository: it reads every content_quality_score row,
// optionally restricted to one mid (nil = all mids). Range/cold-start
// filtering, ordering and pagination are applied by contentquality.Service, so
// the adapter returns the full scope unsorted.
func (r *GormRepository) List(ctx context.Context, mid *int) ([]contentquality.Score, error) {
	q := r.db.WithContext(ctx).Model(&contentquality.Score{})
	if mid != nil {
		q = q.Where("mid = ?", *mid)
	}
	var rows []contentquality.Score
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// Find implements Repository: it returns one score row by (mid, rid), or
// (nil, nil) when the row does not exist (v11 detail's not_found path).
func (r *GormRepository) Find(ctx context.Context, mid, rid int) (*contentquality.Score, error) {
	var row contentquality.Score
	err := r.db.WithContext(ctx).
		Where("mid = ? AND rid = ?", mid, rid).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// Names implements Repository: it resolves the content name for each rid of one
// mid with a single `WHERE id IN (...)` query against the mid's content table
// (v11 attachNames — one IN query per mid, not N+1). Duplicate rids are
// collapsed first (v11 array_unique). A rid with no matching content row is
// simply absent from the result (v11 leaves its name ""); an unknown mid yields
// no names and no error, mirroring v11's `if (!isKnownMid($mid)) continue;`.
func (r *GormRepository) Names(ctx context.Context, mid int, rids []int) (map[int]string, error) {
	table, ok := nameTable(mid)
	if !ok {
		return map[int]string{}, nil
	}
	rids = dedupe(rids)
	if len(rids) == 0 {
		return map[int]string{}, nil
	}

	var rows []nameRow
	if err := r.db.WithContext(ctx).
		Table(table).
		Select("id", "name").
		Where("id IN ?", rids).
		Find(&rows).Error; err != nil {
		return nil, err
	}

	out := make(map[int]string, len(rows))
	for _, row := range rows {
		out[int(row.ID)] = row.Name
	}
	return out, nil
}

// nameRow is the projection of a content table's (id, name) columns used by the
// attachNames lookup. vod/art/manga all expose `id` (unsigned integer) and
// `name` (varchar 255) with exactly these semantics.
type nameRow struct {
	ID   uint32 `gorm:"column:id"`
	Name string `gorm:"column:name"`
}

// nameTable maps a content module id to its content table (v11
// ContentQualityService::TABLE_BY_MID): 1→vod, 2→art, 12→manga. Any other mid
// is not scored and returns ok=false.
func nameTable(mid int) (string, bool) {
	switch mid {
	case quality.MIDVod:
		return "vod", true
	case quality.MIDArt:
		return "art", true
	case quality.MIDManga:
		return "manga", true
	default:
		return "", false
	}
}

// dedupe returns a copy of ids with duplicates removed, preserving first-seen
// order (v11 array_unique keeps the first occurrence and reindexes).
func dedupe(ids []int) []int {
	seen := make(map[int]struct{}, len(ids))
	out := make([]int, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
