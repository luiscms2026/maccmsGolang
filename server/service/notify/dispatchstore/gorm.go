// Package dispatchstore provides the production GORM adapters for the D12 Web
// Push persistence boundaries. One GormStore implements both dispatch.Repository
// (the `push_queue`/`push_subscription` cursor-replay slice) and webpush.Store
// (the `push_queue` admin batch-management slice), so the integrator wires a
// single *gorm.DB to every push slice without the service packages depending on
// any ORM.
//
// The schema is owned by migrations
// (database/migrations/20260910000010_create_notify_tables.php), not here: the
// model structs below only map columns for reads/writes and this package never
// AutoMigrates. The regression tests exercise the adapter against an inline
// SQLite DDL that mirrors that migration's column shapes (bigint id identity,
// push_queue status/counter/cursor/created_at/updated_at columns, and the
// push_subscription id/user_id/endpoint/p256dh/auth columns dispatch reads).
//
// The v11 SQL semantics are reproduced exactly:
//
//   - AdvanceCursor is the v11 PushJob.php:212 optimistic-lock UPDATE
//     (`WHERE id=? AND status=1 AND last_id=<before>`); 0 rows affected means a
//     concurrent/replayed execution already advanced the cursor, so the service
//     stops and never double-counts sent/failed.
//   - ClaimQueue / ResetStuck are conditional UPDATEs guarded by status, so a
//     concurrent run cannot double-claim and the watchdog only resets stale
//     in-flight rows (status=1, updated_at older than the threshold) back to
//     pending — a reset is never a claim.
//   - DeleteSubscription is a physical DELETE of an unreachable row (404/410 or
//     blocked/malformed payload), which must not linger for the next batch.
//   - Create (webpush.Store) inserts exactly one push_queue row with status=0
//     (pending), sent=failed=last_id=0 and the service-assembled timestamps,
//     persisted verbatim. It only writes — no network I/O.
//   - List orders by id DESC with offset/limit and returns the total count
//     before pagination; Find returns a defensive copy or found=false.
//
// Datetime handling: created_at/updated_at are written as the v11 naive literal
// date('Y-m-d H:i:s') rendered in UTC (the canonical location adopted by the
// notify/msgstore/notifystore/unreadstore adapters) and read back by accepting
// both that literal and the RFC3339/RFC3339Nano text database/sql produces when
// the production parseTime=true MySQL dialector scans a DATETIME into a string
// column. The ResetStuck watchdog compares updated_at lexicographically against
// the threshold rendered in the same fixed-width layout, which is
// order-preserving for chronology.
package dispatchstore

import (
	"context"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/dispatch"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/webpush"
	"gorm.io/gorm"
)

// timeLayout is the `push_queue.created_at`/`updated_at` datetime format used by
// the v11 migration ("Y-m-d H:i:s"), the same layout notify/message.TimeLayout
// pins. It is stored as TEXT (SQLite) / DATETIME (MySQL) and compared
// lexicographically in ResetStuck, which is order-preserving for this
// fixed-width zero-padded form.
const timeLayout = "2006-01-02 15:04:05"

// GormStore adapts dispatch.Repository and webpush.Store to a *gorm.DB over the
// v11 `push_queue` and `push_subscription` tables. The schema is owned by
// migrations, not here.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db. db must reach the v11
// `push_queue` and `push_subscription` tables in the same database; the
// migration layer owns creating them.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

// Compile-time assertions that one GormStore satisfies both boundaries.
var (
	_ dispatch.Repository = (*GormStore)(nil)
	_ webpush.Store       = (*GormStore)(nil)
)

// ——— column maps (read/write only; the schema is owned by migrations) ———

// pushQueueRow maps the v11 push_queue table. created_at/updated_at are string
// columns (not time.Time) so GORM never auto-fills timestamps on Create and the
// adapter controls the exact literal written; the field names are kept
// CreatedAt/UpdatedAt only for readability and are treated as plain columns
// (their type is string, so GORM's time-based auto-timestamp convention does not
// apply).
type pushQueueRow struct {
	ID        int64  `gorm:"column:id;primaryKey;autoIncrement"`
	Title     string `gorm:"column:title"`
	Body      string `gorm:"column:body"`
	URL       string `gorm:"column:url"`
	Icon      string `gorm:"column:icon"`
	Sent      int64  `gorm:"column:sent"`
	Failed    int64  `gorm:"column:failed"`
	LastID    int64  `gorm:"column:last_id"`
	Status    int8   `gorm:"column:status"`
	CreatedAt string `gorm:"column:created_at"`
	UpdatedAt string `gorm:"column:updated_at"`
}

// TableName returns the v11 push_queue table name.
func (pushQueueRow) TableName() string { return "push_queue" }

// pushSubscriptionRow maps the `push_subscription` columns the dispatch slice
// reads (id/user_id/endpoint/p256dh/auth) and deletes (by id). user_agent and
// the timestamps are intentionally omitted because SendBatch/ClaimDue never read
// or write them; they remain owned by the subscription slice and its migration.
type pushSubscriptionRow struct {
	ID       int64  `gorm:"column:id;primaryKey;autoIncrement"`
	UserID   int64  `gorm:"column:user_id"`
	Endpoint string `gorm:"column:endpoint"`
	P256DH   string `gorm:"column:p256dh"`
	Auth     string `gorm:"column:auth"`
}

// TableName returns the v11 push_subscription table name.
func (pushSubscriptionRow) TableName() string { return "push_subscription" }

// ——— dispatch.Repository ———

// FindQueue implements dispatch.Repository: return the queue row by id, or
// found=false when missing.
func (s *GormStore) FindQueue(ctx context.Context, id int64) (*dispatch.Queue, bool, error) {
	var row pushQueueRow
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &dispatch.Queue{
		ID:        row.ID,
		Title:     row.Title,
		Body:      row.Body,
		URL:       row.URL,
		Icon:      row.Icon,
		Sent:      row.Sent,
		Failed:    row.Failed,
		LastID:    row.LastID,
		Status:    dispatch.Status(row.Status),
		UpdatedAt: parseTimeText(row.UpdatedAt),
	}, true, nil
}

// NextSubscription implements dispatch.Repository: the id-ascending cursor scan
// `WHERE id > last_id ORDER BY id ASC LIMIT 1`, or found=false when exhausted.
func (s *GormStore) NextSubscription(ctx context.Context, lastID int64) (*dispatch.Subscription, bool, error) {
	var row pushSubscriptionRow
	err := s.db.WithContext(ctx).
		Where("id > ?", lastID).
		Order("id ASC").
		Limit(1).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &dispatch.Subscription{
		ID:       row.ID,
		UserID:   row.UserID,
		Endpoint: row.Endpoint,
		P256DH:   row.P256DH,
		Auth:     row.Auth,
	}, true, nil
}

// DeleteSubscription implements dispatch.Repository (404/410 or blocked/
// malformed payload — the unreachable row must not linger for the next batch).
func (s *GormStore) DeleteSubscription(ctx context.Context, id int64) error {
	return s.db.WithContext(ctx).Where("id = ?", id).Delete(&pushSubscriptionRow{}).Error
}

// AdvanceCursor implements dispatch.Repository as the v11 PushJob.php:212
// optimistic-lock UPDATE: only the row still at status=1 with the expected
// last_id advances (last_id=subID, sent += sent, failed += failed, updated_at
// stamped); rows-affected 0 signals a concurrent/replayed advance.
func (s *GormStore) AdvanceCursor(ctx context.Context, id, before, subID, sent, failed int64, now time.Time) (int64, error) {
	res := s.db.WithContext(ctx).Exec(
		`UPDATE push_queue
		 SET last_id = ?, sent = sent + ?, failed = failed + ?, updated_at = ?
		 WHERE id = ? AND status = ? AND last_id = ?`,
		subID, sent, failed, timeText(now), id, int8(dispatch.StatusSending), before,
	)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// CompleteQueue implements dispatch.Repository (status=1 + expected last_id ->
// status=2).
func (s *GormStore) CompleteQueue(ctx context.Context, id, lastID int64, now time.Time) (int64, error) {
	res := s.db.WithContext(ctx).Exec(
		`UPDATE push_queue SET status = ?, updated_at = ?
		 WHERE id = ? AND status = ? AND last_id = ?`,
		int8(dispatch.StatusCompleted), timeText(now), id, int8(dispatch.StatusSending), lastID,
	)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// FailQueue implements dispatch.Repository (status=1 -> status=-1, the v11
// batch-level fire() catch).
func (s *GormStore) FailQueue(ctx context.Context, id int64, now time.Time) (int64, error) {
	res := s.db.WithContext(ctx).Exec(
		`UPDATE push_queue SET status = ?, updated_at = ?
		 WHERE id = ? AND status = ?`,
		int8(dispatch.StatusFailed), timeText(now), id, int8(dispatch.StatusSending),
	)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// ListPending implements dispatch.Repository (status=0 ordered by id ascending,
// limited).
func (s *GormStore) ListPending(ctx context.Context, limit int) ([]int64, error) {
	var ids []int64
	err := s.db.WithContext(ctx).
		Raw(`SELECT id FROM push_queue WHERE status = ? ORDER BY id ASC LIMIT ?`,
			int8(dispatch.StatusPending), limit).
		Scan(&ids).Error
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// ClaimQueue implements dispatch.Repository (status=0 -> status=1, guarded so a
// concurrent run cannot double-claim).
func (s *GormStore) ClaimQueue(ctx context.Context, id int64, now time.Time) (int64, error) {
	res := s.db.WithContext(ctx).Exec(
		`UPDATE push_queue SET status = ?, updated_at = ?
		 WHERE id = ? AND status = ?`,
		int8(dispatch.StatusSending), timeText(now), id, int8(dispatch.StatusPending),
	)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// ResetStuck implements dispatch.Repository (status=1 and stale updated_at ->
// status=0; a reset is not a claim). The comparison is `updated_at < ?` rendered
// in the fixed-width layout, order-preserving for chronology.
func (s *GormStore) ResetStuck(ctx context.Context, threshold, now time.Time) (int64, error) {
	res := s.db.WithContext(ctx).Exec(
		`UPDATE push_queue SET status = ?, updated_at = ?
		 WHERE status = ? AND updated_at < ?`,
		int8(dispatch.StatusPending), timeText(now), int8(dispatch.StatusSending), timeText(threshold),
	)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// ——— webpush.Store ———

// Create implements webpush.Store: insert exactly one push_queue row and return
// its new id. The service assembles the full row (status=StatusPending,
// sent=failed=last_id=0, timestamps stamped); the store persists those values
// verbatim and never derives or alters them. This write performs no network I/O.
func (s *GormStore) Create(ctx context.Context, q webpush.Queue) (int64, error) {
	row := pushQueueRow{
		Title:     q.Title,
		Body:      q.Body,
		URL:       q.URL,
		Icon:      q.Icon,
		Sent:      q.Sent,
		Failed:    q.Failed,
		LastID:    q.LastID,
		Status:    int8(q.Status),
		CreatedAt: timeText(q.CreatedAt),
		UpdatedAt: timeText(q.UpdatedAt),
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return 0, err
	}
	return row.ID, nil
}

// List implements webpush.Store: push_queue rows ordered by id DESC with
// offset/limit pagination, plus the total count before pagination.
func (s *GormStore) List(ctx context.Context, offset, limit int) ([]webpush.Queue, int64, error) {
	var total int64
	if err := s.db.WithContext(ctx).Model(&pushQueueRow{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []pushQueueRow
	if err := s.db.WithContext(ctx).
		Order("id DESC").
		Offset(offset).
		Limit(limit).
		Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	out := make([]webpush.Queue, 0, len(rows))
	for _, r := range rows {
		out = append(out, rowToWebpushQueue(r))
	}
	return out, total, nil
}

// Find implements webpush.Store: return the row by id, or found=false when it
// does not exist.
func (s *GormStore) Find(ctx context.Context, id int64) (*webpush.Queue, bool, error) {
	var row pushQueueRow
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	q := rowToWebpushQueue(row)
	return &q, true, nil
}

// ——— helpers ———

// rowToWebpushQueue renders one push_queue row into a webpush.Queue.
func rowToWebpushQueue(r pushQueueRow) webpush.Queue {
	return webpush.Queue{
		ID:        r.ID,
		Title:     r.Title,
		Body:      r.Body,
		URL:       r.URL,
		Icon:      r.Icon,
		Sent:      r.Sent,
		Failed:    r.Failed,
		LastID:    r.LastID,
		Status:    webpush.Status(r.Status),
		CreatedAt: parseTimeText(r.CreatedAt),
		UpdatedAt: parseTimeText(r.UpdatedAt),
	}
}

// timeText renders a time as the v11 datetime literal in UTC, for writing and
// for the ResetStuck lexicographic threshold comparison.
func timeText(t time.Time) string {
	return t.UTC().Format(timeLayout)
}

// parseTimeText parses one datetime value read from the store. It accepts the
// v11 'Y-m-d H:i:s' literal (the SQLite regression schema and parseTime=false
// MySQL read return that text) and the RFC3339/RFC3339Nano text database/sql
// produces when the production parseTime=true MySQL dialector scans a DATETIME
// into a string column, always normalized to UTC. A blank or unparseable value
// yields the zero time.
func parseTimeText(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{timeLayout, time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}
