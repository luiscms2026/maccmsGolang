// Package cachewarm implements the D05 page-cache warm task slice: the
// register / list / detail of a static-warm task and the `static.warm`
// queue-enqueue contract (05-ssr.md D, trace.tsv V15118/V15211/V15253,
// cache.md §6). It is the Go equivalent of v11
// app/common/service/seo/StaticWarmTaskService.php (registerTask/list/detail)
// and app/admin/controller/PageCache.php (warm/warmIndex/warmShow).
//
// 05 defines the contract, 16 provides the worker: this package owns the task
// row up to `queued` plus the `static.warm` queue boundary (Queue interface);
// it never renders a page and never writes the page cache. The worker that
// consumes `static.warm` (tryStart → render each URL → incrementSuccess/Failed
// → markDone/markFailed) is the D16 worker's job and is out of scope here.
//
// The two admission rules reproduced from v11 registerTask:
//
//   - static_disabled (403): config.static.enabled === false rejects the
//     register before any row or lock change (v11 StaticDisabled, mapped 403);
//   - static_warm_already_running (422): the single global static_warm_lock row
//     is `running`, so a second warm task is refused (single-run protection,
//     v11 StaticWarmAlreadyRunning, mapped 422).
//
// force_refresh is a task-source-only input (cache.md §6: "force_refresh 仅
// 来自 WarmJob，真实访客恒为 false"): it is accepted and stored by Register
// so the D16 worker can force re-render each URL even on a cache hit, but the
// visitor-facing read gate (service/ssr/cachegate) has no force-refresh field
// at all — a real visitor can never request a forced refresh. This package
// therefore stores the flag but never itself interprets it.
//
// Register is fail-closed on the queue boundary (unlike a silent success): the
// task row is inserted and the lock set running only in a commit, then the job
// is enqueued on `static.warm`; if the queue boundary is missing or Push fails,
// the task is marked failed, the lock is released, and an error is returned —
// never a fake success and never a stuck running lock.
//
// The package is self-contained: persistence is expressed through the Store
// interface and the queue boundary through the Queue interface, so the
// integrator can wire the real static_warm_task / static_warm_lock tables and
// the shared queue registry without editing this package. Tests run against an
// in-memory store, a recording queue and a temp-file SQLite schema with
// synthetic values only; no database, cache, network or real data is involved.
package cachewarm

import (
	"errors"
)

// Machine codes carried by this package's errors. The first four match the v11
// ErrorCode strings so the HTTP adapter maps them 1:1 to status responses; the
// last is a Go-side fail-closed code for the missing/failed queue boundary.
const (
	// CodeStaticDisabled mirrors v11 static_disabled (403): the static
	// feature is switched off by the site owner.
	CodeStaticDisabled = "static_disabled"
	// CodeStaticWarmAlreadyRunning mirrors v11 static_warm_already_running
	// (422): a warm task is already queued/running.
	CodeStaticWarmAlreadyRunning = "static_warm_already_running"
	// CodeValidationFailed mirrors v11 validation_failed (422).
	CodeValidationFailed = "validation_failed"
	// CodeNotFound mirrors v11 not_found (404).
	CodeNotFound = "not_found"
	// CodeEnqueueFailed is the fail-closed code (503) returned when the
	// static.warm queue boundary is missing or its Push fails.
	CodeEnqueueFailed = "static_warm_enqueue_failed"
)

// Sentinel errors. They are returned directly (or wrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrStaticDisabled           = errors.New("cachewarm: static_disabled")
	ErrStaticWarmAlreadyRunning = errors.New("cachewarm: static_warm_already_running")
	ErrValidationFailed         = errors.New("cachewarm: validation_failed")
	ErrNotFound                 = errors.New("cachewarm: not_found")
	ErrEnqueueFailed            = errors.New("cachewarm: static_warm_enqueue_failed")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrStaticDisabled):
		return CodeStaticDisabled
	case errors.Is(err, ErrStaticWarmAlreadyRunning):
		return CodeStaticWarmAlreadyRunning
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrEnqueueFailed):
		return CodeEnqueueFailed
	default:
		return ""
	}
}

// Status is the static_warm_task.status state (v11: 0=queued 1=running 2=done
// 3=failed). Unlike the seo.push state machine there is a real `running` state:
// a warm task renders every target URL and updates per-target progress, so the
// worker marks it running after a queued→running claim and done/failed at the
// end (v11 StaticWarmTaskService::STATUS_*).
type Status int8

const (
	// StatusQueued is 0: registered, awaiting pickup by the static.warm worker.
	StatusQueued Status = 0
	// StatusRunning is 1: claimed and rendering (written by the D16 worker).
	StatusRunning Status = 1
	// StatusDone is 2: all targets processed (written by the D16 worker).
	StatusDone Status = 2
	// StatusFailed is 3: terminal failure (written by the D16 worker or the
	// fail-closed enqueue path in this package).
	StatusFailed Status = 3
)

// Label returns the stable label used by views (v11 statusLabel).
func (s Status) Label() string {
	switch s {
	case StatusQueued:
		return "queued"
	case StatusRunning:
		return "running"
	case StatusDone:
		return "done"
	case StatusFailed:
		return "failed"
	default:
		return "unknown"
	}
}

// ParseStatusLabel maps a v11 list-filter label back to the stored int. The
// bool is false for any label outside queued/running/done/failed.
func ParseStatusLabel(label string) (Status, bool) {
	switch label {
	case "queued":
		return StatusQueued, true
	case "running":
		return StatusRunning, true
	case "done":
		return StatusDone, true
	case "failed":
		return StatusFailed, true
	default:
		return 0, false
	}
}

// TimeLayout is the static_warm_task created_at / started_at / finished_at
// datetime format used by v11 (date('Y-m-d H:i:s')).
const TimeLayout = "2006-01-02 15:04:05"

// Registration bounds (Go-side guards; v11 has no URL-list register, it
// resolves targets from page_types, so these are defensive ceilings for the
// simplified explicit-URL contract).
const (
	// MaxURLs is the upper bound on the number of URLs in one register.
	MaxURLs = 10000
	// MaxURLLength is the upper bound on a single URL in runes.
	MaxURLLength = 2048

	// pageMax / perPageMax mirror v11 Pagination::PAGE_MAX and the per_page
	// between:1,100 bound.
	pageMax    = 1000000000
	perPageMax = 100
)

// lock constants mirror the single seeded static_warm_lock row (v11 migration
// 20260923000401_create_static_warm_task_tables.php).
const (
	lockKey           = "static_warm"
	lockStatusIdle    = "idle"
	lockStatusRunning = "running"
)

// newInt is a small helper for building *int columns.
func newInt(v int) *int { return &v }
