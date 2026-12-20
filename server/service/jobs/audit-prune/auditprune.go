// Package auditprune implements the domain-15 `audit:prune` command
// (v11 app/common/command/AuditPrune.php + the service it delegates to,
// app/common/service/audit/AdminAuditPruneService.php).
//
// The command physically deletes `admin_audit` rows whose created_at is older
// than a retention window, then appends one `audit:prune` self-record to the
// same table so the cleanup action is itself audited (取舍 1). The
// self-record uses the fixed system identity (admin_id=0,
// admin_username="system") because the command runs from the CLI/scheduler with
// no HTTP request context to feed the AdminAuditRecorder middleware.
//
// Unlike the other xxx:prune commands (notify/open-app-log), the retention
// lower bound is 180 days, NOT 0: `--days=0` is an invalid input rejected
// exactly like a negative or over-large value (取舍 8 — the audit trail is the
// only evidence for after-the-fact accountability, so a too-short window would
// erase the very records needed to reconstruct who did what). The inclusive
// valid range is [MinDays, MaxDays]; a value outside it returns ErrInvalidDays,
// which the command layer maps to exit code 1 — a visible failure, never a
// silent no-op and never a destructive full-table sweep (a negative days would
// otherwise move the cutoff into the future and delete the whole table).
//
// The package is self-contained: persistence is expressed through the Store
// interface (service.go) so a later GORM adapter can plug the real admin_audit
// table without editing this package. Tests run against an in-memory store with
// synthetic values only; no database, cache, network or real data is involved.
//
// Out of scope for this slice (left to the integrator's serial wiring in the
// 16-jobs domain): the ScheduleRegistry entry (key audit_prune, command
// audit:prune, daily_at), the schedule Runner dispatch that maps the command
// name to Command.Run, and the GORM Store adapter over admin_audit.
package auditprune

import (
	"errors"
	"fmt"
)

// Retention bounds for --days (v11 AdminAuditPruneService::DEFAULT_DAYS /
// MIN_DAYS / MAX_DAYS). 0 is deliberately NOT a "skip" sentinel here, unlike
// the other prune commands: the audit retention floor is 180 days.
const (
	// DefaultDays is the effective retention when the --days option is omitted
	// (v11 DEFAULT_DAYS = 365).
	DefaultDays = 365
	// MinDays is the inclusive lower bound for an explicit --days (v11
	// MIN_DAYS = 180). Any value below it, including 0, is invalid.
	MinDays = 180
	// MaxDays is the inclusive upper bound for an explicit --days (v11
	// MAX_DAYS = 3650).
	MaxDays = 3650
)

// DateTimeLayout mirrors v11 date('Y-m-d H:i:s') and the ops/audit package's
// admin_audit.created_at layout: a fixed-width string so lexicographic
// comparison equals chronological order.
const DateTimeLayout = "2006-01-02 15:04:05"

var (
	// ErrInvalidDays is returned when --days is outside [MinDays, MaxDays]. The
	// command layer maps a non-nil error to a non-zero exit code, so an invalid
	// --days (including 0) is a visible failure rather than a silent no-op or a
	// destructive full-table sweep.
	ErrInvalidDays = errors.New("auditprune: invalid days")
	// ErrDaysNotInteger is returned when the --days option cannot be parsed as
	// an integer (v11 AuditPrune::execute filter_var === false branch).
	ErrDaysNotInteger = errors.New("auditprune: --days 必须是整数")
	// errMissingDependency marks a mis-wired command (nil store / nil pruner):
	// it fails closed instead of panicking or reporting a fake success.
	errMissingDependency = errors.New("auditprune: missing dependency")
)

// Result summarizes one prune pass.
type Result struct {
	// Deleted is the number of admin_audit rows physically removed whose
	// created_at was strictly older than the cutoff.
	Deleted int64
}

// PruneRecord is the admin_audit self-record appended after a successful prune
// (v11 AdminAuditPruneService::prune insert). It documents the cleanup action
// itself so the audit trail is complete. The fields left nil here
// (TargetMID/TargetRID/TargetID/ErrorCode) are always NULL in the self-record;
// the GORM adapter writes them as NULL.
type PruneRecord struct {
	AdminID        uint64 // 0 = system (no HTTP request context)
	AdminUsername  string // "system"
	Action         string // "audit:prune"
	TargetMID      *int64 // always nil for the self-record
	TargetRID      *int64 // always nil
	TargetResource string // "admin_audit"
	TargetID       *int64 // always nil
	RequestSummary string // JSON text {"days":…,"deleted":…}
	Success        int8   // 1
	ErrorCode      *string
	IPTruncated    string // ""
	UACategory     string // "unknown"
	CreatedAt      string // DateTimeLayout, the prune pass time (not the cutoff)
}

// summaryJSON renders the self-record's request_summary in the exact v11 shape
// json_encode(['days'=>…, 'deleted'=>…], JSON_UNESCAPED_UNICODE): a deterministic
// {"days":N,"deleted":M} (all-ASCII here, so unescaping is a no-op).
func summaryJSON(days int, deleted int64) string {
	return fmt.Sprintf(`{"days":%d,"deleted":%d}`, days, deleted)
}
