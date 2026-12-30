// This file holds the GORM persistence adapter for the D18 积分台账后台
// read/delete admin slice: it implements Store against the v11 `points_log`
// table, so the integrator wires New(NewGormStore(db), authorizer) once the
// D18 table migration has been registered (the ensure_tables / gorm_biz
// registration is the integrator's wiring-phase job and is deliberately
// outside this package's writable scope).
//
// ListLedger pushes the whole filter (user_id / biz_type / commission_level /
// date range) down to SQL — the admin ledger spans every user, so it must not
// page through all rows in memory. The commission_level filter reproduces v11
// InviteCommissionService::whereCommissionLevel: it matches
// biz_type = invite_commission and either a migrated v10 row (biz_id LIKE
// 'v10:plog:%' AND type = 3+level) or a native v11 row (biz_id NOT LIKE
// 'v10:plog:%' AND remarks LIKE 'N级分销佣金：%'). DeleteLedger deletes
// points_log rows ONLY and never touches the `user` table — the v11 invariant
// 「流水删除只删行不改余额」.
package ledgeradmin

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"gorm.io/gorm"
)

// ledgerRow is the read-only scan shape for one points_log row. CreatedAt is
// scanned into a string and normalized at the boundary (see normalizeCreatedAt)
// because the production parseTime=true MySQL dialector returns a DATETIME
// column as RFC3339/RFC3339Nano text when database/sql converts the driver's
// time.Time into a string column. Type is the raw `type` column (plog_type;
// v11 default 1, migrated v10 commission rows keep 4/5/6).
type ledgerRow struct {
	ID           int64  `gorm:"column:id"`
	UserID       int64  `gorm:"column:user_id"`
	Delta        int64  `gorm:"column:points"`
	BalanceAfter int64  `gorm:"column:balance_after"`
	BizType      string `gorm:"column:biz_type"`
	BizID        string `gorm:"column:biz_id"`
	Remark       string `gorm:"column:remarks"`
	Type         int    `gorm:"column:type"`
	CreatedAt    string `gorm:"column:created_at"`
}

// TableName pins the v11 table name (GORM's convention would otherwise derive
// "ledger_rows").
func (ledgerRow) TableName() string { return "points_log" }

func (r ledgerRow) item() AdminLedgerItem {
	return AdminLedgerItem{
		ID:              r.ID,
		UserID:          r.UserID,
		Delta:           r.Delta,
		BalanceAfter:    r.BalanceAfter,
		BizType:         r.BizType,
		BizID:           r.BizID,
		Remark:          r.Remark,
		CommissionLevel: commissionLevelOf(r.BizType, r.BizID, r.Remark, r.Type),
		CreatedAt:       normalizeCreatedAt(r.CreatedAt),
	}
}

// normalizeCreatedAt converts one scanned points_log.created_at value to the
// v11 `date('Y-m-d H:i:s')` literal the AdminLedgerItem.CreatedAt field
// documents. The SQLite / parseTime=false read returns that literal already;
// the production parseTime=true MySQL dialector scans a DATETIME column into a
// string as RFC3339/RFC3339Nano text (carrying the DSN loc), which is rendered
// back in its own location so the original wall-clock round-trips losslessly.
// A blank or otherwise unparseable value is returned unchanged.
func normalizeCreatedAt(s string) string {
	if s == "" {
		return s
	}
	if _, err := time.Parse(createdLayout, s); err == nil {
		return s
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format(createdLayout)
		}
	}
	return s
}

// createdLayout is the points_log.created_at format (PHP date('Y-m-d H:i:s')).
const createdLayout = "2006-01-02 15:04:05"

// GormStore is the GORM-backed Store. It is safe for concurrent use (each
// method opens its own query on the shared *gorm.DB).
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore over db. The points_log table must exist
// (the D18 migration), otherwise the methods surface the driver error.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

// compile-time assertion that GormStore implements Store.
var _ Store = (*GormStore)(nil)

// ListLedger implements Store: the points_log rows matching f, ordered id desc
func CommissionLevel(query *gorm.DB, level int) *gorm.DB {
	return query.Where("biz_type = ?", ledger.BizInviteCommission).
		Where("(biz_id LIKE ? AND type = ?) OR (biz_id NOT LIKE ? AND remarks LIKE ?)",
			v10PlogBizIDPrefix+"%", 3+level, v10PlogBizIDPrefix+"%", remarkLevelPrefix(level)+"%")
}

// and paginated, plus the total matching count.
func (s *GormStore) ListLedger(ctx context.Context, f Filter) ([]AdminLedgerItem, int64, error) {
	base := s.db.WithContext(ctx).Table("points_log")

	if f.UserID != nil {
		base = base.Where("user_id = ?", *f.UserID)
	}
	if f.BizType != "" {
		base = base.Where("biz_type = ?", f.BizType)
	}
	if f.CommissionLevel != nil {
		base = CommissionLevel(base, *f.CommissionLevel)
	}
	if f.StartDate != "" {
		base = base.Where("created_at >= ?", f.StartDate+" 00:00:00").
			Where("created_at <= ?", f.EndDate+" 23:59:59")
	}

	var total int64
	if err := base.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var rows []ledgerRow
	if err := base.
		Select("id", "user_id", "points", "balance_after", "biz_type", "biz_id", "remarks", "type", "created_at").
		Order("id DESC").
		Offset((f.Page - 1) * f.PerPage).
		Limit(f.PerPage).
		Find(&rows).Error; err != nil {
		return nil, 0, err
	}

	items := make([]AdminLedgerItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, r.item())
	}
	return items, total, nil
}

// DeleteLedger implements Store: delete the given ids (nil = every row, in
// bounded batches), returning the actual deleted count. It touches points_log
// only — the `user` table (points / points_froze) is never read or written, so
// a ledger delete can never change a member's balance.
func (s *GormStore) DeleteLedger(ctx context.Context, ids []int64) (int64, error) {
	if ids == nil {
		return s.deleteAll(ctx)
	}
	if len(ids) == 0 {
		return 0, nil
	}
	res := s.db.WithContext(ctx).Where("id IN ?", ids).Delete(&ledgerRow{})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// deleteAll removes every points_log row in bounded id-range batches (v11
// BatchDeleteTarget::ALL_CHUNK = 5000). It uses a SELECT of the batch's upper
// id bound followed by a bounded DELETE so it works on both MySQL and SQLite
// (SQLite has no DELETE ... LIMIT, and a single huge `id IN (...)` would exceed
// SQLite's variable limit). Each batch deletes exactly allChunk rows until the
// remainder (< allChunk) is removed in one final batch.
func (s *GormStore) deleteAll(ctx context.Context) (int64, error) {
	var deleted int64
	var cursor int64
	for {
		var maxID int64
		err := s.db.WithContext(ctx).Raw(
			"SELECT id FROM points_log WHERE id > ? ORDER BY id LIMIT 1 OFFSET ?",
			cursor, allChunk-1,
		).Row().Scan(&maxID)
		if errors.Is(err, sql.ErrNoRows) {
			// Fewer than allChunk rows remain above cursor: delete them all in
			// one final batch and stop.
			res := s.db.WithContext(ctx).Exec("DELETE FROM points_log WHERE id > ?", cursor)
			if res.Error != nil {
				return deleted, res.Error
			}
			return deleted + res.RowsAffected, nil
		}
		if err != nil {
			return deleted, err
		}
		res := s.db.WithContext(ctx).Exec("DELETE FROM points_log WHERE id > ? AND id <= ?", cursor, maxID)
		if res.Error != nil {
			return deleted, res.Error
		}
		deleted += res.RowsAffected
		cursor = maxID
	}
}
