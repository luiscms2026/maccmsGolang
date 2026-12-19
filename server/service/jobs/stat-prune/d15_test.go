package statprune

import "testing"

// TestD15 is the domain-15 entry for this slice: the `stat:prune` command
// processor (v11 app/common/command/StatPrune.php +
// app/common/service/analytics/StatPruneService.php). It groups the command
// acceptance under a stable sub-test name so `go test -run '^TestD15$'` selects
// real cases instead of silently matching zero tests.
//
// stat:prune is a cron command, not an HTTP endpoint, so it has no V row in
// trace.tsv and no G row in cases.tsv; its acceptance is the command's own
// semantics (15-ops.md 第 D 节异步清单 + StatPrune/StatPruneService 类文档):
//
//   - 保留期下限不可为 0（取舍 7）：--days=0 与负数、超上界同属非法输入，拒绝
//     且不删除任何行（fail-closed）；
//   - 正例：按各自时间列清理早于阈值的三张明细表（stat_session 按 ended_at，
//     stat_pv/stat_event 按 created_at），保留期内及边界行不动；
//   - 反例/故障：store 删除失败必须返回错误（fail-closed，不伪报成功）；缓存
//     域 bump 失败同样可见失败；未接线 store 返回 ErrStoreNotWired；
//   - 三次 DELETE 独立执行、不在同一事务（v11：三表无引用完整性，一张失败不回滚
//     另两张）。
//
// 未接线项（属整合人串行装配，非本切片责任）：schedule 注册项 `stat_prune`
// （→ stat:prune 命令）与 scheduleCommandRunner 的 dispatch case；生产 analytics
// 缓存域 bump 适配器（ops CacheKey）与 CLI --days 解析/退出码映射。
func TestD15(t *testing.T) {
	t.Run("stat_prune", func(t *testing.T) {
		t.Run("days_zero_rejected_not_skip", TestPruneBoundaryRejectsInvalidDays)
		t.Run("prune_deletes_older_keeps_newer_per_table", TestPruneDeletesOnlyRowsOlderThanThreshold)
		t.Run("run_uses_default_days_when_nil", TestRunUsesDefaultDaysWhenNil)
		t.Run("run_explicit_days_override_default", TestRunExplicitDaysOverrideDefault)
		t.Run("run_invalid_days_fails_closed", TestRunExplicitInvalidDaysFailsClosed)
		t.Run("store_error_fails_closed", TestPrunePropagatesStoreErrors)
		t.Run("store_not_wired_fails_closed", TestPruneStoreNotWiredFailsClosed)
		t.Run("bump_after_deletes", TestPruneBumpsCacheAfterDeletes)
		t.Run("bump_error_fails_closed", TestPruneBumpErrorFailsClosed)
		t.Run("no_bump_is_noop", TestPruneNoBumpIsNoop)
		t.Run("invalid_days_does_not_bump", TestPruneInvalidDaysDoesNotBump)
		t.Run("max_days_boundary_inclusive", TestPruneMaxDaysBoundary)
		t.Run("gorm_delete_real_sql_per_table", TestGormStoreDeletesOlderThanThreshold)
		t.Run("gorm_end_to_end", TestGormPruneEndToEnd)
	})
}
