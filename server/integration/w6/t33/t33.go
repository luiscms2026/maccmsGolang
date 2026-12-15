// Package t33 is the wave-6 integration slice for the D12 Web Push
// subscription dedup module. It wires the read-only service
// service/notify/subscription to a real SQL persistence layer and pins the
// dedup rules across the package boundary: the service owns the rule (the
// no-network endpoint gate, the member-cap eviction and the Store contract),
// while this slice supplies the SQLStore fixture — a subscription.Store over
// the push_subscription table whose uk_user_endpoint(user_id, endpoint(191))
// unique index enforces the dedup, exactly as MySQL's ON DUPLICATE KEY UPDATE
// on that prefix index would.
//
// SQLite has no prefix index (endpoint(191)), so the fixture materializes the
// same projection as an endpoint_key column and a unique index on
// (user_id, endpoint_key). The projection is character-based (runes), matching
// the MySQL utf8mb4 prefix-index semantics and subscription.EndpointKeyLen.
// This is a test/local fixture only; the production GORM adapter is the
// integrator's responsibility.
package t33

import (
	"context"
	"time"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/subscription"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// pushSubRow is the GORM row shape of push_subscription. endpoint_key is the
// 191-character projection of endpoint that the unique index keys on (see the
// package comment).
type pushSubRow struct {
	ID          int64     `gorm:"column:id;primaryKey;autoIncrement"`
	UserID      int64     `gorm:"column:user_id"`
	Endpoint    string    `gorm:"column:endpoint"`
	EndpointKey string    `gorm:"column:endpoint_key"`
	P256DH      string    `gorm:"column:p256dh"`
	Auth        string    `gorm:"column:auth"`
	UserAgent   string    `gorm:"column:user_agent"`
	CreatedAt   time.Time `gorm:"column:created_at"`
	UpdatedAt   time.Time `gorm:"column:updated_at"`
}

// TableName pins the row to v11's push_subscription table name.
func (pushSubRow) TableName() string { return "push_subscription" }

// endpointKey191 returns the first subscription.EndpointKeyLen runes of
// endpoint — the uk_user_endpoint(user_id, endpoint(191)) projection. It is
// local to the adapter because the service keeps that projection unexported;
// it is character-based to match the MySQL utf8mb4 prefix index.
func endpointKey191(endpoint string) string {
	if utf8.RuneCountInString(endpoint) <= subscription.EndpointKeyLen {
		return endpoint
	}
	return string([]rune(endpoint)[:subscription.EndpointKeyLen])
}

// CreateTable creates the push_subscription table and its unique index. It is
// intended for isolated test/local databases only.
func CreateTable(db *gorm.DB) error {
	if err := db.Exec(`
		CREATE TABLE IF NOT EXISTS push_subscription (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL,
			endpoint TEXT NOT NULL,
			endpoint_key TEXT NOT NULL,
			p256dh TEXT NOT NULL DEFAULT '',
			auth TEXT NOT NULL DEFAULT '',
			user_agent TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL
		)`).Error; err != nil {
		return err
	}
	return db.Exec(
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_user_endpoint ON push_subscription(user_id, endpoint_key)`,
	).Error
}

// SQLStore implements subscription.Store over a real SQL database. Upsert
// relies on the uk_user_endpoint unique index (via ON CONFLICT) so the dedup
// is enforced by the database, not by in-Go bookkeeping.
type SQLStore struct {
	db  *gorm.DB
	now func() time.Time
}

// NewSQLStore wraps db. The caller must have run CreateTable first. now
// defaults to time.Now; tests in this package may override the unexported
// field for deterministic timestamps.
func NewSQLStore(db *gorm.DB) *SQLStore {
	return &SQLStore{db: db, now: time.Now}
}

var _ subscription.Store = (*SQLStore)(nil)

func toSub(r *pushSubRow) *subscription.Subscription {
	return &subscription.Subscription{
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

// Upsert implements subscription.Store. On a (user_id, endpoint_key) unique
// collision it refreshes p256dh/auth/user_agent/updated_at in place and keeps
// id/created_at/endpoint, mirroring v11 duplicate([...])->insert().
func (s *SQLStore) Upsert(ctx context.Context, sub subscription.Subscription) (*subscription.Subscription, bool, error) {
	now := s.now()
	key := endpointKey191(sub.Endpoint)

	var existing pushSubRow
	err := s.db.WithContext(ctx).
		Where("user_id = ? AND endpoint_key = ?", sub.UserID, key).
		First(&existing).Error
	created := false
	switch {
	case err == gorm.ErrRecordNotFound:
		created = true
	case err != nil:
		return nil, false, err
	}

	row := pushSubRow{
		UserID:      sub.UserID,
		Endpoint:    sub.Endpoint,
		EndpointKey: key,
		P256DH:      sub.P256DH,
		Auth:        sub.Auth,
		UserAgent:   sub.UserAgent,
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	err = s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "user_id"}, {Name: "endpoint_key"}},
		DoUpdates: clause.Assignments(map[string]interface{}{
			"p256dh":     sub.P256DH,
			"auth":       sub.Auth,
			"user_agent": sub.UserAgent,
			"updated_at": now,
		}),
	}).Create(&row).Error
	if err != nil {
		return nil, false, err
	}

	var stored pushSubRow
	if err := s.db.WithContext(ctx).
		Where("user_id = ? AND endpoint_key = ?", sub.UserID, key).
		First(&stored).Error; err != nil {
		return nil, false, err
	}
	return toSub(&stored), created, nil
}

// Find implements subscription.Store with the exact (userID, endpoint) match.
func (s *SQLStore) Find(ctx context.Context, userID int64, endpoint string) (*subscription.Subscription, bool, error) {
	var row pushSubRow
	err := s.db.WithContext(ctx).
		Where("user_id = ? AND endpoint = ?", userID, endpoint).
		First(&row).Error
	switch {
	case err == gorm.ErrRecordNotFound:
		return nil, false, nil
	case err != nil:
		return nil, false, err
	}
	return toSub(&row), true, nil
}

// CountByUser implements subscription.Store.
func (s *SQLStore) CountByUser(ctx context.Context, userID int64) (int, error) {
	var n int64
	if err := s.db.WithContext(ctx).Model(&pushSubRow{}).
		Where("user_id = ?", userID).Count(&n).Error; err != nil {
		return 0, err
	}
	return int(n), nil
}

// EvictOldest implements subscription.Store: it deletes the n lowest-id rows
// for userID and returns the number removed.
func (s *SQLStore) EvictOldest(ctx context.Context, userID int64, n int) (int, error) {
	if n <= 0 {
		return 0, nil
	}
	res := s.db.WithContext(ctx).Exec(
		`DELETE FROM push_subscription WHERE id IN (
			SELECT id FROM push_subscription WHERE user_id = ? ORDER BY id ASC LIMIT ?
		)`, userID, n)
	if res.Error != nil {
		return 0, res.Error
	}
	return int(res.RowsAffected), nil
}
