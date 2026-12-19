// Package statprune 的 GORM 持久化适配器：把 Store 接口接到 v11
// `stat_session` / `stat_pv` / `stat_event` 三张埋点明细表上。表由 ops 域（15）
// 的版本化迁移显式建出，绝不经 AutoMigrate；本适配器只对它们执行 DELETE。
//
// DELETE 阈值用 v11 固定宽度文本 `Y-m-d H:i:s` 传递（与 retention / metricprune
// 适配器同一口径），因此与 MySQL 真实 DATETIME 列比较、或与 SQLite 回归双的
// TEXT 列按字典序比较，结果一致；DELETE 不扫描时间列回读，不存在 parseTime=true
// 驱动把 DATETIME 重渲染成 RFC3339 的差异。
//
// 三张表各自按自己的时间列清理（stat_session 按 ended_at，stat_pv / stat_event
// 按 created_at），三次 DELETE 独立执行、不在同一事务内——与 v11
// StatPruneService::prune 完全一致：三表之间没有外键/引用完整性要求，一张表失败
// 不回滚另外两张已提交的清理结果。
package statprune

import (
	"context"
	"time"

	"gorm.io/gorm"
)

// GormStore adapts Store to a *gorm.DB over the v11 stat_session / stat_pv /
// stat_event tables using raw SQL (the tables are created by the ops domain's
// migrations, not here). Each prune is one independent DELETE ... WHERE <column>
// < ? statement; the affected-row count is returned so the caller can report
// the real number deleted and fail closed on a store error.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

// Compile-time proof that GormStore satisfies the Store interface.
var _ Store = (*GormStore)(nil)

// DeleteSessionsOlderThan implements Store: deletes stat_session rows whose
// ended_at is strictly before `before`, mirroring
// `Db::name('stat_session')->where('ended_at', '<', $threshold)->delete()`.
func (s *GormStore) DeleteSessionsOlderThan(ctx context.Context, before time.Time) (int64, error) {
	return s.delete(ctx, "stat_session", "ended_at", before)
}

// DeletePvsOlderThan implements Store: deletes stat_pv rows whose created_at is
// strictly before `before`.
func (s *GormStore) DeletePvsOlderThan(ctx context.Context, before time.Time) (int64, error) {
	return s.delete(ctx, "stat_pv", "created_at", before)
}

// DeleteEventsOlderThan implements Store: deletes stat_event rows whose
// created_at is strictly before `before`.
func (s *GormStore) DeleteEventsOlderThan(ctx context.Context, before time.Time) (int64, error) {
	return s.delete(ctx, "stat_event", "created_at", before)
}

// delete runs the shared DELETE statement. table and column are compile-time
// literals from within this package (never user input), and `before` is bound
// as a parameter, so the statement is not injectable. A SQL error is returned
// as-is (never converted into a zero-count success), so the caller fails
// closed.
func (s *GormStore) delete(ctx context.Context, table, column string, before time.Time) (int64, error) {
	res := s.db.WithContext(ctx).Exec(
		"DELETE FROM "+table+" WHERE "+column+" < ?",
		before.Format(DateTimeLayout),
	)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}
