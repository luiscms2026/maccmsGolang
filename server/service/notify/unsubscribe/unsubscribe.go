// Package unsubscribe implements the D12 notification slice for Web Push
// unsubscribe (退订状态与幂等行为): DELETE /api/push/subscribe deletes the
// (user_id, endpoint) subscription and is idempotent — a missing row is still
// success, never an error. It mirrors v11 PushSubscriptionService::unsubscribe
// (app/common/service/webpush/PushSubscriptionService.php) and the controller
// Push::unsubscribe (app/api/controller/Push.php).
//
// Core facts reproduced from v11:
//
//   - The unsubscribe route is `DELETE /api/push/subscribe`; it is not rate
//     limited (only subscribe is) and does not require login. The owner is the
//     resolved request user, or 0 for an anonymous/guest subscription
//     (user_id=0 is a valid owner, not a placeholder).
//   - The service deletes the row matching exactly `user_id = ? AND
//     endpoint = ?`. It never looks the row up first and never distinguishes
//     "existed" from "did not exist": both return success (204 No Content).
//     Repeating or racing the delete is therefore a safe no-op.
//   - There is no endpoint shape validation in the service — the endpoint
//     require|url|max:512 check lives in PushUnsubscribeValidate and is the
//     HTTP adapter's job, exactly as in v11. An empty or arbitrary endpoint
//     simply deletes nothing and still succeeds.
//
// The package is self-contained: persistence is expressed through the Store
// interface so a later GORM adapter can plug the `push_subscription` table
// without editing this package. Tests run against an in-memory store with
// synthetic values only; no database, cache, network or real data is involved.
//
// Out of scope for this slice (left to the HTTP adapter or other slices): the
// endpoint request-shape validation (PushUnsubscribeValidate), the subscribe
// upsert/dedup path and its uk_user_endpoint uniqueness (the subscription
// slice), the mail token unsubscribe (MailService::unsubscribe, a separate mail
// slice), and the per-user MAX_PER_USER eviction applied on subscribe.
package unsubscribe

import "context"

// Subscription is the minimal `push_subscription` row view needed by the
// unsubscribe slice: the composite key (user_id, endpoint) the delete matches
// on. user_id=0 is the anonymous/guest owner.
type Subscription struct {
	// UserID is push_subscription.user_id: 0 marks an anonymous (guest)
	// subscription, >0 a member's own subscription.
	UserID int64
	// Endpoint is push_subscription.endpoint (the full string, up to 512 bytes).
	Endpoint string
}

// Store is the persistence boundary for the unsubscribe slice. A GORM adapter
// implements it in production; MemoryStore backs tests and local dev.
type Store interface {
	// Delete removes the subscription with the exact (userID, endpoint) match
	// and returns the number of rows deleted (0 or 1, given the uk_user_endpoint
	// unique index). The endpoint comparison is an exact whole-string match —
	// mirroring v11's `WHERE user_id = ? AND endpoint = ?` — not the 191-byte
	// prefix the unique index truncates to. A miss is not an error: that is the
	// idempotency contract the service relies on.
	Delete(ctx context.Context, userID int64, endpoint string) (int64, error)
}

// Service implements the D12 Web Push unsubscribe slice.
type Service struct {
	store Store
}

// New returns a Service backed by store.
func New(store Store) *Service {
	return &Service{store: store}
}

// Unsubscribe deletes the (userID, endpoint) subscription and returns nil on
// success regardless of whether a row existed — the HTTP adapter maps nil to
// 204 No Content, exactly like v11, so a repeated or racing unsubscribe never
// fails and there is no 404. userID == 0 is the valid anonymous/guest owner.
// A non-nil error is only ever a store failure, which the adapter must map to
// an internal (5xx) response, never 4xx.
func (s *Service) Unsubscribe(ctx context.Context, userID int64, endpoint string) error {
	_, err := s.store.Delete(ctx, userID, endpoint)
	return err
}
