// Package readstate implements the D12 notify read-state slice for broadcasts
// (广播已读状态). It mirrors v11 NotifyService::markRead()/markAllRead()/
// unreadCount() and the `notify`/`notify_read` table contract
// (app/common/service/notify/NotifyService.php:298-331,393,735-760).
//
// Core facts reproduced from v11:
//
//   - A broadcast is a single `notify` row with user_id=0. There is no
//     per-user copy of a broadcast; a member's read state for a broadcast is a
//     `notify_read(user_id, notify_id, read_at)` row keyed by the composite
//     primary key (user_id, notify_id).
//   - A broadcast is read by a member iff notify.is_read=1 (admin set the whole
//     site as read) OR the member has a notify_read row. Unread iff is_read=0
//     AND no notify_read row (NOT EXISTS, not an IN list).
//   - A targeted notification's read state is its own notify.is_read column.
//   - MarkRead routes on notify.user_id: 0 -> idempotent notify_read upsert
//     (duplicate(['read_at'])), >0 -> notify.is_read=1. A notify that does not
//     exist or belongs to another member is not_found (404).
//   - MarkAllRead sets every unread targeted row to is_read=1 and bulk-inserts
//     notify_read rows only for broadcasts the member has not read yet
//     (already-read broadcasts keep their first read_at); repeated calls are
//     idempotent under the composite PK.
//   - UnreadCount = targeted unread (is_read=0) + unread broadcasts (is_read=0
//     AND NOT EXISTS notify_read).
//
// The package is self-contained: persistence is expressed through the Store
// interface (see service.go) so a later GORM adapter can plug the real
// `notify`/`notify_read` tables (including the NOT EXISTS clause and the
// ON DUPLICATE KEY upsert) without editing this package. Tests run against an
// in-memory store with synthetic values only; no database, cache, network or
// real data is involved.
//
// Out of scope for this slice (left to the HTTP/service adapter or other
// slices): the config.notify.enabled gate (notify_disabled 403), the
// SocialRateLimiter windows (notify_mark_read / notify_read_all 429), the
// unread-count Valkey cache and its precise invalidation on mark read
// (notify:unread:<uid>), the legacy v10 markReadMany multi-id endpoint, SSE
// fan-out and the mail copy side effects. Those layers wrap this slice and map
// the returned machine code (not_found) 1:1 to responses.
package readstate

import "errors"

// TimeLayout is the `notify_read.read_at` / `notify.created_at` format used by
// v11 (date('Y-m-d H:i:s')), so persisted values compare equal across the
// store boundary.
const TimeLayout = "2006-01-02 15:04:05"

// Notify is the minimal view of a `notify` row needed by the read-state rules.
type Notify struct {
	ID int64
	// UserID is notify.user_id: 0 marks a broadcast, >0 a targeted notification
	// owned by that member.
	UserID int64
	// IsRead is the raw notify.is_read column. For a broadcast it is the
	// admin-set whole-site read flag; for a targeted row it is that member's own
	// read flag.
	IsRead bool
}

// Read is one `notify_read` row: a member's read mark on a broadcast.
type Read struct {
	UserID   int64
	NotifyID int64
	// ReadAt is the first-read timestamp in TimeLayout format.
	ReadAt string
}

// BroadcastRead reports whether a broadcast (user_id=0) is read by a member:
// true iff the admin set the whole site as read (globalRead = notify.is_read)
// or the member has a notify_read row (hasRow). This is the single source of
// truth shared by list formatting and the unread count (v11 formatItem and
// whereBroadcastUnreadBy).
func BroadcastRead(globalRead, hasRow bool) bool {
	return globalRead || hasRow
}

// Error is a structured readstate failure. Code is one of the Code* constants
// and mirrors a v11 ErrorCode machine name so the HTTP adapter maps it 1:1.
type Error struct {
	Code string
}

func (e *Error) Error() string { return e.Code }

// Code returns the machine code of an Error, or "" if err is not one. It is
// the cheap assertion hook for tests and HTTP adapters.
func Code(err error) string {
	var ce *Error
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

// Machine codes returned by this slice, mirroring v11 ErrorCode strings.
const (
	// CodeNotFound mirrors v11 `not_found` (404): the notify id does not exist
	// or does not belong to the member and is not a broadcast.
	CodeNotFound = "not_found"
)
