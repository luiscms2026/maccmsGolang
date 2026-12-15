// Package w6t34 is the wave-6 cross-package integration slice for the
// dispatch module (12 批次游标重放). It wires the persistence-agnostic
// service/service/notify/dispatch.Dispatch onto a real *gorm.DB adapter over
// the `push_queue`/`push_subscription` tables and drives it through the exact
// call surface an integrator uses (ClaimDue + SendBatch). This closes wave-5
// 待联调 item #1 for dispatch: the GORM Repository adapter whose every
// mutation is a conditional UPDATE returning rows-affected, so the v11
// optimistic-lock cursor semantics (`WHERE id=? AND status=1 AND last_id=<before>`)
// are expressed at the SQL level rather than approximated in memory.
//
// The only production-grade code here is GormRepo. No dispatch rule is
// re-modeled: dispatch.Dispatch owns ClaimDue/SendBatch and their outcome
// classification (sent/gone/retryable/failed, retry backoff, batch-level
// failure); this package owns the SQL mapping and the outbound-channel test
// double. fakeSender is the Web Push transport stand-in required by the D12
// "external channels are test doubles only" rule — it never opens a network
// connection.
//
// Scope / 待联调 (still pending for later slices, not mounted here):
//   - the real Web Push transport (WebPushSender SSRF re-check, aes128gcm
//     encryption, VAPID signing) stays a test double; fakeSender returns
//     synthetic SendResults only.
//   - the notify.push job wrapper (mapping BatchResult.Outcome to
//     delete/release/enqueue-next), the command-handler readiness gate
//     (webpush.enabled + vapid_public_key) and the --batch/--max 1..1000
//     validation are outside this slice.
//   - push_subscription is modeled with only the columns dispatch reads
//     (id/user_id/endpoint/p256dh/auth); user_agent/timestamps and the
//     uk_user_endpoint(user_id, endpoint(191)) unique index are intentionally
//     omitted because SendBatch/ClaimDue never read or write them. push_queue
//     is modeled with exactly the columns dispatch reads/writes, mirroring the
//     migration 20260910000010_create_notify_tables.php shape consumed by
//     dispatch.Queue.
package w6t34

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/dispatch"
	"gorm.io/gorm"
)

// timeLayout is the `push_queue.updated_at` datetime format used by the v11
// migration ("Y-m-d H:i:s"), the same layout readstate.TimeLayout pins. It is
// stored as TEXT and compared lexicographically, which is order-preserving for
// this fixed-width zero-padded form.
const timeLayout = "2006-01-02 15:04:05"

func dt(t time.Time) string { return t.Format(timeLayout) }

func parseDt(s string) time.Time {
	t, _ := time.ParseInLocation(timeLayout, s, time.UTC)
	return t
}

// queueRow is the projection of the `push_queue` columns dispatch reads and
// writes. created_at is omitted because neither ClaimDue nor SendBatch reads
// or writes it.
type queueRow struct {
	ID        int64  `gorm:"column:id;primaryKey;autoIncrement"`
	Title     string `gorm:"column:title"`
	Body      string `gorm:"column:body"`
	URL       string `gorm:"column:url"`
	Icon      string `gorm:"column:icon"`
	Sent      int64  `gorm:"column:sent"`
	Failed    int64  `gorm:"column:failed"`
	LastID    int64  `gorm:"column:last_id"`
	Status    int8   `gorm:"column:status"`
	UpdatedAt string `gorm:"column:updated_at"`
}

// TableName pins the `push_queue` table name.
func (queueRow) TableName() string { return "push_queue" }

// subRow is the projection of the `push_subscription` columns dispatch reads.
type subRow struct {
	ID       int64  `gorm:"column:id;primaryKey;autoIncrement"`
	UserID   int64  `gorm:"column:user_id"`
	Endpoint string `gorm:"column:endpoint"`
	P256DH   string `gorm:"column:p256dh"`
	Auth     string `gorm:"column:auth"`
}

// TableName pins the `push_subscription` table name.
func (subRow) TableName() string { return "push_subscription" }

// GormRepo adapts dispatch.Repository to a *gorm.DB over the real
// `push_queue`/`push_subscription` tables. Every mutation is a conditional
// UPDATE whose rows-affected is the optimistic-lock signal the service
// depends on:
//
//   - AdvanceCursor: UPDATE ... WHERE id=? AND status=1 AND last_id=<before>;
//     0 rows means a concurrent/replayed worker already advanced the cursor
//     (the service then stops and never double-counts).
//   - ClaimQueue: UPDATE ... WHERE id=? AND status=0; 0 rows means another
//     run already claimed the queue.
//   - ResetStuck: UPDATE ... WHERE status=1 AND updated_at<threshold; only
//     stale in-flight queues fall back to pending, never a fresh one.
type GormRepo struct {
	db *gorm.DB
}

// NewGormRepo returns a GormRepo backed by db.
func NewGormRepo(db *gorm.DB) *GormRepo { return &GormRepo{db: db} }

// FindQueue implements dispatch.Repository.
func (r *GormRepo) FindQueue(ctx context.Context, id int64) (*dispatch.Queue, bool, error) {
	var q queueRow
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&q).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &dispatch.Queue{
		ID:        q.ID,
		Title:     q.Title,
		Body:      q.Body,
		URL:       q.URL,
		Icon:      q.Icon,
		Sent:      q.Sent,
		Failed:    q.Failed,
		LastID:    q.LastID,
		Status:    dispatch.Status(q.Status),
		UpdatedAt: parseDt(q.UpdatedAt),
	}, true, nil
}

// NextSubscription implements dispatch.Repository: the id-ascending cursor
// scan `WHERE id > last_id ORDER BY id ASC LIMIT 1`.
func (r *GormRepo) NextSubscription(ctx context.Context, lastID int64) (*dispatch.Subscription, bool, error) {
	var s subRow
	err := r.db.WithContext(ctx).
		Where("id > ?", lastID).
		Order("id ASC").
		Limit(1).
		First(&s).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &dispatch.Subscription{
		ID:       s.ID,
		UserID:   s.UserID,
		Endpoint: s.Endpoint,
		P256DH:   s.P256DH,
		Auth:     s.Auth,
	}, true, nil
}

// DeleteSubscription implements dispatch.Repository (404/410 or blocked/
// malformed payload — the unreachable row must not linger for the next batch).
func (r *GormRepo) DeleteSubscription(ctx context.Context, id int64) error {
	return r.db.WithContext(ctx).Where("id = ?", id).Delete(&subRow{}).Error
}

// AdvanceCursor implements dispatch.Repository as the v11 PushJob.php:212
// optimistic-lock UPDATE: only the row still at status=1 with the expected
// last_id advances; rows-affected 0 signals a concurrent/replayed advance.
func (r *GormRepo) AdvanceCursor(ctx context.Context, id, before, subID, sent, failed int64, now time.Time) (int64, error) {
	res := r.db.WithContext(ctx).Exec(
		`UPDATE push_queue
		 SET last_id = ?, sent = sent + ?, failed = failed + ?, updated_at = ?
		 WHERE id = ? AND status = ? AND last_id = ?`,
		subID, sent, failed, dt(now), id, int8(dispatch.StatusSending), before,
	)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// CompleteQueue implements dispatch.Repository (status=1 + expected last_id ->
// status=2).
func (r *GormRepo) CompleteQueue(ctx context.Context, id, lastID int64, now time.Time) (int64, error) {
	res := r.db.WithContext(ctx).Exec(
		`UPDATE push_queue SET status = ?, updated_at = ?
		 WHERE id = ? AND status = ? AND last_id = ?`,
		int8(dispatch.StatusCompleted), dt(now), id, int8(dispatch.StatusSending), lastID,
	)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// FailQueue implements dispatch.Repository (status=1 -> status=-1, the v11
// batch-level fire() catch).
func (r *GormRepo) FailQueue(ctx context.Context, id int64, now time.Time) (int64, error) {
	res := r.db.WithContext(ctx).Exec(
		`UPDATE push_queue SET status = ?, updated_at = ?
		 WHERE id = ? AND status = ?`,
		int8(dispatch.StatusFailed), dt(now), id, int8(dispatch.StatusSending),
	)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// ListPending implements dispatch.Repository (status=0 ordered by id ascending).
func (r *GormRepo) ListPending(ctx context.Context, limit int) ([]int64, error) {
	var ids []int64
	err := r.db.WithContext(ctx).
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
func (r *GormRepo) ClaimQueue(ctx context.Context, id int64, now time.Time) (int64, error) {
	res := r.db.WithContext(ctx).Exec(
		`UPDATE push_queue SET status = ?, updated_at = ?
		 WHERE id = ? AND status = ?`,
		int8(dispatch.StatusSending), dt(now), id, int8(dispatch.StatusPending),
	)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// ResetStuck implements dispatch.Repository (status=1 and stale updated_at ->
// status=0; a reset is not a claim).
func (r *GormRepo) ResetStuck(ctx context.Context, threshold, now time.Time) (int64, error) {
	res := r.db.WithContext(ctx).Exec(
		`UPDATE push_queue SET status = ?, updated_at = ?
		 WHERE status = ? AND updated_at < ?`,
		int8(dispatch.StatusPending), dt(now), int8(dispatch.StatusSending), dt(threshold),
	)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// fakeSender is the Web Push transport test double: it returns a synthetic
// per-endpoint SendResult (default ResultSent) and records the delivered
// subscription ids in order. It never opens a network connection, per the D12
// "external channels are test doubles only" rule.
type fakeSender struct {
	mu         sync.Mutex
	byEndpoint map[string]dispatch.SendResult
	configErr  error
	seen       []int64
	onSend     func(dispatch.Subscription)
}

func newFakeSender() *fakeSender {
	return &fakeSender{byEndpoint: map[string]dispatch.SendResult{}}
}

// AssertConfigured implements dispatch.Sender: a non-nil error is the
// batch-level VAPID config failure that aborts the whole batch.
func (f *fakeSender) AssertConfigured(_ context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.configErr
}

// Send implements dispatch.Sender. It records the delivery, runs the optional
// onSend hook (used to simulate a concurrent worker advancing the cursor at the
// SQL level), then returns the endpoint's synthetic result (default ResultSent).
func (f *fakeSender) Send(_ context.Context, sub dispatch.Subscription, _ dispatch.Payload) (dispatch.SendResult, error) {
	f.mu.Lock()
	f.seen = append(f.seen, sub.ID)
	hook := f.onSend
	f.mu.Unlock()

	if hook != nil {
		hook(sub)
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if r, ok := f.byEndpoint[sub.Endpoint]; ok {
		return r, nil
	}
	return dispatch.ResultSent, nil
}

// seenIDs returns the delivered subscription ids in order.
func (f *fakeSender) seenIDs() []int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]int64, len(f.seen))
	copy(out, f.seen)
	return out
}
