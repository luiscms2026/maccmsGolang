// Package alertprune implements the D15 `alert:prune` command body: physically
// remove `alert_event` rows older than a retention window, mirroring v11
// app/common/command/AlertPrune.php and app/common/service/alert/AlertPruneService.php
// (阶段 17C「监控与安全」, 取舍 8「保留期下限不可为 0」).
//
// Core facts reproduced from v11:
//
//   - Only `alert_event` is pruned. `alert_rule` (the rules themselves) is
//     configuration, not a rolling log/event table, so it is never touched by
//     this command (v11 AlertPruneService 类文档).
//   - The retention cutoff is `now - days*86400s` compared as
//     `created_at < threshold` (strictly less than). Rows at or inside the
//     window survive.
//   - DEFAULT_DAYS=180 when --days is omitted; MIN_DAYS=1; MAX_DAYS=3650.
//   - **取舍 8: the lower bound is 1, not 0.** `--days=0` is an illegal input,
//     NOT a "do not prune" sentinel. A 0 / negative / over-large days must
//     fail closed: it returns ErrInvalidDays, which the command layer maps to
//     a non-zero exit code, and deletes nothing. A negative days would
//     otherwise move the cutoff into the future and DELETE the whole table.
//
// The package is self-contained: persistence is expressed through the Store
// interface (see service.go) so the GORM adapter (gorm_store.go) plugs the real
// `alert_event` table. Tests run against an in-memory store and a temp-file
// SQLite schema with synthetic values only; no database, cache, network or real
// data is involved.
//
// Out of scope for this slice (left to the integrator's serial wiring in 16
// jobs / initialize/schedule_worker.go): resolving the default days (180) when
// --days is omitted, parsing the --days=N option into an int, the exit-code
// mapping (a non-nil error → non-zero exit; the v11 success output line
// `已清理告警事件（保留 %d 天）：alert_event=%d`), and the ScheduleRegistry entry
// (`alert:prune` is NOT yet registered — unlike notify:prune it has no entry in
// jobs/schedule/registry.go at this baseline).
package alertprune

import (
	"errors"
	"time"
)

// DefaultDays is the retention days used when --days is omitted (v11
// AlertPruneService::DEFAULT_DAYS).
const DefaultDays = 180

// MinDays is the inclusive lower bound for --days. Per 取舍 8 the lower bound
// is 1, not 0: days=0 is an illegal input, NOT a "do not prune" sentinel.
const MinDays = 1

// MaxDays is the inclusive upper bound for --days (v11
// AlertPruneService::MAX_DAYS), capping the cutoff so an over-large days can
// never overflow into a future threshold that would delete the whole table.
const MaxDays = 3650

// ErrInvalidDays is returned when days is outside [MinDays, MaxDays] (0,
// negative, or over-large). The command layer maps a non-nil error to a
// non-zero exit code, so an out-of-range days is a visible failure — never a
// silent no-op and never a destructive full-table sweep.
var ErrInvalidDays = errors.New("alertprune: invalid days")

// Event is the minimal `alert_event` row view the prune slice needs: the
// identity (id) and the retention timestamp (created_at). It mirrors the
// created_at column of the v11 `alert_event` table
// (database/migrations/20260921000302_create_alert_event_table.php); the other
// columns are irrelevant to pruning and are deliberately not modelled here.
type Event struct {
	ID int64 // alert_event.id
	// CreatedAt is alert_event.created_at, the retention timestamp compared
	// against the cutoff.
	CreatedAt time.Time
}

// Result summarizes one prune pass.
type Result struct {
	// Deleted is the number of alert_event rows physically removed whose
	// created_at was strictly older than the cutoff (v11 result key
	// `alert_event`).
	Deleted int64
}
