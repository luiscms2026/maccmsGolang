// Package recycle implements the D02 「回收/恢复/物理删除」 eligibility slice
// for the vod write path (v11 DELETE /admin/vods → Vod::destroy →
// VodService::delete, app/common/service/VodService.php:1693).
//
// It owns exactly the rule named in the task — the full-batch recycle gate run
// before any physical delete — and nothing else. It is a pure, self-contained
// slice with no database, cache or network: the executor selects and locks the
// rows (SELECT id, recycled_at FROM vod WHERE id IN (...) FOR UPDATE), hands
// them here, and only on a nil error proceeds to delete the children tables and
// then the main row. Unknown ids are not passed in (WHERE id IN (...) returns
// only existing rows), so a non-existent id is ignored by construction, exactly
// as v11 does.
//
// The machine code matches v11 ErrorCode::VodNotInRecycle
// (app/common/enum/ErrorCode.php:59), mapped to HTTP 422 by
// ErrorCode.php:1241–1244.
package recycle

import (
	"errors"
	"time"
)

// CodeNotInRecycle is the 422 machine code for a physical-delete batch that
// contains a row not currently in the recycle bin.
const CodeNotInRecycle = "vod_not_in_recycle"

// NotInRecycleError is the structured delete-eligibility failure. It carries no
// row detail: v11 throws the bare ApiException(ErrorCode::VodNotInRecycle) and
// never names which id failed, so the executor and HTTP adapter get only the
// code.
type NotInRecycleError struct{}

func (e *NotInRecycleError) Error() string { return CodeNotInRecycle }

// NotInRecycleCode returns the machine code of a NotInRecycleError, or "" if err
// is not one. It is the cheap assertion hook for tests and HTTP adapters.
func NotInRecycleCode(err error) string {
	var ne *NotInRecycleError
	if errors.As(err, &ne) {
		return CodeNotInRecycle
	}
	return ""
}

// Row is one vod row's recycle state as read under lock by the delete executor.
// Only ID and RecycledAt are needed to decide eligibility and to drive the
// subsequent physical delete; the executor ignores any other selected columns.
type Row struct {
	// ID is the vod primary key (vod.id is integer unsigned, so int64 is wide
	// enough). The executor deletes the children rows and then the main row by
	// it once eligibility passes.
	ID int64
	// RecycledAt is nil when the row is not in the recycle bin (recycled_at
	// IS NULL) and non-nil once recycled. v11 treats any non-NULL value,
	// regardless of its timestamp, as "in the recycle bin".
	RecycledAt *time.Time
}

// Recycled reports whether the row is currently in the recycle bin. It matches
// the Recycled() convention of the catalog actor slice and v11's
// `recycled_at !== null` test.
func (r Row) Recycled() bool { return r.RecycledAt != nil }

// AssertDeleteEligible enforces v11 VodService::delete's full-batch recycle
// gate: every selected row must already be in the recycle bin. If any row has
// RecycledAt == nil the whole batch is rejected with NotInRecycleError — v11
// never "deletes the ones it can" and rolls back the entire transaction.
// An empty rows slice is eligible (nil): v11 skips the loop and returns a
// deleted count of 0, which is exactly what a delete over unknown ids does.
func AssertDeleteEligible(rows []Row) error {
	for _, r := range rows {
		if !r.Recycled() {
			return &NotInRecycleError{}
		}
	}
	return nil
}
