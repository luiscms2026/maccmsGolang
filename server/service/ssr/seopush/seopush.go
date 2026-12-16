// Package seopush implements the D05 SEO push slice: the SeoPushService
// register / quota / batch registration and the `seo.push` queue-enqueue
// contract (05-ssr.md A7/D — "单条配额耗尽 429"、"batch 超配额计入 skipped
// 不报错"、"登记后经 Queue 边界入队 seo.push"). The single-register path
// enqueues one `seo.push` job per task row and rejects a quota-exhausted
// single register with 429 too_many_requests; the batch path fans out per
// site/domain and counts over-quota rows as skipped instead of erroring
// (v11 SeoPushService::register / ::registerBatch, app/admin/controller/
// SeoPush.php:19-21 documentation, app/common/service/seo/SeoPushService.php).
//
// 05 defines the contract, 16 provides the worker: this package owns the
// task-row lifecycle up to `queued` and the queue boundary (Queue interface);
// it never performs outbound HTTP. The real push (deliver / markFailed /
// error-message redaction) is the D16 seo.push worker's job and is out of
// scope here. "失败不产生真实外发" is therefore a structural property: every
// code path in this package either validates the request away, writes a queued
// row, or enqueues through the injected Queue boundary — there is no network
// I/O and no third-party call anywhere in this package.
//
// The package is self-contained: persistence is expressed through the Store
// interface and the queue boundary through the Queue interface, so the
// integrator can wire the real seo_push_task / seo_push_quota_lock tables and
// the shared queue registry without editing this package. Tests run against an
// in-memory store and a recording queue with synthetic values only; no
// database, cache, network or real data is involved.
package seopush

import (
	"errors"
	"time"
)

// Machine codes carried by this package's errors. They match the v11 ErrorCode
// strings so the HTTP adapter can map them 1:1 to status responses.
const (
	// CodeValidationFailed mirrors v11 validation_failed (422): an unknown
	// field, an unregistered endpoint, an invalid url, an unsupported module
	// or scope, an out-of-range limit/page, an invalid ids list, or an
	// unregistered list filter value.
	CodeValidationFailed = "validation_failed"
	// CodeTooManyRequests mirrors v11 too_many_requests (429): a single
	// register whose daily (per-domain) quota is already exhausted.
	CodeTooManyRequests = "too_many_requests"
	// CodeNotFound mirrors v11 not_found (404): a task id that does not exist.
	CodeNotFound = "not_found"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrValidationFailed = errors.New("seopush: validation_failed")
	ErrTooManyRequests  = errors.New("seopush: too_many_requests")
	ErrNotFound         = errors.New("seopush: not_found")
)

// QuotaExhaustedError is the 429 too_many_requests with the v11 Retry-After
// (seconds until the next server-local calendar day). It satisfies
// errors.Is(err, ErrTooManyRequests) so Code() maps it to too_many_requests,
// while the HTTP adapter can recover the Retry-After value via errors.As.
type QuotaExhaustedError struct {
	RetryAfter time.Duration
}

func (e *QuotaExhaustedError) Error() string { return ErrTooManyRequests.Error() }

func (e *QuotaExhaustedError) Is(target error) bool { return target == ErrTooManyRequests }

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrTooManyRequests):
		return CodeTooManyRequests
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	default:
		return ""
	}
}

// Status is the seo_push_task.status state (v11: 0=queued 1=done 2=failed).
// There is deliberately no running state — a push is an idempotent lightweight
// HTTP call whose at-least-once redelivery is guarded by status==queued in the
// D16 worker (v11 PushJob::process), unlike the expensive backup state machine.
type Status int8

const (
	// StatusQueued is 0: registered, awaiting pickup by the seo.push worker.
	StatusQueued Status = 0
	// StatusDone is 1: the worker pushed successfully (written by 16).
	StatusDone Status = 1
	// StatusFailed is 2: terminal failure (written by 16).
	StatusFailed Status = 2
)

// Label returns the stable label used by views (v11 SeoPushService::statusToLabel).
func (s Status) Label() string {
	switch s {
	case StatusQueued:
		return "queued"
	case StatusDone:
		return "done"
	case StatusFailed:
		return "failed"
	default:
		return "unknown"
	}
}

// ParseStatusLabel maps a v11 list-filter label back to the stored int. The
// bool is false for any label outside queued/done/failed.
func ParseStatusLabel(label string) (Status, bool) {
	switch label {
	case "queued":
		return StatusQueued, true
	case "done":
		return StatusDone, true
	case "failed":
		return StatusFailed, true
	default:
		return 0, false
	}
}

// TimeLayout is the seo_push_task created_at / updated_at datetime format used
// by v11 (date('Y-m-d H:i:s')).
const TimeLayout = "2006-01-02 15:04:05"

// Batch bounds and URL bound (v11 SeoPushService constants).
const (
	// URLMaxLength is the maximum push url length in runes (v11 URL_MAX_LENGTH).
	URLMaxLength = 500

	// BatchMaxIDs is the ids single-request upper bound (v11 BATCH_MAX_IDS).
	BatchMaxIDs = 1000
	// BatchDefaultLimit / BatchMaxLimit mirror v11 BATCH_DEFAULT_LIMIT /
	// BATCH_MAX_LIMIT.
	BatchDefaultLimit = 100
	BatchMaxLimit     = 2000

	// pageMax / perPageMax mirror v11 Pagination::PAGE_MAX and the per_page
	// between:1,100 bound.
	pageMax    = 1000000000
	perPageMax = 100
)
