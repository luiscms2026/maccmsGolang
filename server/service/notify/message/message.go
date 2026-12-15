// Package message implements the D12 站内信写路径 slice: the single write
// entry for site notifications — a targeted Send (user_id>0) and a Broadcast
// (user_id=0, one row, never per-user copies) — mirroring v11
// NotifyService::send()/broadcast()/adminCreate()
// (app/common/service/notify/NotifyService.php:73-141,487-535) together with
// NotifyTypeRegistry and NotifyLink.
//
// Core facts reproduced from v11:
//
//   - type 注册表: a Broadcast only accepts the v10 short names announce/
//     activity (NotifyTypeRegistry::BROADCAST_TYPES -> system.broadcast /
//     system.activity); a targeted Send only accepts a registered full type
//     (NotifyTypeRegistry::TYPES). Any other type -> 422 notify_type_invalid
//     and no row is written.
//   - link 白名单 (NotifyLink): empty, an internal path starting with a single
//     "/" (so not "//" and not "/\"), or http(s):// (case-insensitive).
//     Rejected: a value containing "/\" or an ASCII control char (0x00-0x1F,
//     0x7F). A rejected link on the admin write path -> 422 validation_failed.
//   - title/content are trimmed and XSS-escaped (mac_filter_xss); an empty
//     result or an escaped title longer than 255 runes -> 422 validation_failed.
//   - broadcast 限频: domain notify_broadcast, identity admin:<id>, fixed
//     window (default 3 per 60s); over the limit -> 429 too_many_requests.
//   - also_push is only valid for broadcasts: a targeted send with also_push is
//     validation_failed; a broadcast with also_push enqueues one push_queue row
//     (status=0) and never performs network I/O.
//
// The package is self-contained: persistence is expressed through the Store
// interface and the fixed-window counter through the RateLimiter interface, so
// the integrator can wire the real notify/push_queue tables and the shared
// social rate limiter (a D11 concern) without editing this package. Tests run
// against an in-memory store with synthetic values only; no database, cache,
// network or real data is involved.
//
// Out of scope for this slice (left to the HTTP adapter or other slices): the
// config.notify.enabled gate (notify_disabled 403) which only gates reads, the
// targeted user existence check (validation_failed in adminCreate), the
// business-send link fallback to empty (businessLink), the unread-cache
// invalidation, SSE fan-out and mail copy, and the PushReadiness gate for
// also_push (webpush config — the HTTP adapter only passes also_push=true when
// push is configured).
package message

import "errors"

// Machine codes carried by this package's errors. They match the v11 ErrorCode
// strings so the HTTP adapter can map them 1:1 to status responses.
const (
	// CodeValidationFailed mirrors v11 validation_failed (422): empty or
	// over-long title/content, a link outside the whitelist, a non-positive
	// targeted user id, or also_push on a targeted send.
	CodeValidationFailed = "validation_failed"
	// CodeNotifyTypeInvalid mirrors v11 notify_type_invalid (422): a broadcast
	// type outside announce/activity, or an unregistered targeted type.
	CodeNotifyTypeInvalid = "notify_type_invalid"
	// CodeTooManyRequests mirrors v11 too_many_requests (429): the broadcast
	// fixed-window rate limit was exceeded.
	CodeTooManyRequests = "too_many_requests"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrValidationFailed  = errors.New("notify/message: validation_failed")
	ErrNotifyTypeInvalid = errors.New("notify/message: notify_type_invalid")
	ErrTooManyRequests   = errors.New("notify/message: too_many_requests")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrNotifyTypeInvalid):
		return CodeNotifyTypeInvalid
	case errors.Is(err, ErrTooManyRequests):
		return CodeTooManyRequests
	default:
		return ""
	}
}

// Notify is the minimal `notify` row view the write path produces.
type Notify struct {
	ID        int64  // notify.id (biginteger identity)
	UserID    int64  // notify.user_id: 0 = broadcast, >0 = targeted member
	Type      string // notify.type (varchar 20)
	Title     string // notify.title (varchar 255)
	Content   string // notify.content (text)
	IsRead    bool   // notify.is_read (always false for a fresh row)
	Link      string // notify.link (varchar 255)
	CreatedAt string // notify.created_at ("2006-01-02 15:04:05")
}

// PushQueueRow is the minimal push_queue row the also_push broadcast path
// enqueues. Status/sent/failed/last_id and timestamps are the store's
// responsibility (status=0 pending, sent=0, failed=0, last_id=0), exactly as
// v11 PushQueueService::adminCreate().
type PushQueueRow struct {
	Title string // push_queue.title
	Body  string // push_queue.body
	URL   string // push_queue.url
	Icon  string // push_queue.icon (always "" for the broadcast path)
}

// TimeLayout is the `notify.created_at` / `push_queue.created_at` datetime
// format used by v11 (date('Y-m-d H:i:s')).
const TimeLayout = "2006-01-02 15:04:05"
