package assistant

import (
	"errors"
	"time"
)

// Machine codes returned by this package. They match the v11 ErrorCode strings
// (app/common/enum/ErrorCode.php) so the HTTP adapter maps them 1:1:
//
//	forbidden                 → 403 (assistant access_scope=super without '*')
//	assistant_disabled        → 403 (admin_assistant.enabled false)
//	editor_ai_disabled        → 403 (ai_seo.enabled false)
//	validation_failed         → 422
//	assistant_no_key          → 422
//	assistant_secret_paste    → 422
//	plugin_not_enabled        → 422
//	assistant_upstream_failed → 502
//	too_many_requests         → 429 (+ Retry-After)
//	ai_daily_quota_exceeded   → 429
//	dependency_unavailable    → 503 (Valkey fail-closed)
const (
	CodeForbidden               = "forbidden"
	CodeValidationFailed        = "validation_failed"
	CodeTooManyRequests         = "too_many_requests"
	CodeAssistantDisabled       = "assistant_disabled"
	CodeAssistantNoKey          = "assistant_no_key"
	CodeAssistantSecretPaste    = "assistant_secret_paste"
	CodeAssistantUpstreamFailed = "assistant_upstream_failed"
	CodeEditorAiDisabled        = "editor_ai_disabled"
	CodePluginNotEnabled        = "plugin_not_enabled"
	CodeAiDailyQuotaExceeded    = "ai_daily_quota_exceeded"
	CodeDependencyUnavailable   = "dependency_unavailable"
)

// Error is a structured assistant/editor/enhance failure. Code carries the v11
// ErrorCode machine string so the HTTP adapter maps it 1:1; RetryAfter carries
// the Retry-After header value for the 429 case and is zero otherwise.
// Sentinel values are returned directly (never minted ad hoc), so errors.Is
// works with the exported sentinels below.
type Error struct {
	Code       string
	RetryAfter time.Duration
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	return "assistant: " + e.Code
}

// Is reports whether target is an Error with the same machine code, so
// errors.Is(err, ErrTooManyRequests) matches regardless of the per-call
// RetryAfter value.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t != nil && e != nil && t.Code != "" && t.Code == e.Code
}

// Code returns the v11 machine code of err, or "" if err is not an assistant
// Error (possibly wrapped).
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// RetryAfter returns the Retry-After duration carried by err, or 0 when err is
// not an assistant Error carrying one.
func RetryAfter(err error) time.Duration {
	var e *Error
	if errors.As(err, &e) {
		return e.RetryAfter
	}
	return 0
}

// RetryAfterSeconds returns the Retry-After header value in whole seconds.
func RetryAfterSeconds(err error) int {
	return int(RetryAfter(err) / time.Second)
}

// Sentinel failures, each carrying the v11 ErrorCode machine string. The 429
// sentinel carries no RetryAfter; a concrete refusal is minted as
// &Error{Code: CodeTooManyRequests, RetryAfter: n} and still matches the
// sentinel through Error.Is.
var (
	ErrForbidden               = &Error{Code: CodeForbidden}
	ErrValidation              = &Error{Code: CodeValidationFailed}
	ErrTooManyRequests         = &Error{Code: CodeTooManyRequests}
	ErrAssistantDisabled       = &Error{Code: CodeAssistantDisabled}
	ErrAssistantNoKey          = &Error{Code: CodeAssistantNoKey}
	ErrAssistantSecretPaste    = &Error{Code: CodeAssistantSecretPaste}
	ErrAssistantUpstreamFailed = &Error{Code: CodeAssistantUpstreamFailed}
	ErrEditorAiDisabled        = &Error{Code: CodeEditorAiDisabled}
	ErrPluginNotEnabled        = &Error{Code: CodePluginNotEnabled}
	ErrAiDailyQuotaExceeded    = &Error{Code: CodeAiDailyQuotaExceeded}
	ErrDependencyUnavailable   = &Error{Code: CodeDependencyUnavailable}
)
