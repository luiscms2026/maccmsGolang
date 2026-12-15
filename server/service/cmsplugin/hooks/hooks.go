// Package hooks implements the D07 plugin hook-point whitelist and the
// non-blocking hook dispatcher's failure isolation (v11 PluginRegistry::
// HOOK_POINTS and HookDispatcher, app/common/plugin).
//
// It owns exactly two things and nothing else:
//
//  1. The seven hook-point names, the single source of truth a plugin's
//     declared hooks are validated against at install time. An unknown hook
//     name yields the 422 machine code plugin_unknown_hook (v11
//     ErrorCode::PluginUnknownHook).
//  2. The sequential, pipe-style dispatch over the currently enabled plugins
//     that listen on a hook: a plugin returning false short-circuits the
//     dispatch (drop semantics), a plugin error is isolated (logged, skipped,
//     the main flow continues), a panic is isolated the same way, and a
//     cumulative time budget skips the remaining listeners.
//
// It is a pure, self-contained slice: the set of enabled plugins is supplied
// by the caller (the lifecycle/wiring layer, which reads plugin.status = 2)
// through Dispatcher.Enabled. There is no database, cache or network access
// here, and the whitelist is a compile-time table, not a directory scan.
package hooks

import (
	"errors"
)

// Hook-point names. These are the single source of truth, mirroring v11
// PluginRegistry::HOOK_* / HOOK_POINTS exactly.
const (
	// HookAdminLoginPageData is the admin login-page data hook
	// (GET /admin/auth/login-page, no auth).
	HookAdminLoginPageData = "admin.login_page.data"
	// HookVodBeforeSave fires before a vod is saved (VodService::save).
	HookVodBeforeSave = "vod.before_save"
	// HookVodAfterSave fires after a vod is saved (VodService::save).
	HookVodAfterSave = "vod.after_save"
	// HookVodDetailOutput fires on vod detail output (VodPublicService::detail).
	HookVodDetailOutput = "vod.detail_output"
	// HookUserAfterRegister fires after a user registers.
	HookUserAfterRegister = "user.after_register"
	// HookOrderAfterPay fires after an order payment succeeds (idempotent
	// notify hits do not fire).
	HookOrderAfterPay = "order.after_pay"
	// HookSseBeforePublish fires before an SSE event is published; only this
	// hook's callers react to a false (drop) return.
	HookSseBeforePublish = "sse.before_publish"
)

// CodeUnknownHook is the 422 machine code for an install-time unknown hook
// declaration (v11 ErrorCode::PluginUnknownHook).
const CodeUnknownHook = "plugin_unknown_hook"

// ErrUnknownHookPoint is returned when the dispatcher is invoked with a hook
// name that is not in the whitelist. It is a programming error, distinct from
// the install-time CodeUnknownHook validation.
var ErrUnknownHookPoint = errors.New("hooks: unknown hook point")

// hookPoints is the whitelist in declaration order. Do not mutate.
var hookPoints = []string{
	HookAdminLoginPageData,
	HookVodBeforeSave,
	HookVodAfterSave,
	HookVodDetailOutput,
	HookUserAfterRegister,
	HookOrderAfterPay,
	HookSseBeforePublish,
}

// blockingHookPoints declares which hook points are blocking (an error in a
// listener propagates and fails the main flow). All seven are non-blocking
// today (v11 BLOCKING_HOOK_POINTS is empty); the table is kept as the single
// place to declare any future blocking hook rather than scattering the check
// across call sites.
var blockingHookPoints = map[string]struct{}{}

// HookPoints returns the whitelist in declaration order. The returned slice is
// a copy; callers cannot mutate the source of truth.
func HookPoints() []string {
	return append([]string(nil), hookPoints...)
}

// IsKnown reports whether hook is in the whitelist.
func IsKnown(hook string) bool {
	for _, h := range hookPoints {
		if h == hook {
			return true
		}
	}
	return false
}

// IsBlocking reports whether a listener error on this hook should propagate
// and fail the main flow. Always false for the current seven hook points.
func IsBlocking(hook string) bool {
	_, ok := blockingHookPoints[hook]
	return ok
}

// UnknownHookError reports a plugin declaring a hook name outside the
// whitelist. Hook is the first offending name in input order (v11
// assertKnownHooks throws on the first unknown hook).
type UnknownHookError struct {
	Hook string
}

func (e *UnknownHookError) Error() string {
	return CodeUnknownHook + ": " + e.Hook
}

// UnknownHookCode returns CodeUnknownHook if err is an UnknownHookError, or ""
// otherwise. It is the cheap assertion hook for tests and HTTP adapters.
func UnknownHookCode(err error) string {
	var ue *UnknownHookError
	if errors.As(err, &ue) {
		return CodeUnknownHook
	}
	return ""
}

// AssertKnown validates that every declared hook name is in the whitelist. It
// returns an *UnknownHookError carrying the first offending name, or nil when
// all hooks are known (including an empty or nil slice).
func AssertKnown(hooks []string) error {
	for _, h := range hooks {
		if !IsKnown(h) {
			return &UnknownHookError{Hook: h}
		}
	}
	return nil
}
