// Package substore provides the production GORM adapter for the D12 Web Push
// subscription / unsubscribe persistence boundaries. A single GormStore
// implements both subscription.Store and unsubscribe.Store against the v11
// `push_subscription` table, so the integrator wires one *gorm.DB to both
// notify slices without either service package depending on an ORM.
//
// The schema is owned by migrations
// (database/migrations/20260910000010_create_notify_tables.php), not here: the
// model struct below only maps columns for reads/writes and this package never
// AutoMigrates. The regression tests exercise the adapter against an inline
// SQLite DDL that mirrors that migration's column shapes and, crucially, the
// uk_user_endpoint(user_id, endpoint(191)) prefix unique index. SQLite has no
// prefix index, so the test DDL models it with an equivalent expression unique
// index on (user_id, substr(endpoint, 1, 191)); both measure the prefix in
// characters, matching MySQL's utf8mb4 column-prefix semantics and the
// subscription package's rune-based endpointKey191.
//
// The v11 SQL semantics are reproduced exactly:
//
//   - Upsert is the v11 `duplicate(['p256dh','auth','user_agent',
//     'updated_at'])->insert()` write: INSERT ... ON DUPLICATE KEY UPDATE on
//     the uk_user_endpoint prefix index, so a repeat (user_id, endpoint) — or
//     two endpoints sharing their first 191 characters — refreshes
//     p256dh/auth/user_agent/updated_at in place and never creates a second
//     row. id/created_at/endpoint are preserved (endpoint is not in the
//     duplicate() update list).
//   - Find is the exact (user_id, endpoint) whole-string match (v11 store()
//     uses this exact look-up for the member-cap decision, independent of the
//     191-prefix unique key).
//   - EvictOldest deletes the n lowest-id rows for a member (MAX_PER_USER cap
//     eviction, oldest first).
//   - Delete (unsubscribe) is the exact `WHERE user_id = ? AND endpoint = ?`
//     delete; a miss returns 0 rows and is not an error — the idempotency
//     contract the unsubscribe slice relies on.
//
// The adapter deliberately does NOT parse or validate endpoints: the
// no-network gate (https scheme + literal-IP SSRF blacklist) lives in the
// subscription entry layer (subscription.assertEndpointAllowed), so the store
// treats the endpoint as an opaque string exactly as the table does.
package substore

import (
	"context"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/subscription"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/unsubscribe"
	"gorm.io/gorm"
)

// timeLayout is the push_subscription created_at/updated_at datetime format
// (PHP date('Y-m-d H:i:s')). It is written in UTC and read back by accepting
// both the literal and the RFC3339/RFC3339Nano text database/sql produces when
// the production parseTime=true MySQL dialector scans a DATETIME into a string
// column.
const timeLayout = "2006-01-02 15:04:05"

// GormStore adapts the subscription and unsubscribe slices to a *gorm.DB. The
// clock (now) is injectable for tests and defaults to time.Now.
type GormStore struct {
	db  *gorm.DB
	now func() time.Time
}

// NewGormStore returns a GormStore backed by db. db must reach the v11
// push_subscription table; the migration layer owns creating it and its
// uk_user_endpoint(user_id, endpoint(191)) prefix unique index.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db, now: time.Now}
}

// Compile-time assertions that one GormStore satisfies both boundaries.
var (
	_ subscription.Store = (*GormStore)(nil)
	_ unsubscribe.Store  = (*GormStore)(nil)
)

// pushSubRow maps the v11 push_subscription table (read/write shape; the
// schema is owned by migrations, not here).
type pushSubRow struct {
	ID        int64  `gorm:"column:id;primaryKey;autoIncrement"`
	UserID    int64  `gorm:"column:user_id"`
	Endpoint  string `gorm:"column:endpoint"`
	P256DH    string `gorm:"column:p256dh"`
	Auth      string `gorm:"column:auth"`
	UserAgent string `gorm:"column:user_agent"`
	CreatedAt string `gorm:"column:created_at"`
	UpdatedAt string `gorm:"column:updated_at"`
}

// TableName returns the v11 push_subscription table name.
func (pushSubRow) TableName() string { return "push_subscription" }

// isSQLite reports whether the backing dialector is SQLite (the test/offline
// adapter), which uses UPSERT (ON CONFLICT) instead of MySQL's ON DUPLICATE
// KEY UPDATE.
func (s *GormStore) isSQLite() bool {
	return s.db.Dialector.Name() == "sqlite"
}

// nowText renders the adapter's current time as the v11 datetime literal in
// UTC, for stamping created_at/updated_at.
func (s *GormStore) nowText() string {
	return s.now().UTC().Format(timeLayout)
}

// ——— subscription.Store ———

// Upsert implements subscription.Store with the v11
// `duplicate(['p256dh','auth','user_agent','updated_at'])->insert()` write: a
// single atomic INSERT ... ON DUPLICATE KEY UPDATE whose conflict detection
// relies solely on the uk_user_endpoint(user_id, endpoint(191)) prefix index,
// so a repeat key refreshes p256dh/auth/user_agent/updated_at in place and
// never creates a second row. id/created_at/endpoint are preserved. The
// returned row is the winning (stored) row read back by the prefix key, and
// created=true when the write inserted a new row (no prior prefix collision).
func (s *GormStore) Upsert(ctx context.Context, sub subscription.Subscription) (*subscription.Subscription, bool, error) {
	_, existed, err := s.findByPrefix(ctx, sub.UserID, sub.Endpoint)
	if err != nil {
		return nil, false, err
	}

	now := s.nowText()
	if s.isSQLite() {
		err = s.db.WithContext(ctx).Exec(
			`INSERT INTO push_subscription (user_id, endpoint, p256dh, auth, user_agent, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT DO UPDATE SET
			   p256dh = excluded.p256dh,
			   auth = excluded.auth,
			   user_agent = excluded.user_agent,
			   updated_at = excluded.updated_at`,
			sub.UserID, sub.Endpoint, sub.P256DH, sub.Auth, sub.UserAgent, now, now,
		).Error
	} else {
		err = s.db.WithContext(ctx).Exec(
			`INSERT INTO push_subscription (user_id, endpoint, p256dh, auth, user_agent, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?) AS incoming
			 ON DUPLICATE KEY UPDATE
			   p256dh = incoming.p256dh,
			   auth = incoming.auth,
			   user_agent = incoming.user_agent,
			   updated_at = incoming.updated_at`,
			sub.UserID, sub.Endpoint, sub.P256DH, sub.Auth, sub.UserAgent, now, now,
		).Error
	}
	if err != nil {
		return nil, false, err
	}

	row, found, err := s.findByPrefix(ctx, sub.UserID, sub.Endpoint)
	if err != nil {
		return nil, false, err
	}
	if !found {
		return nil, false, errors.New("substore: push_subscription upsert produced no row")
	}
	out := toSubscription(*row)
	return &out, !existed, nil
}

// Find implements subscription.Store with the exact whole-string
// (user_id, endpoint) match, independent of the 191-prefix unique key.
func (s *GormStore) Find(ctx context.Context, userID int64, endpoint string) (*subscription.Subscription, bool, error) {
	var row pushSubRow
	err := s.db.WithContext(ctx).
		Where("user_id = ? AND endpoint = ?", userID, endpoint).
		Take(&row).Error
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
func (s *GormStore) CountByUser(ctx context.Context, userID int64) (int, error) {
	var n int64
	err := s.db.WithContext(ctx).
		Model(&pushSubRow{}).
		Where("user_id = ?", userID).
		Count(&n).Error
	return int(n), err
}

// EvictOldest implements subscription.Store, removing the n lowest-id rows for
// userID (the member-cap eviction deletes the oldest subscriptions first). It
// removes at most n rows.
func (s *GormStore) EvictOldest(ctx context.Context, userID int64, n int) (int, error) {
	if n <= 0 {
		return 0, nil
	}
	var ids []int64
	if err := s.db.WithContext(ctx).
		Model(&pushSubRow{}).
		Select("id").
		Where("user_id = ?", userID).
		Order("id ASC").
		Limit(n).
		Pluck("id", &ids).Error; err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	res := s.db.WithContext(ctx).Where("id IN ?", ids).Delete(&pushSubRow{})
	return int(res.RowsAffected), res.Error
}

// ——— unsubscribe.Store ———

// Delete implements unsubscribe.Store: the exact `WHERE user_id = ? AND
// endpoint = ?` whole-string delete. A miss deletes 0 rows and is not an error
// (the idempotency contract), and the user_id scope isolates members from each
// other and from the anonymous owner (user_id=0).
func (s *GormStore) Delete(ctx context.Context, userID int64, endpoint string) (int64, error) {
	res := s.db.WithContext(ctx).
		Where("user_id = ? AND endpoint = ?", userID, endpoint).
		Delete(&pushSubRow{})
	return res.RowsAffected, res.Error
}

// ——— helpers ———

// findByPrefix returns the row matching the (user_id, endpoint(191)) prefix
// unique key. The prefix comparison is pushed to SQL (substr(endpoint, 1, 191)
// counts characters in both SQLite and MySQL, matching the index semantics),
// so the winning row is found even when its stored endpoint differs from the
// input endpoint in the full string (the 191-prefix collision case).
func (s *GormStore) findByPrefix(ctx context.Context, userID int64, endpoint string) (*pushSubRow, bool, error) {
	var row pushSubRow
	err := s.db.WithContext(ctx).
		Where("user_id = ? AND substr(endpoint, 1, ?) = substr(?, 1, ?)",
			userID, subscription.EndpointKeyLen, endpoint, subscription.EndpointKeyLen).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &row, true, nil
}

// toSubscription converts a stored row (string-shaped datetimes) into the
// subscription.Subscription shape (time.Time datetimes).
func toSubscription(row pushSubRow) subscription.Subscription {
	return subscription.Subscription{
		ID:        row.ID,
		UserID:    row.UserID,
		Endpoint:  row.Endpoint,
		P256DH:    row.P256DH,
		Auth:      row.Auth,
		UserAgent: row.UserAgent,
		CreatedAt: parseTimeText(row.CreatedAt),
		UpdatedAt: parseTimeText(row.UpdatedAt),
	}
}

// parseTimeText converts a stored datetime value back to time.Time. It accepts
// the v11 'Y-m-d H:i:s' literal (SQLite regression schema and parseTime=false
// MySQL) and the RFC3339/RFC3339Nano text database/sql produces when the
// production parseTime=true MySQL dialector scans a DATETIME into a string
// column. A blank or unparseable value yields the zero time.Time.
func parseTimeText(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	if t, err := time.Parse(timeLayout, s); err == nil {
		return t
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}
