package statrollupday

import "testing"

// TestD15 is the domain-15 entry for this slice: the `stat:rollup-day` command
// processor (v11 app/common/command/StatRollupDay.php +
// app/common/service/analytics/StatRollupService.php::rollupDay). It groups the
// command acceptance under a stable sub-test name so `go test -run '^TestD15$'`
// selects real cases instead of silently matching zero tests.
//
// stat:rollup-day is a cron command, not an HTTP endpoint, so it has no V row in
// trace.tsv and no G row in cases.tsv (raw/commands.tsv:55 is the only
// reference); its acceptance is the command's own semantics (15-ops.md 第 D 节
// 异步清单 + StatRollupDay / StatRollupService 类文档):
//
//   - 正例：--at 省略时算「昨天」、--at=Y-m-d 显式指定时算该日；五个口径正确
//     （pv/session/uv(visitor_id 去重，空串不计入，issue #1950)/bounce/event_counts），
//     写入 stat_day 后再次重放同一 bucket 仅一行（DELETE+INSERT 幂等）；
//   - 反例：--at 格式非法 → ErrInvalidAt（fail-closed，不静默改写日期）；store
//     读写失败 → 返回错误（不伪报成功）；未接线 store → ErrStoreNotWired；缓存域
//     bump 失败 → 可见失败；
//   - #1950 敏感性锚点：同一 ip+device 的两个不同 non-empty visitor_id → uv=2
//     （旧口径 (ip_truncated, device_category) 会并成 1）；全部空 visitor_id → uv=0；
//   - GORM 层：对真实 SQL（SQLite 双）验证四段聚合、DELETE+INSERT 事务、以及会话
//     聚合 SQL 无无别名派生表（MySQL 8.4 ERROR 1248 兼容）。
//
// 未接线项（属整合人串行装配，非本切片责任）：schedule 注册项 `stat_rollup_day`
// （→ stat:rollup-day 命令）与 scheduleCommandRunner 的 dispatch case；生产
// analytics 缓存域 bump 适配器（ops CacheKey）；CLI --at 解析/退出码映射；
// stat_day 表 DDL（schema 任务 F01231）与 stat_session/stat_pv/stat_event 表 DDL
// （schema 任务 F01233/F01238/F01240，其中 stat_session 需带 `visitor_id` 列）。
func TestD15(t *testing.T) {
	t.Run("stat_rollup_day", func(t *testing.T) {
		t.Run("default_yesterday_when_at_omitted", TestRollupDayDefaultsToYesterday)
		t.Run("explicit_at_computes_that_bucket", TestRollupDayExplicitAt)
		t.Run("five_metrics_computed_correctly", TestRollupDayComputesFiveMetrics)
		t.Run("uv_issue1950_distinct_visitor", func(t *testing.T) { TestRollupDayUvIssue1950(t) })
		t.Run("bounce_counts_sessions_with_at_most_one_pv", TestRollupDayBounceSemantics)
		t.Run("rerun_same_bucket_is_idempotent", TestRollupDayRerunIsIdempotent)
		t.Run("invalid_at_fails_closed", TestRollupDayInvalidAtFailsClosed)
		t.Run("store_not_wired_fails_closed", TestRollupDayStoreNotWiredFailsClosed)
		t.Run("store_error_fails_closed", TestRollupDayPropagatesStoreErrors)
		t.Run("bump_after_write", TestRollupDayBumpsCacheAfterWrite)
		t.Run("bump_error_fails_closed", TestRollupDayBumpErrorFailsClosed)
		t.Run("no_bump_is_noop", TestRollupDayNoBumpIsNoop)
		t.Run("invalid_at_does_not_bump", TestRollupDayInvalidAtDoesNotBump)
		t.Run("gorm_compute_metrics_real_sql", TestGormStoreComputeMetrics)
		t.Run("gorm_compute_metrics_issue1950", TestGormStoreComputeMetricsIssue1950)
		t.Run("gorm_session_agg_sql_mysql_compatible", TestGormStoreSessionAggregationSQLShape)
		t.Run("gorm_upsert_day_delete_insert", TestGormStoreUpsertDayDeleteInsert)
		t.Run("gorm_upsert_day_transaction_rollback", TestGormStoreTransactionRollback)
		t.Run("gorm_end_to_end", TestGormRollupDayEndToEnd)
	})
}
