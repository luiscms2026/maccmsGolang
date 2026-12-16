// Package taskboard implements the D14 AI-content task board slice
// (v11 AiTaskBoardService, issue #754) and the admin read side of the AI
// response feedback table (v11 AiResponseFeedbackService::adminList, issue
// #1181).
//
// The task board is the v10 `addons/aicontent` admin home ported onto v11:
// it lists only `scope=ai_content` ai_task rows (id DESC, fixed 20 per page),
// attaches the four counters (total / done / pending / failed — the counters
// are over all scope rows and are NOT affected by the status filter), and
// provides single/batch delete. Deleting a task also removes the still-pending
// ai_suggestion rows that point at it (v11 has no suggestion table in v10, so
// a pending suggestion whose task is gone is an orphan that could never be
// accepted); accepted / rejected / reverted suggestions are audit records and
// are kept.
//
// The outward status is the v10 three-state view — pending (queued+processing),
// done, failed — while the separate `state` field exposes the v11 four-state
// column verbatim. The board never returns the raw prompt / context / params:
// it only surfaces the content reference resolved from those columns (a stored
// v10 name, or the content-table name looked up by mid/rid).
//
// The feedback list is read-only: it paginates `ai_response_feedback` (id DESC)
// with optional kind / rating / response_id filters and joins the assistant
// answer (truncated to 200 runes) from `ai_thread_message`.
//
// Both slices are pure logic over a persistence boundary. Repository and
// FeedbackRepository express that boundary and MemoryStore backs tests and
// local dev; a GORM adapter is left to the integrator (the Repository doc
// comments spell out the row-lock and cascade-delete contract it must honour).
// No MySQL/Valkey/network/model call is touched here.
package taskboard

import "errors"

// Error is a structured service failure. Code mirrors a v11 ErrorCode machine
// name so the HTTP adapter maps it 1:1 (e.g. not_found → 404,
// validation_failed → 422).
type Error struct {
	Code string
}

func (e *Error) Error() string { return e.Code }

// Code returns the v11 machine code of err, or "" if err is not a taskboard
// Error (possibly wrapped). It is the assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Sentinel failures, each carrying the v11 ErrorCode machine string
// (app/common/enum/ErrorCode.php).
var (
	// ErrValidation mirrors validation_failed (422): an unknown status label,
	// or an out-of-range page/per_page, or an invalid kind/rating/response_id
	// filter.
	ErrValidation = &Error{Code: "validation_failed"}
	// ErrNotFound mirrors not_found (404): the requested task id is not an
	// ai_content task.
	ErrNotFound = &Error{Code: "not_found"}
)
