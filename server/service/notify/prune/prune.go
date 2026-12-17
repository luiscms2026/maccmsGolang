// Package prune implements the D12 保留期清理 slice: the notify:prune command
// body that physically removes `notify` rows older than a retention window and
// cascade-deletes the `notify_read` rows of the expired broadcasts, mirroring
// v11 NotifyPrune (app/common/command/NotifyPrune.php:59-69) and the 12-notify
// C6/G 契约 (G08: `notify:prune --days=1` 只删 created_at 超龄行并级联删对应广播
// 的 notify_read).
//
// Core facts reproduced from v11:
//
//   - A broadcast is one `notify` row with user_id=0; its per-member read marks
//     live in `notify_read(user_id, notify_id)`. A targeted notification
//     (user_id>0) carries its own notify.is_read and has no notify_read rows.
//   - The retention cutoff is `now - days*86400s` compared as `created_at <
//     threshold` (strictly less than). Rows at or inside the window survive.
//   - The command must FIRST SELECT the expired broadcast ids, THEN delete the
//     notify_read rows for exactly those ids, THEN delete the expired notify
//     rows. Deleting notify first would leave notify_read rows pointing at
//     removed broadcasts (orphans) that corrupt the unread count; selecting the
//     broadcast ids up front and deleting their read marks first keeps
//     notify_read consistent with notify at every step. (v11 deletes notify
//     before notify_read but still keyed on the pre-selected ids, so the end
//     state is identical; this slice applies the safer ordering the task
//     contract mandates.)
//   - --days=0 means "do not prune": the command skips with no delete.
//   - An out-of-range --days (negative, or > 3650) is a visible failure:
//     Prune returns ErrInvalidDays and the command layer maps a non-nil error
//     to a non-zero exit code (exit 1), never a silent no-op. A negative days
//     would otherwise move the cutoff into the future and DELETE the whole
//     table, so it must fail closed.
//
// The package is self-contained: persistence is expressed through the Store
// interface (see service.go) so a later GORM adapter can plug the real
// `notify`/`notify_read` tables without editing this package. Tests run against
// an in-memory store with synthetic values only; no database, cache, network or
// real data is involved.
//
// Out of scope for this slice (left to other slices / 16 jobs): resolving the
// effective days from config.notify.retain_days when --days is omitted (v11
// default 90), the CLI option parsing (--days=N) and the exit-code mapping (a
// non-nil Prune error → non-zero exit), the scheduler registration
// (`notify:prune` is already a ScheduleRegistry entry keyed notify_prune, wired
// daily at 04:20 — the command dispatch lives in the 16 jobs domain), and the
// whole-site unread-cache invalidation (broadcast pruning does not proactively
// invalidate the unread cache, the same known v11 limitation the admin slice
// documents).
package prune

import (
	"errors"
	"time"
)

// RetainDaysMin is the inclusive lower bound for an explicit --days. 0 means
// "do not prune" (skip with no delete).
const RetainDaysMin = 0

// RetainDaysMax is the inclusive upper bound for an explicit --days, mirroring
// v11 NotifyPrune's 0-3650 validation. 99999 is therefore out of range.
const RetainDaysMax = 3650

// ErrInvalidDays is returned when --days is outside [0, 3650] (negative or
// over-large). The command layer maps a non-nil error to a non-zero exit code,
// so an out-of-range days is a visible failure rather than a silent no-op or a
// destructive full-table sweep.
var ErrInvalidDays = errors.New("notify/prune: invalid days")

// Notify is the minimal `notify` row view the prune slice needs: the identity
// (id), the broadcast/targeted routing (user_id) and the retention timestamp
// (created_at). It mirrors the columns of the v11 migration
// (database/migrations/20260910000010_create_notify_tables.php).
type Notify struct {
	ID int64 // notify.id (biginteger identity)
	// UserID is notify.user_id: 0 marks a broadcast, >0 a targeted notification
	// owned by that member.
	UserID int64
	// CreatedAt is notify.created_at, the retention timestamp compared against
	// the cutoff.
	CreatedAt time.Time
}

// Read is one `notify_read` row: a member's read mark on a broadcast. Only the
// routing key is relevant to pruning (the row is deleted, not read).
type Read struct {
	UserID   int64 // notify_read.user_id
	NotifyID int64 // notify_read.notify_id (references notify.id)
}

// Result summarizes one prune pass.
type Result struct {
	// Deleted is the number of notify rows physically removed (broadcast and
	// targeted alike) whose created_at was older than the cutoff.
	Deleted int64
	// ReadDeleted is the number of notify_read rows cascade-deleted for the
	// expired broadcasts before the notify rows were removed.
	ReadDeleted int64
	// Skipped is true when days == 0: the pass did nothing.
	Skipped bool
}
