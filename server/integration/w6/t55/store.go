// Package t55 is the D12 cross-module integration slice for Web Push
// unsubscribe (退订状态与幂等行为). It wires the two service slices that share
// the push_subscription table — service/notify/subscription (subscribe upsert
// under uk_user_endpoint) and service/notify/unsubscribe (exact
// (user_id, endpoint) delete) — over one SQLite-backed Store, exercising the
// integration an integrator performs with a single GORM adapter:
//
//   - subscribe (subscription.Service) inserts/refreshes rows under the
//     (user_id, endpoint(191)) unique key, delegating the 191-character prefix
//     truncation to SQLite's substr so it matches MySQL's utf8mb4 endpoint(191)
//     prefix index character-for-character;
//   - unsubscribe (unsubscribe.Service) deletes by the exact whole-string
//     (user_id, endpoint) match and is idempotent: a miss is success, a repeat
//     is a no-op, a store error is the only failure.
//
// No rule is re-modeled here: the subscription dedup/eviction rules stay in
// service/notify/subscription and the delete/idempotency contract stays in
// service/notify/unsubscribe; both are driven as-is over the adapter below.
// The adapter speaks the real push_subscription column shape
// (database/migrations/20260910000010_create_notify_tables.php), so the same
// SQL is portable to MySQL via GORM's dialect.
//
// Out of scope (left to the HTTP adapter and other slices): the endpoint
// request-shape validation (PushUnsubscribeValidate), the subscribe rate limit,
// the vapid public-key endpoint, and the push dispatch/queue machinery.
package t55

import (
	"context"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/subscription"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/unsubscribe"
	"gorm.io/gorm"
)

// endpointKeyExpr is the SQLite projection of the uk_user_endpoint(user_id,
// endpoint(191)) prefix unique index: the first 191 characters of the bound
// endpoint value. SQLite's substr counts characters (code points) for TEXT,
// matching MySQL's utf8mb4 endpoint(191) character prefix. The adapter never
// truncates in Go — the projection is delegated to the database, exactly as
// the real index does.
const endpointKeyExpr = "substr(?, 1, 191)"

// pushSubscription is the GORM scan/write shape for the push_subscription
// columns the subscribe/unsubscribe cross rules touch.
//
// endpoint_key is a STORED generated column (substr(endpoint, 1, 191)) backing
// the unique index; GORM is told to read it only (`->`) and never insert or
// update it, so the value stays owned by the database.
type pushSubscription struct {
	ID          int64     `gorm:"column:id;primaryKey;autoIncrement"`
	UserID      int64     `gorm:"column:user_id;not null;default:0"`
	Endpoint    string    `gorm:"column:endpoint;not null"`
	EndpointKey string    `gorm:"column:endpoint_key;->"`
	P256DH      string    `gorm:"column:p256dh;not null;default:''"`
	Auth        string    `gorm:"column:auth;not null;default:''"`
	UserAgent   string    `gorm:"column:user_agent;not null;default:''"`
	CreatedAt   time.Time `gorm:"column:created_at;autoCreateTime:false"`
	UpdatedAt   time.Time `gorm:"column:updated_at;autoUpdateTime:false"`
}

// TableName pins the model to v11's push_subscription table name.
func (pushSubscription) TableName() string { return "push_subscription" }

// Store is the single-table GORM adapter that satisfies both the subscription
// and unsubscribe persistence contracts over the same push_subscription rows.
// It is the reference wiring an integrator must provide: subscription.Upsert
// honors the (user_id, endpoint(191)) unique key (refresh in place, keeping
// id/created_at/endpoint), while unsubscribe.Delete uses the exact whole-string
// endpoint match — the two contracts deliberately differ, mirroring v11's
// ON DUPLICATE KEY UPDATE (endpoint not in the update list) versus its
// WHERE user_id=? AND endpoint=? delete.
type Store struct {
	db  *gorm.DB
	now func() time.Time
}

// NewStore returns a Store backed by db. Timestamps use time.Now; tests in this
// package may override the unexported now field for determinism.
func NewStore(db *gorm.DB) *Store {
	return &Store{db: db, now: time.Now}
}

// Compile-time assertions that the single adapter satisfies both contracts.
var (
	_ subscription.Store = (*Store)(nil)
	_ unsubscribe.Store  = (*Store)(nil)
)

// Upsert implements subscription.Store: it inserts a new row, or — when the
// (user_id, endpoint(191)) unique key already exists — refreshes
// p256dh/auth/user_agent/updated_at on the existing row and keeps its
// id/created_at/endpoint (endpoint is not in v11's duplicate() update list).
// The key look-up delegates the 191-prefix projection to SQLite.
func (s *Store) Upsert(ctx context.Context, sub subscription.Subscription) (*subscription.Subscription, bool, error) {
	var existing pushSubscription
	err := s.db.WithContext(ctx).
		Where("user_id = ? AND endpoint_key = "+endpointKeyExpr, sub.UserID, sub.Endpoint).
		First(&existing).Error

	now := s.now()
	switch {
	case err == nil:
		updates := map[string]interface{}{
			"p256dh":     sub.P256DH,
			"auth":       sub.Auth,
			"user_agent": sub.UserAgent,
			"updated_at": now,
		}
		if uerr := s.db.WithContext(ctx).Model(&pushSubscription{}).
			Where("id = ?", existing.ID).Updates(updates).Error; uerr != nil {
			return nil, false, uerr
		}
		existing.P256DH = sub.P256DH
		existing.Auth = sub.Auth
		existing.UserAgent = sub.UserAgent
		existing.UpdatedAt = now
		out := toSubscription(existing)
		return &out, false, nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		row := pushSubscription{
			UserID:    sub.UserID,
			Endpoint:  sub.Endpoint,
			P256DH:    sub.P256DH,
			Auth:      sub.Auth,
			UserAgent: sub.UserAgent,
			CreatedAt: now,
			UpdatedAt: now,
		}
		if cerr := s.db.WithContext(ctx).Create(&row).Error; cerr != nil {
			return nil, false, cerr
		}
		out := toSubscription(row)
		return &out, true, nil
	default:
		return nil, false, err
	}
}

// Find implements subscription.Store with the exact (userID, endpoint) match,
// independent of the 191-prefix unique key.
func (s *Store) Find(ctx context.Context, userID int64, endpoint string) (*subscription.Subscription, bool, error) {
	var row pushSubscription
	err := s.db.WithContext(ctx).
		Where("user_id = ? AND endpoint = ?", userID, endpoint).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	out := toSubscription(row)
	return &out, true, nil
}

// CountByUser implements subscription.Store.
func (s *Store) CountByUser(ctx context.Context, userID int64) (int, error) {
	var n int64
	if err := s.db.WithContext(ctx).Model(&pushSubscription{}).
		Where("user_id = ?", userID).Count(&n).Error; err != nil {
		return 0, err
	}
	return int(n), nil
}

// EvictOldest implements subscription.Store: it deletes the n lowest-id rows
// for userID and returns the number actually removed.
func (s *Store) EvictOldest(ctx context.Context, userID int64, n int) (int, error) {
	if n <= 0 {
		return 0, nil
	}
	var ids []int64
	if err := s.db.WithContext(ctx).Model(&pushSubscription{}).
		Where("user_id = ?", userID).Order("id ASC").Limit(n).
		Pluck("id", &ids).Error; err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	res := s.db.WithContext(ctx).Where("id IN ?", ids).Delete(&pushSubscription{})
	if res.Error != nil {
		return 0, res.Error
	}
	return int(res.RowsAffected), nil
}

// Delete implements unsubscribe.Store: it removes the row with the exact
// whole-string (userID, endpoint) match and returns the number deleted (0 or 1
// under the unique key). A miss is not an error — that is the idempotency
// contract the unsubscribe slice relies on.
func (s *Store) Delete(ctx context.Context, userID int64, endpoint string) (int64, error) {
	res := s.db.WithContext(ctx).
		Where("user_id = ? AND endpoint = ?", userID, endpoint).
		Delete(&pushSubscription{})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// toSubscription projects a stored row back to the subscription package's
// value type (dropping the database-owned endpoint_key column).
func toSubscription(r pushSubscription) subscription.Subscription {
	return subscription.Subscription{
		ID:        r.ID,
		UserID:    r.UserID,
		Endpoint:  r.Endpoint,
		P256DH:    r.P256DH,
		Auth:      r.Auth,
		UserAgent: r.UserAgent,
		CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt,
	}
}
