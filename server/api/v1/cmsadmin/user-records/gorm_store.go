package userrecords

import (
	"context"
	"database/sql"
	"fmt"
	"sort"

	"gorm.io/gorm"
)

// GormStore adapts the admin user-record Store to a *gorm.DB over the v11
// `user_record` table, plus the batch user_name / title enrichment the v11
// admin list performs (UserRecordService::resolveUserNames / resolveTitles).
// It maps only the columns this slice reads and deletes; the migration layer
// owns the schema.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

var _ Store = (*GormStore)(nil)

// midContentTables is v11 UserRecordService::MID_CONTENT_TABLES: the content
// table per user_record.mid whose `name` column supplies the list title.
var midContentTables = map[uint8]string{
	1:  "vod",
	2:  "art",
	3:  "topic",
	8:  "actor",
	9:  "role",
	11: "website",
	12: "manga",
}

// recordRow is the read shape for the v11 `user_record` columns this slice
// exposes (the full column set — v11 adminFormat).
type recordRow struct {
	ID        int64          `gorm:"column:id"`
	UserID    uint32         `gorm:"column:user_id"`
	Mid       uint8          `gorm:"column:mid"`
	Type      uint8          `gorm:"column:type"`
	Rid       uint32         `gorm:"column:rid"`
	Sid       uint8          `gorm:"column:sid"`
	Nid       uint16         `gorm:"column:nid"`
	Points    uint16         `gorm:"column:points"`
	Position  uint32         `gorm:"column:position"`
	Duration  uint32         `gorm:"column:duration"`
	Touch     uint64         `gorm:"column:touch"`
	CreatedAt sql.NullString `gorm:"column:created_at"`
}

// TableName pins the v11 table name (not strictly required here because List
// and DeleteBatch target the table explicitly, but it keeps the model
// self-describing).
func (recordRow) TableName() string { return "user_record" }

// List implements Store: it filters the whole user_record table (cross-user),
// counts the matching rows, pages them id DESC, then applies the batch
// user_name / title enrichment. The enrichment uses at most one query per
// distinct mid on the page plus one user query, never a per-row query.
func (g *GormStore) List(ctx context.Context, f Filter) (ListResult, error) {
	q := g.db.WithContext(ctx).Table("user_record")
	if f.Mid != nil {
		q = q.Where("mid = ?", *f.Mid)
	}
	if f.Type != nil {
		q = q.Where("type = ?", *f.Type)
	}
	if f.UserID != nil {
		q = q.Where("user_id = ?", *f.UserID)
	}
	if f.From != "" {
		q = q.Where("created_at >= ?", f.From)
	}
	if f.To != "" {
		q = q.Where("created_at <= ?", f.To)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return ListResult{}, err
	}

	page, perPage := f.Page, f.PerPage
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}

	var rows []recordRow
	if err := q.Order("id DESC").
		Limit(perPage).
		Offset((page - 1) * perPage).
		Scan(&rows).Error; err != nil {
		return ListResult{}, err
	}

	userNames := g.resolveUserNames(ctx, rows)
	titles := g.resolveTitles(ctx, rows)

	items := make([]Item, 0, len(rows))
	for i := range rows {
		items = append(items, rows[i].toItem(userNames, titles))
	}
	return ListResult{Items: items, Total: total}, nil
}

// DeleteBatch implements Store: a physical DELETE ... WHERE id IN ? returning
// the number of rows actually removed (absent ids are skipped, v11 whereIn).
func (g *GormStore) DeleteBatch(ctx context.Context, ids []int64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	res := g.db.WithContext(ctx).Exec("DELETE FROM user_record WHERE id IN ?", ids)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// resolveUserNames returns user_id → 展示昵称 for the page's distinct positive
// user ids (v11 resolveUserNames: nick_name when non-empty, else name).
func (g *GormStore) resolveUserNames(ctx context.Context, rows []recordRow) map[uint32]string {
	seen := make(map[uint32]bool)
	for i := range rows {
		if rows[i].UserID > 0 {
			seen[rows[i].UserID] = true
		}
	}
	if len(seen) == 0 {
		return map[uint32]string{}
	}
	ids := make([]uint32, 0, len(seen))
	for id := range seen {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	var userRows []struct {
		ID       uint32 `gorm:"column:id"`
		Name     string `gorm:"column:name"`
		NickName string `gorm:"column:nick_name"`
	}
	if err := g.db.WithContext(ctx).Table("user").
		Select("id", "name", "nick_name").
		Where("id IN ?", ids).
		Scan(&userRows).Error; err != nil {
		return map[uint32]string{}
	}
	names := make(map[uint32]string, len(userRows))
	for _, r := range userRows {
		if r.NickName != "" {
			names[r.ID] = r.NickName
		} else {
			names[r.ID] = r.Name
		}
	}
	return names
}

// resolveTitles returns "{mid}:{rid}" → title for the page, grouping rids by
// mid so the number of content queries is bounded by the (finite) set of
// content mids, not the page size (v11 resolveTitles).
func (g *GormStore) resolveTitles(ctx context.Context, rows []recordRow) map[string]string {
	ridsByMid := make(map[uint8]map[uint32]bool)
	for i := range rows {
		if _, ok := midContentTables[rows[i].Mid]; !ok || rows[i].Rid <= 0 {
			continue
		}
		if ridsByMid[rows[i].Mid] == nil {
			ridsByMid[rows[i].Mid] = make(map[uint32]bool)
		}
		ridsByMid[rows[i].Mid][rows[i].Rid] = true
	}

	titles := make(map[string]string)
	for mid, ridSet := range ridsByMid {
		table := midContentTables[mid]
		rids := make([]uint32, 0, len(ridSet))
		for rid := range ridSet {
			rids = append(rids, rid)
		}
		sort.Slice(rids, func(i, j int) bool { return rids[i] < rids[j] })

		var contentRows []struct {
			ID   uint32 `gorm:"column:id"`
			Name string `gorm:"column:name"`
		}
		if err := g.db.WithContext(ctx).Table(table).
			Select("id", "name").
			Where("id IN ?", rids).
			Scan(&contentRows).Error; err != nil {
			continue
		}
		for _, r := range contentRows {
			titles[fmt.Sprintf("%d:%d", mid, r.ID)] = r.Name
		}
	}
	return titles
}

// toItem assembles one Item, filling user_name/title from the resolved maps
// (absent → empty string, matching v11's default).
func (r recordRow) toItem(userNames map[uint32]string, titles map[string]string) Item {
	var createdAt *string
	if r.CreatedAt.Valid {
		s := r.CreatedAt.String
		createdAt = &s
	}
	return Item{
		ID:        r.ID,
		UserID:    r.UserID,
		UserName:  userNames[r.UserID],
		Mid:       r.Mid,
		Type:      r.Type,
		Rid:       r.Rid,
		Title:     titles[fmt.Sprintf("%d:%d", r.Mid, r.Rid)],
		Sid:       r.Sid,
		Nid:       r.Nid,
		Points:    r.Points,
		Position:  r.Position,
		Duration:  r.Duration,
		Touch:     r.Touch,
		CreatedAt: createdAt,
	}
}
