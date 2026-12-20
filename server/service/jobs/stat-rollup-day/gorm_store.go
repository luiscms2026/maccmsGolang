// Package statrollupday 的 GORM 持久化适配器：把 Store 接口接到 v11
// `stat_session` / `stat_pv` / `stat_event` / `stat_day` 四张表上。前三个表由
// ops 域（15）的版本化迁移显式建出，绝不经 AutoMigrate；本适配器只读前三个表、
// 对 stat_day 执行「同一事务内 DELETE 旧行再 INSERT 新行」的幂等写入。
//
// 时间窗与阈值都用 v11 固定宽度文本 `Y-m-d H:i:s` 传递（与 retention / statprune
// 适配器同一口径），因此与 MySQL 真实 DATETIME 列比较、或与 SQLite 回归双的 TEXT
// 列按字典序比较，结果一致。
//
// MySQL 8.4 兼容性：会话聚合用单表扫描 `COUNT(DISTINCT NULLIF(visitor_id, ”))`
// 表达 UV，不使用派生表。MySQL 8.4 要求每个派生表必须有别名（ERROR 1248
// Every derived table must have its own alias），SQLite 却允许省略别名；早期版本
// 曾用 `SELECT COUNT(*) FROM (SELECT ... GROUP BY ...)` 的无别名派生表写法，SQLite
// 全绿但真实 MySQL 会直接报错。TestGormStoreSessionAggregationSQLShape 将该口径
// 锁定，防止回退到无别名派生表。
package statrollupday

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// sessionAggSelect is the SQL aggregation expression for session_count and
// uv_count (issue #1950: an empty visitor_id is not a visitor). It is a single
// scan over stat_session — deliberately not a derived table, so it stays valid
// on MySQL 8.4 (which requires every derived table to carry an alias).
const sessionAggSelect = "COUNT(*) AS session_count, COUNT(DISTINCT NULLIF(visitor_id, '')) AS uv_count"

// GormStore adapts Store to a *gorm.DB over the v11 stat_session / stat_pv /
// stat_event / stat_day tables using the query builder (the tables are created
// by the ops domain's migrations, not here). A nil db is fail-closed: every
// method returns an error rather than panicking.
type GormStore struct {
	db  *gorm.DB
	now func() time.Time
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db, now: time.Now}
}

// Compile-time proof that GormStore satisfies the Store interface.
var _ Store = (*GormStore)(nil)

// sessionAggRow is the raw scan shape for the session_count/uv_count
// aggregation.
type sessionAggRow struct {
	SessionCount int64 `gorm:"column:session_count"`
	UVCount      int64 `gorm:"column:uv_count"`
}

// eventAggRow is the raw scan shape for the stat_event GROUP BY aggregation.
type eventAggRow struct {
	EventName string `gorm:"column:event_name"`
	Cnt       int64  `gorm:"column:cnt"`
}

// ComputeMetrics implements Store: it reproduces v11 StatRollupService::
// computeMetrics with four SQL aggregations over the raw detail tables:
//
//   - pv_count: COUNT(*) of stat_pv rows with created_at in [from, to);
//   - session_count / uv_count: COUNT(*) and COUNT(DISTINCT NULLIF(visitor_id,
//     ”)) of stat_session rows with started_at in [from, to) (issue #1950);
//   - bounce_session_count: sessions in the window whose session_id has at most
//     one stat_pv row across ALL time (v11's correlated subquery);
//   - event_counts: stat_event rows in the window grouped by event_name.
func (s *GormStore) ComputeMetrics(ctx context.Context, from, to string) (Metrics, error) {
	if s.db == nil {
		return Metrics{}, fmt.Errorf("%w: nil database (not wired)", ErrStoreNotWired)
	}

	out := Metrics{EventCounts: make(map[string]int)}

	var pv int64
	if err := s.db.WithContext(ctx).
		Table("stat_pv").
		Where("created_at >= ? AND created_at < ?", from, to).
		Count(&pv).Error; err != nil {
		return Metrics{}, fmt.Errorf("statrollupday: count stat_pv: %w", err)
	}
	out.PVCount = int(pv)

	var agg sessionAggRow
	if err := s.db.WithContext(ctx).
		Table("stat_session").
		Select(sessionAggSelect).
		Where("started_at >= ? AND started_at < ?", from, to).
		Scan(&agg).Error; err != nil {
		return Metrics{}, fmt.Errorf("statrollupday: aggregate stat_session: %w", err)
	}
	out.SessionCount = int(agg.SessionCount)
	out.UVCount = int(agg.UVCount)

	var bounce int64
	if err := s.db.WithContext(ctx).
		Table("stat_session AS s").
		Where("s.started_at >= ? AND s.started_at < ?", from, to).
		Where("(SELECT COUNT(*) FROM stat_pv p WHERE p.session_id = s.session_id) <= 1").
		Count(&bounce).Error; err != nil {
		return Metrics{}, fmt.Errorf("statrollupday: count bounce sessions: %w", err)
	}
	out.BounceSessionCount = int(bounce)

	var eventRows []eventAggRow
	if err := s.db.WithContext(ctx).
		Table("stat_event").
		Select("event_name, COUNT(*) AS cnt").
		Where("created_at >= ? AND created_at < ?", from, to).
		Group("event_name").
		Scan(&eventRows).Error; err != nil {
		return Metrics{}, fmt.Errorf("statrollupday: aggregate stat_event: %w", err)
	}
	for _, r := range eventRows {
		out.EventCounts[r.EventName] = int(r.Cnt)
	}

	return out, nil
}

// UpsertDay implements Store: within one transaction DELETE the existing
// stat_day row for bucket_date, then INSERT the freshly computed row. The
// computed_at/created_at/updated_at columns are stamped with the store's own
// clock; event_counts is stored as a JSON object (an empty window yields "{}",
// a name→count map otherwise).
func (s *GormStore) UpsertDay(ctx context.Context, bucketDate string, m Metrics) error {
	if s.db == nil {
		return fmt.Errorf("%w: nil database (not wired)", ErrStoreNotWired)
	}

	eventJSON, err := json.Marshal(m.EventCounts)
	if err != nil {
		return fmt.Errorf("statrollupday: marshal event_counts: %w", err)
	}
	now := s.now().Format(DateTimeLayout)

	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("DELETE FROM stat_day WHERE bucket_date = ?", bucketDate).Error; err != nil {
			return fmt.Errorf("statrollupday: delete stat_day %s: %w", bucketDate, err)
		}
		if err := tx.Exec(
			"INSERT INTO stat_day (bucket_date, pv_count, uv_count, session_count, bounce_session_count, event_counts, computed_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
			bucketDate, m.PVCount, m.UVCount, m.SessionCount, m.BounceSessionCount, string(eventJSON), now, now, now,
		).Error; err != nil {
			return fmt.Errorf("statrollupday: insert stat_day %s: %w", bucketDate, err)
		}
		return nil
	})
}
