// Package t44 is the wave-6 cross-package integration slice for the read-only
// member/history module (08 播放记录合并保序与去重). It wires the pure
// history.Merge / history.Paginate view to a real *gorm.DB over the
// `user_record` table, exercising exactly the integrator wiring the wave-5
// slice left as 待联调: the v11 UserRecordService::listPlayMerged ordered
// fetch (type=TYPE_PLAY, created_at DESC, id DESC, MAX_ROWS+1 truncation) and
// the page-level episode_watched / group_ids rendering.
//
// No merge or de-duplication rule is re-modeled here: the invariants stay in
// service/member/history (Merge before pagination, newest episode wins, read
// side only). This package owns only the SQL mapping and the read-side
// assembly, so the pure view is proven against a real database handle rather
// than synthetic slices. The type filter reuses records.TypePlay so the
// write-side record classification and the read-side merge stay one source of
// truth.
package t44

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/history"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/records"
	"gorm.io/gorm"
)

// recordRow is the `user_record` projection the play-history read path touches
// (v11 migration 20260910000008_create_user_tables.php:102). Only the columns
// Merge consumes are modeled; points/touch and the remaining columns carry no
// information for this slice. created_at is stored as the 'Y-m-d H:i:s' string
// v11 passes through verbatim (the MySQL DATETIME column orders identically for
// the zero-padded fixed-width format).
type recordRow struct {
	ID        int64  `gorm:"column:id"`
	UserID    uint32 `gorm:"column:user_id"`
	Mid       uint8  `gorm:"column:mid"`
	Type      uint8  `gorm:"column:type"`
	Rid       uint32 `gorm:"column:rid"`
	Sid       uint8  `gorm:"column:sid"`
	Nid       uint16 `gorm:"column:nid"`
	Position  uint32 `gorm:"column:position"`
	Duration  uint32 `gorm:"column:duration"`
	CreatedAt string `gorm:"column:created_at"`
}

// TableName pins the projection to v11's user_record table name.
func (recordRow) TableName() string { return "user_record" }

// FetchPlayRows returns one member's play-history rows in exactly the order
// v11 UserRecordService::listPlayMerged selects them: type=TYPE_PLAY (4),
// optionally narrowed to a single mid (>0), ordered created_at DESC then
// id DESC, limited to limit rows. The returned history.Row slice is what
// history.Merge expects — already newest-first — so the pure view does not
// re-sort. mid is a *uint8 mirroring the unsigned tinyint column and the
// records.MID* constants.
func FetchPlayRows(db *gorm.DB, userID uint32, mid *uint8, limit int) ([]history.Row, error) {
	q := db.Table("user_record").
		Where("user_id = ? AND type = ?", userID, records.TypePlay)
	if mid != nil && *mid > 0 {
		q = q.Where("mid = ?", *mid)
	}

	var rows []recordRow
	err := q.Select("id, user_id, mid, type, rid, sid, nid, position, duration, created_at").
		Order("created_at DESC").
		Order("id DESC").
		Limit(limit).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}

	out := make([]history.Row, len(rows))
	for i, r := range rows {
		out[i] = history.Row{
			ID:        r.ID,
			Mid:       int(r.Mid),
			Type:      int(r.Type),
			Rid:       int(r.Rid),
			Sid:       int(r.Sid),
			Nid:       int(r.Nid),
			Position:  int(r.Position),
			Duration:  int(r.Duration),
			CreatedAt: r.CreatedAt,
		}
	}
	return out, nil
}

// ListPlayMerged mirrors v11 UserRecordService::listPlayMerged: fetch
// MAX_ROWS+1 ordered play rows, warn when the fetch exceeded MAX_ROWS and slice
// down to MAX_ROWS (older titles are omitted, never error), then Merge and
// Paginate by group. It returns the page plus whether the fetch was truncated.
// The read is the whole side effect — no writes, no network, no logging beyond
// history.WarnIfTruncated's operator warning.
func ListPlayMerged(db *gorm.DB, userID uint32, mid *uint8, page, perPage int) (history.Page, bool, error) {
	rows, err := FetchPlayRows(db, userID, mid, history.MaxRows+1)
	if err != nil {
		return history.Page{}, false, err
	}

	truncated := history.WarnIfTruncated(userID, len(rows))
	if len(rows) > history.MaxRows {
		rows = rows[:history.MaxRows]
	}

	return history.Paginate(history.Merge(rows), page, perPage), truncated, nil
}
