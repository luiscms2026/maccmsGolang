package migratestate

import (
	"errors"
	"net/http"
)

// Machine codes carried by this package's errors, mirroring v11 ErrorCode
// strings. migration_already_running is the v11 422 code
// (app/common/enum/ErrorCode.php:1214,1451); migration_unknown_run_state is this
// package's internal diagnostic for a jobs_task row whose status is not one of
// queued/running/done/failed (it maps to 500, never a client-facing v11 code).
const (
	CodeMigrationAlreadyRunning = "migration_already_running"
	CodeUnknownRunState         = "migration_unknown_run_state"
)

// Error is a structured service failure carrying a machine code (same shape as
// versionledger.Error and jobs/task's Error, so the HTTP adapter maps it 1:1).
type Error struct {
	Code string
}

func (e *Error) Error() string { return e.Code }

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their machine codes.
var (
	// ErrMigrationAlreadyRunning is returned by RunTrigger when a migrate run is
	// already queued or running (v11 MigrationAlreadyRunning → 422).
	ErrMigrationAlreadyRunning = &Error{Code: CodeMigrationAlreadyRunning}
	// ErrUnknownRunState is returned when the stored run status is not one of
	// queued/running/done/failed (reject, never silently proceed).
	ErrUnknownRunState = &Error{Code: CodeUnknownRunState}
)

// Code returns the machine code of err, or "" when err is not one of this
// package's known errors (possibly wrapped).
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// HTTPStatus maps this package's errors to HTTP status codes. Unknown /
// infrastructure errors map to 500.
func HTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrMigrationAlreadyRunning):
		return http.StatusUnprocessableEntity // 422
	default:
		return http.StatusInternalServerError
	}
}
