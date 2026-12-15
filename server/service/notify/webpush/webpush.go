// Package webpush implements the D12 Web Push slices that the dispatch slice
// (service/notify/dispatch) deliberately leaves open: the admin batch
// management on `push_queue` (POST /admin/push-queues, GET /admin/push-queues,
// GET /admin/push-queues/{id}) and the anonymous public-key endpoint
// (GET /api/push/vapid). It mirrors v11 PushQueueService::adminCreate/
// adminList/adminShow (app/common/service/webpush/PushQueueService.php:26-88)
// and LegacyUserService::vapidPublicPayload +
// PushReadiness::isReady (app/common/service/user/LegacyUserService.php:902,
// app/common/service/webpush/PushReadiness.php).
//
// Core facts reproduced from v11:
//
//   - AdminCreate only inserts one `push_queue` row with status=0 (待推送),
//     sent=failed=last_id=0. This request performs NO network call and does
//     NOT enqueue a delivery job — the actual delivery is claimed later by
//     push:dispatch-due and pushed by the dispatch slice (SendBatch), which is
//     the only place in this domain with a Sender (network) boundary. The
//     admin/public-key slice has no such boundary at all: its only side effect
//     is the persistence Store.
//   - AdminList returns rows ordered by id DESC with total/page/per_page;
//     AdminShow returns one row or not_found (404).
//   - Both admin endpoints are permission-gated: create requires push.create,
//     list/show require push.read. The permission is checked BEFORE any Store
//     access, so a request without the permission never reads (or writes) a
//     sensitive push_queue row. Missing permission is ErrForbidden (403).
//   - GET /api/push/vapid is anonymous (no permission): it returns only
//     enabled + vapid_public. The VAPID private key and vapid_subject never
//     appear in the response — they are not reachable through the VapidSource
//     boundary, and VapidPublicView has no field for them.
//
// The package is self-contained: persistence is expressed through the Store
// interface and authorization through the Authorizer interface, so a later
// GORM + Casbin adapter can plug the real `push_queue` table and permission
// lookup without editing this package. Tests run against in-memory doubles
// with synthetic values only; no database, network or real data is involved.
//
// Out of scope for this slice (left to the HTTP adapter or other slices): the
// request-shape validation (PushQueueCreateValidate: title required etc.), the
// page/per_page bounds validation, the webpush.enabled readiness gate on the
// subscribe entry (push_disabled), VAPID key-pair generation
// (POST /admin/config/webpush/vapid-keys, the 01 config domain), and the
// actual push delivery (the dispatch slice).
package webpush

import (
	"errors"
	"time"
)

// Status is the push_queue.status state machine: 0 待推送 → 1 推送中 →
// 2 已完成 / -1 失败. It is the only explicit state machine in the D12 domain
// and matches the dispatch slice's Status values 1:1.
type Status int8

// The four push_queue.status states.
const (
	// StatusPending is 0: 待推送, awaiting claim by push:dispatch-due.
	StatusPending Status = 0
	// StatusSending is 1: 推送中, claimed and being advanced by a PushJob.
	StatusSending Status = 1
	// StatusCompleted is 2: 已完成, cursor exhausted the subscription set.
	StatusCompleted Status = 2
	// StatusFailed is -1: 失败, a batch-level error aborted it.
	StatusFailed Status = -1
)

// String returns a stable name for the status, used only in diagnostics.
func (s Status) String() string {
	switch s {
	case StatusPending:
		return "pending"
	case StatusSending:
		return "sending"
	case StatusCompleted:
		return "completed"
	case StatusFailed:
		return "failed"
	default:
		return "invalid"
	}
}

// Queue is the full `push_queue` row view returned by the admin endpoints,
// mirroring the migration columns
// (database/migrations/20260910000010_create_notify_tables.php) and v11
// PushQueueService::formatRow (all eleven columns).
type Queue struct {
	ID     int64  // push_queue.id (biginteger identity)
	Title  string // push_queue.title
	Body   string // push_queue.body
	URL    string // push_queue.url
	Icon   string // push_queue.icon
	Sent   int64  // push_queue.sent
	Failed int64  // push_queue.failed
	// LastID is the delivery cursor (push_queue.last_id): the id of the last
	// subscription already advanced past. Always 0 on a freshly created batch.
	LastID    int64
	Status    Status
	CreatedAt time.Time // push_queue.created_at
	UpdatedAt time.Time // push_queue.updated_at
}

// PageResult is the admin-list envelope, mirroring v11 adminList's
// {items, total, page, per_page}.
type PageResult struct {
	Items   []Queue
	Total   int64
	Page    int
	PerPage int
}

// Permission is a push.* admin permission point (v11 AdminPermission, mapped to
// a GVA Casbin policy by the 01 admin domain). The admin endpoints check one of
// these before touching the store.
type Permission string

// The two permission points required by this slice's admin endpoints.
const (
	// PermPushCreate authorizes POST /admin/push-queues (AdminCreate).
	PermPushCreate Permission = "push.create"
	// PermPushRead authorizes GET /admin/push-queues and
	// GET /admin/push-queues/{id} (AdminList/AdminShow).
	PermPushRead Permission = "push.read"
)

// Service-level sentinel errors, mapped from the v11 HTTP contract so the
// adapter can translate them 1:1.
var (
	// ErrForbidden corresponds to v11 `forbidden` (403): the acting admin lacks
	// the required push.* permission. It is returned before any sensitive
	// Store read or write.
	ErrForbidden = errors.New("webpush: forbidden")
	// ErrNotFound corresponds to v11 `not_found` (404): an unknown push_queue id.
	ErrNotFound = errors.New("webpush: not_found")
)

// Code returns the v11 machine code for err ("forbidden"/"not_found"), or ""
// when err is not one of this package's sentinels. It is the cheap assertion
// hook for tests and HTTP adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrForbidden):
		return "forbidden"
	case errors.Is(err, ErrNotFound):
		return "not_found"
	default:
		return ""
	}
}

// HTTPStatus returns the v11 HTTP status for err (403/404), or 0 when err is
// not one of this package's sentinels.
func HTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrForbidden):
		return 403
	case errors.Is(err, ErrNotFound):
		return 404
	default:
		return 0
	}
}
