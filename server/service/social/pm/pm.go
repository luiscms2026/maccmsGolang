// Package pm implements the D11 social slice for private-message (私信)
// one-sided conversation deletion and its visibility rule. It mirrors v11
// PmService (app/common/service/social/PmService.php) exactly for the
// soft-delete and read paths:
//
//   - user_pm carries two independent soft-delete flags: deleted_by_from (the
//     sender hid their own copy) and deleted_by_to (the recipient hid their
//     copy). Deleting a conversation only affects the caller's side — the
//     peer's view is untouched (迁移
//     20260917000003_add_stage9e_social_columns.php).
//   - Members only ever see status=1 rows, and only the side they have not
//     deleted (issue #812, v10 pm_status=1). A blocked (status=0) row is
//     invisible to both participants.
//
// The package is self-contained and side-effect free. Persistence is expressed
// through the Repository interface (see service.go) so a later GORM adapter can
// plug the `user_pm` table without editing this package; tests run against a
// synthetic in-memory repository. No database, cache, network or real content
// is touched.
//
// Out of scope here and left to the integrator: send (mutual/stranger gates,
// content truncation, word filter, rate limit), block/unblock (user_block),
// pm settings, the SSE `pm.received` broadcast, the `pm.new` notification and
// the admin list/status/delete endpoints. Those layers wrap this slice in the
// HTTP adapter and map the returned error codes 1:1 to responses.
package pm

import (
	"errors"
	"time"
)

// Status is the two-state admin moderation state of a user_pm row: 0 = blocked
// (管理员屏蔽), 1 = normal (正常). Only StatusNormal rows are visible to either
// participant, mirroring the `status` column semantics (正常/管理员屏蔽).
type Status int8

// The two user_pm.status states.
const (
	// StatusBlocked is 0: 管理员屏蔽 (hidden from both participants).
	StatusBlocked Status = 0
	// StatusNormal is 1: 正常 (visible, subject to the per-side delete flags).
	StatusNormal Status = 1
)

// Valid reports whether the status is one of the two defined states.
func (s Status) Valid() bool {
	return s == StatusBlocked || s == StatusNormal
}

// String returns a stable name for the status, used only in error output.
func (s Status) String() string {
	switch s {
	case StatusBlocked:
		return "blocked"
	case StatusNormal:
		return "normal"
	default:
		return "invalid"
	}
}

// Message is the minimal view of a user_pm row needed by the deletion and
// visibility rules, mirroring the `user_pm` table columns
// (database/migrations/20260910000008_create_user_tables.php and
// 20260917000003_add_stage9e_social_columns.php).
type Message struct {
	ID            int64     // user_pm.id
	FromUID       int64     // user_pm.from_uid (sender)
	ToUID         int64     // user_pm.to_uid (recipient)
	Content       string    // user_pm.content
	IP            string    // user_pm.ip (source IP; send slice writes it, reads ignore it)
	IsRead        bool      // user_pm.is_read
	Status        Status    // user_pm.status: 0=blocked, 1=normal
	DeletedByFrom bool      // user_pm.deleted_by_from: sender hid their copy
	DeletedByTo   bool      // user_pm.deleted_by_to: recipient hid their copy
	CreatedAt     time.Time // user_pm.created_at
}

// VisibleTo reports whether the message is visible to userID, encoding the v11
// visibleClause: status=1 AND ((from_uid=userID AND deleted_by_from=0) OR
// (to_uid=userID AND deleted_by_to=0)). A user who is neither participant never
// sees the row; a blocked row is invisible to both; and a user's own
// one-sided delete hides exactly their side.
//
// For the self-message edge (from_uid == to_uid == userID, unreachable via the
// normal send API but possible in migrated/abnormal data) the two OR branches
// both reference the same row, so v11 evaluates them independently and the row
// stays visible unless BOTH side flags are set. The switch form below would
// short-circuit on the from_uid branch and hide such a row when only
// deleted_by_from is set, diverging from v11; the two independent tests
// reproduce the SQL OR semantics exactly.
func (m Message) VisibleTo(userID int64) bool {
	if m.Status != StatusNormal {
		return false
	}
	if m.FromUID == userID && !m.DeletedByFrom {
		return true
	}
	if m.ToUID == userID && !m.DeletedByTo {
		return true
	}
	return false
}

// PeerOf returns the other participant of the conversation from userID's
// perspective: the recipient when userID sent the message, otherwise the
// sender. It is used by the conversation list to group visible rows by peer.
func (m Message) PeerOf(userID int64) int64 {
	if m.FromUID == userID {
		return m.ToUID
	}
	return m.FromUID
}

// Error is a structured pm failure. Code is one of the Code* constants and
// mirrors a v11 ErrorCode machine name so the HTTP adapter maps it 1:1. This
// deletion/visibility slice currently has no failure codes of its own; the
// type exists so future slices (send/block) can share the mapping convention.
type Error struct {
	Code string
}

func (e *Error) Error() string { return e.Code }

// Code returns the machine code of an Error, or "" if err is not one. It is
// the cheap assertion hook for tests and HTTP adapters.
func Code(err error) string {
	var ce *Error
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}
