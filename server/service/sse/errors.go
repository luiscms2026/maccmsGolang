package sse

import (
	"errors"
	"fmt"
)

// Error is a structured SSE failure. Code is one of the Code* constants and
// mirrors a v11 ErrorCode machine name so the HTTP adapter maps it 1:1.
type Error struct {
	Code string
}

func (e *Error) Error() string { return e.Code }

// Code returns the machine code of an Error, or "" if err is not one.
func Code(err error) string {
	var se *Error
	if errors.As(err, &se) {
		return se.Code
	}
	return ""
}

// Machine codes, mirroring v11 ErrorCode strings (see errors.tsv / the SSE
// contract §1 error table).
const (
	// CodeValidationFailed mirrors validation_failed (422): bad channel format,
	// over-length channel, or too many/zero channels.
	CodeValidationFailed = "validation_failed"
	// CodeForbidden mirrors forbidden (403): subscribing another user's personal
	// channel.
	CodeForbidden = "forbidden"
	// CodeSSEDisabled mirrors sse_disabled (403): config.sse.enabled=false.
	CodeSSEDisabled = "sse_disabled"
	// CodeSSEConnectionLimitExceeded mirrors sse_connection_limit_exceeded (503):
	// the node's connection slots are full.
	CodeSSEConnectionLimitExceeded = "sse_connection_limit_exceeded"
	// CodeDependencyUnavailable mirrors dependency_unavailable (503): Valkey is
	// unavailable.
	CodeDependencyUnavailable = "dependency_unavailable"
)

// dependencyError wraps a Valkey/store failure into the dependency_unavailable
// code. The underlying cause is preserved (via %w) for logging; Code() still
// extracts dependency_unavailable.
func dependencyError(cause error) error {
	base := &Error{Code: CodeDependencyUnavailable}
	if cause == nil {
		return base
	}
	return fmt.Errorf("%w: %v", base, cause)
}
