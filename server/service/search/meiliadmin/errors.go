package meiliadmin

import (
	"errors"
	"net/http"
)

// Machine codes carried by this package's errors, matching the v11 ErrorCode
// strings so the HTTP adapter maps them 1:1 to status responses.
const (
	// CodeMeiliOperationInProgress maps to 409 (v11 ErrorCode::MeiliOperationInProgress).
	CodeMeiliOperationInProgress = "meili_operation_in_progress"
	// CodeMeiliUnreachable maps to 503 (v11 ErrorCode::MeiliUnreachable).
	CodeMeiliUnreachable = "meili_unreachable"
)

// Unified user-facing messages (v11 app/lang/zh-Hans.php error.*). They are the
// only text a 409/503 failure envelope may echo: the underlying transport error
// (which can contain the configured Meili host/port, e.g. curl's
// "Could not resolve host: meili" or "dial tcp 127.0.0.1:7700") is only logged,
// never surfaced.
const (
	MessageMeiliOperationInProgress = "已有 Meilisearch 重建或清空任务正在执行，请稍后重试"
	MessageMeiliUnreachable         = "无法连接到 Meilisearch 搜索服务，请稍后重试"
)

// Error is a structured meiliadmin rejection. Code is the v11 machine string so
// the HTTP adapter maps it 1:1 (meili_operation_in_progress → 409,
// meili_unreachable → 503). Message is the unified user-facing text. cause is
// the underlying transport/valkey error, available via Unwrap for logging but
// never included in Error() so the configured host/port can never leak into a
// response body.
type Error struct {
	Code    string
	Message string
	cause   error
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Message != "" {
		return e.Message
	}
	return "meiliadmin: " + e.Code
}

// Unwrap returns the underlying cause, for logging. The cause is never part of
// the user-facing message.
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.cause
}

// Is reports whether target is an Error with the same machine code, so
// errors.Is(err, ErrMeiliOperationInProgress) matches a wrapped per-call Error.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t != nil && e != nil && t.Code != "" && t.Code == e.Code
}

// Sentinel errors, comparable via errors.Is. They carry the fixed unified
// message and a nil cause.
var (
	ErrMeiliOperationInProgress = &Error{Code: CodeMeiliOperationInProgress, Message: MessageMeiliOperationInProgress}
	ErrMeiliUnreachable         = &Error{Code: CodeMeiliUnreachable, Message: MessageMeiliUnreachable}
)

// Code returns the v11 machine code of err, or "" when err is not a meiliadmin
// Error (possibly wrapped). It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// HTTPStatus returns the HTTP status for err: 409 for
// meili_operation_in_progress, 503 for meili_unreachable, and 0 when err is not
// a meiliadmin Error. The HTTP adapter owns the final status mapping; this is
// the component's own contract hint.
func HTTPStatus(err error) int {
	switch Code(err) {
	case CodeMeiliOperationInProgress:
		return http.StatusConflict
	case CodeMeiliUnreachable:
		return http.StatusServiceUnavailable
	default:
		return 0
	}
}

// withCause wraps a sentinel Error with an underlying cause, preserving the
// code and unified message for the response while keeping the cause reachable
// via Unwrap for logging.
func withCause(sentinel *Error, cause error) error {
	return &Error{Code: sentinel.Code, Message: sentinel.Message, cause: cause}
}
