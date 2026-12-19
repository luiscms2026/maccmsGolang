// Package accesslogprune implements the domain-15 `access-log:prune` command
// (v11 app/common/command/AccessLogPrune.php + the service it delegates to,
// app/common/service/AccessLogPruneService.php).
//
// The command physically deletes `access_log` rows whose `created_at` is
// strictly older than a retention window (`now - days*86400s`). Unlike the
// audit:prune command (which appends an admin_audit self-record), the
// access-log:prune has no self-record: access_log is a sampled, append-only
// PV-level log and the cleanup action itself is not audited — its only side
// effect is the single DELETE.
//
// Retention semantics (取舍 8): the lower bound is 1 day, NOT 0. `--days=0`
// is an ILLEGAL input rejected exactly like a negative or over-large value —
// a 0-day retention would move the cutoff to "now" and `DELETE WHERE created_at
// < now` would wipe nearly the whole table. The inclusive valid range is
// [MinDays, MaxDays]; a value outside it returns ErrInvalidDays, which the
// command layer maps to a non-zero exit code (exit 1) — a visible failure,
// never a silent no-op and never a fake success. (A negative days would move
// the cutoff into the future and delete the whole table.)
//
// The boundary comparison is strict `<`, not `<=`: a row whose created_at
// equals the threshold second survives — it is not "超过保留天数" (the v11
// AccessLogPruneBoundaryTest.php pins exactly this). The cutoff is computed at
// second precision — v11 `date('Y-m-d H:i:s', (int) now() - days*86400)`
// truncates now() to the second before subtracting — so the GORM adapter's
// string comparison and the in-memory store agree on the truncation.
//
// The package is self-contained: persistence is expressed through the Store
// interface (service.go). GormStore adapts it to the real `access_log` table
// with raw SQL (the table is created by the D15 migration, not here);
// MemoryStore backs tests with synthetic values only. The Pruner holds no
// database handle and only reasons about the days validation and the strict
// `<` cutoff.
//
// Out of scope for this slice (left to the integrator's serial wiring in the
// 16-jobs domain): the ScheduleRegistry entry (key access_log_prune, command
// access-log:prune, daily at 06:00), and the schedule Runner dispatch that maps
// the command name to Command.Run.
package accesslogprune

import (
	"errors"
	"fmt"
)

// Retention bounds for --days (v11 AccessLogPruneService::DEFAULT_DAYS /
// MIN_DAYS / MAX_DAYS). 0 is deliberately NOT a "skip" sentinel here, unlike
// notify:prune / open-app-log:prune: access_log is a sampled PV-level log whose
// retention floor may not be 0 (取舍 8).
const (
	// DefaultDays is the effective retention when the --days option is omitted
	// (v11 AccessLogPruneService::DEFAULT_DAYS).
	DefaultDays = 30
	// MinDays is the inclusive lower bound for an explicit --days (v11
	// AccessLogPruneService::MIN_DAYS). Any value below it, including 0, is
	// invalid.
	MinDays = 1
	// MaxDays is the inclusive upper bound for an explicit --days (v11
	// AccessLogPruneService::MAX_DAYS).
	MaxDays = 3650
)

// DateTimeLayout mirrors v11 date('Y-m-d H:i:s') and the ops/accesslog
// package's access_log.created_at layout: a fixed-width string so lexicographic
// comparison equals chronological order.
const DateTimeLayout = "2006-01-02 15:04:05"

var (
	// ErrInvalidDays is returned when --days is outside [MinDays, MaxDays]
	// (including 0, negative and over-large values). The command layer maps a
	// non-nil error to a non-zero exit code, so an invalid --days (including 0)
	// is a visible failure rather than a silent no-op or a destructive
	// full-table sweep.
	ErrInvalidDays = fmt.Errorf("accesslogprune: --days 必须是 %d-%d 之间的整数（取舍 8：访问日志保留期下限不可为 0）", MinDays, MaxDays)
	// ErrDaysNotInteger is returned when the --days option cannot be parsed as
	// an integer (v11 AccessLogPrune::execute filter_var === false branch).
	ErrDaysNotInteger = errors.New("accesslogprune: --days 必须是整数")
	// errMissingDependency marks a mis-wired command (nil store / nil pruner):
	// it fails closed instead of panicking or reporting a fake success.
	errMissingDependency = errors.New("accesslogprune: missing dependency")
)

// Result summarizes one prune pass.
type Result struct {
	// Deleted is the number of access_log rows physically removed whose
	// created_at was strictly older than the cutoff.
	Deleted int64
}
