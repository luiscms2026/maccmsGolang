// Package subscription implements the D12 notify slice for Web Push browser
// subscription deduplication: the idempotent write of push_subscription rows
// under the (user_id, endpoint(191)) unique key and the per-member cap
// eviction. It mirrors v11 PushSubscriptionService::subscribe/store
// (app/common/service/webpush/PushSubscriptionService.php).
//
// The dedup rule is the core: a repeat subscribe for the same (user_id,
// endpoint) does not create a second row and does not 500 — the unique index
// uk_user_endpoint(user_id, endpoint(191)) turns the write into an in-place
// refresh of p256dh/auth/user_agent/updated_at, keeping the original id and
// created_at (v11 `duplicate(['p256dh','auth','user_agent','updated_at'])->insert()`,
// store() at line 108). The 191-character prefix of endpoint is part of the
// key, so two endpoints that share their first 191 characters collide too —
// a documented v11 behaviour (migration note), faithfully reproduced here.
//
// The package is self-contained: persistence is expressed through the Store
// interface (a later GORM adapter wires the real table), and the no-network
// endpoint gate (https scheme + literal-IP SSRF blacklist) is a pure function
// in endpoint.go. Tests run against an in-memory store with synthetic values
// only; no database, cache, network or real data is involved.
//
// Out of scope here and left to the integrator: the unsubscribe/delete path
// (the separate unsubscribe slice), the readiness gate
// (config.webpush.enabled + vapid public key -> push_disabled), the per-IP
// subscribe rate limit (SocialRateLimiter domain push_subscribe), the legacy
// v10 subscribe entry (legacySubscribe), vapid public-key exposure, and the
// actual push delivery (the dispatch slice). Those layers wrap this slice in
// the HTTP adapter and map the returned codes 1:1 to responses.
package subscription

import (
	"context"
	"errors"
	"time"
	"unicode/utf8"
)

// Column/behaviour bounds mirroring v11 PushSubscriptionService constants and
// the push_subscription table migration
// (database/migrations/20260910000010_create_notify_tables.php).
const (
	// MaxPerUser mirrors PushSubscriptionService::MAX_PER_USER (line 55, from
	// v10 PushSubscription::MAX_PER_USER): the cap on subscriptions kept for
	// one member. A new subscription for a member already at the cap evicts the
	// oldest row(s) first. Guests (user_id=0) share one id and are not capped.
	MaxPerUser = 10

	// EndpointKeyLen mirrors the uk_user_endpoint unique-index prefix length:
	// the uniqueness key is (user_id, endpoint(191)) — the first 191 characters
	// of endpoint, not the full value. MySQL measures this prefix in characters
	// for the utf8mb4 non-binary column.
	EndpointKeyLen = 191

	// UserAgentColLen mirrors push_subscription.user_agent column width (255);
	// the stored value is truncated to this many characters (v11
	// `mb_substr($userAgent, 0, 255)` in store()).
	UserAgentColLen = 255
)

// Subscription is the minimal view of a push_subscription row needed by the
// dedup rule, mirroring the migration columns.
type Subscription struct {
	ID        int64     // push_subscription.id (biginteger identity)
	UserID    int64     // push_subscription.user_id: 0 = anonymous (guest)
	Endpoint  string    // push_subscription.endpoint (varchar 512)
	P256DH    string    // push_subscription.p256dh (varchar 255)
	Auth      string    // push_subscription.auth (varchar 255)
	UserAgent string    // push_subscription.user_agent (varchar 255)
	CreatedAt time.Time // push_subscription.created_at
	UpdatedAt time.Time // push_subscription.updated_at
}

// Machine codes carried by this package's errors. They match the v11 ErrorCode
// strings so the HTTP adapter can map them 1:1 to status responses.
const (
	// CodePushEndpointBlocked mirrors v11 ErrorCode::PushEndpointBlocked
	// (422): the endpoint scheme is not https, or its host is a literal IP
	// (canonical or one of the non-canonical spellings) that hits the SSRF
	// blacklist.
	CodePushEndpointBlocked = "push_endpoint_blocked"
)

// ErrPushEndpointBlocked is returned by Subscribe when the endpoint fails the
// no-network gate (assertEndpointAllowed). It is returned directly (unwrapped)
// so callers can use errors.Is; Code maps it back to its v11 machine code.
var ErrPushEndpointBlocked = errors.New("subscription: push_endpoint_blocked")

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	if errors.Is(err, ErrPushEndpointBlocked) {
		return CodePushEndpointBlocked
	}
	return ""
}

// Service implements the D12 subscription dedup slice.
type Service struct {
	store Store
}

// New returns a Service backed by store.
func New(store Store) *Service {
	return &Service{store: store}
}

// Subscribe idempotently writes a subscription. The no-network endpoint gate
// runs first (https scheme + literal-IP SSRF blacklist, see endpoint.go), then
// the write is an upsert under the (user_id, endpoint(191)) unique key: an
// existing key refreshes p256dh/auth/user_agent in place (same id and
// created_at, no second row, no 500); a new key inserts a row. A member
// (userID>0) at MaxPerUser subscriptions evicts the oldest row(s) before
// inserting (v11 store() at line 108). The stored user_agent is truncated to
// UserAgentColLen characters.
func (s *Service) Subscribe(ctx context.Context, userID int64, endpoint, p256dh, auth, userAgent string) error {
	if err := assertEndpointAllowed(endpoint); err != nil {
		return err
	}
	return s.storeOne(ctx, userID, endpoint, p256dh, auth, userAgent)
}

// storeOne ports v11 PushSubscriptionService::store(): exact-endpoint look-up,
// member-cap eviction, then the upsert. The eviction only runs for members and
// only when the exact endpoint is not already present (a duplicate-key refresh
// never needs a new slot).
func (s *Service) storeOne(ctx context.Context, userID int64, endpoint, p256dh, auth, userAgent string) error {
	_, found, err := s.store.Find(ctx, userID, endpoint)
	if err != nil {
		return err
	}
	if !found && userID > 0 {
		count, err := s.store.CountByUser(ctx, userID)
		if err != nil {
			return err
		}
		if count >= MaxPerUser {
			if _, err := s.store.EvictOldest(ctx, userID, count-MaxPerUser+1); err != nil {
				return err
			}
		}
	}
	_, _, err = s.store.Upsert(ctx, Subscription{
		UserID:    userID,
		Endpoint:  endpoint,
		P256DH:    p256dh,
		Auth:      auth,
		UserAgent: truncateRunes(userAgent, UserAgentColLen),
	})
	return err
}

// truncateRunes mirrors PHP mb_substr($s, 0, max): it truncates to at most max
// characters (runes), not bytes.
func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}
