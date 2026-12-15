package w6t34

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/dispatch"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// errVapid is the synthetic batch-level configuration failure (misconfigured
// VAPID), standing in for Sender.AssertConfigured's error.
var errVapid = errors.New("config.webpush 未配置 VAPID 密钥")

// fixture aggregates the real dispatch.Dispatch over a GormRepo and a
// fakeSender, plus the *gorm.DB for seeding and SQL-level assertions.
type fixture struct {
	svc    *dispatch.Dispatch
	sender *fakeSender
	db     *gorm.DB
}

// newFixture opens a temp-file SQLite database, creates the `push_queue` and
// `push_subscription` tables (only the columns dispatch reads/writes), and
// wires the real dispatch.Dispatch over GormRepo + fakeSender — the
// cross-package path an integrator uses. `_txlock=immediate` acquires the write
// lock at BEGIN and busy_timeout makes concurrent transactions wait. All data
// is synthetic; the file lives in t.TempDir() and is removed automatically.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "w6t34.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)

	for _, stmt := range []string{
		`CREATE TABLE push_queue (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			title TEXT NOT NULL DEFAULT '',
			body TEXT NOT NULL DEFAULT '',
			url TEXT NOT NULL DEFAULT '',
			icon TEXT NOT NULL DEFAULT '',
			sent INTEGER NOT NULL DEFAULT 0,
			failed INTEGER NOT NULL DEFAULT 0,
			last_id INTEGER NOT NULL DEFAULT 0,
			status INTEGER NOT NULL DEFAULT 0,
			updated_at TEXT
		)`,
		`CREATE TABLE push_subscription (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL DEFAULT 0,
			endpoint TEXT NOT NULL DEFAULT '',
			p256dh TEXT NOT NULL DEFAULT '',
			auth TEXT NOT NULL DEFAULT ''
		)`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}

	sender := newFakeSender()
	return &fixture{
		svc:    dispatch.New(NewGormRepo(db), sender),
		sender: sender,
		db:     db,
	}
}

// seedQueue inserts a synthetic pending/sending queue row with a default
// timestamp and returns its assigned id.
func (f *fixture) seedQueue(t *testing.T, status dispatch.Status, lastID int64) int64 {
	return f.seedQueueAt(t, status, lastID, time.Now())
}

// seedQueueAt inserts a synthetic queue row with an explicit updated_at, used
// by the watchdog test to place a row in the stale window.
func (f *fixture) seedQueueAt(t *testing.T, status dispatch.Status, lastID int64, updatedAt time.Time) int64 {
	t.Helper()
	res := f.db.Exec(
		`INSERT INTO push_queue (title, body, url, icon, sent, failed, last_id, status, updated_at)
		 VALUES (?, ?, ?, ?, 0, 0, ?, ?, ?)`,
		"title", "body", "/url", "/icon", lastID, int8(status), dt(updatedAt),
	)
	if res.Error != nil {
		t.Fatalf("seed queue(status=%v): %v", status, res.Error)
	}
	var id int64
	if err := f.db.Raw(`SELECT MAX(id) FROM push_queue`).Scan(&id).Error; err != nil {
		t.Fatalf("read queue id: %v", err)
	}
	return id
}

// seedSub inserts a synthetic subscription row and returns its assigned id.
func (f *fixture) seedSub(t *testing.T, userID int64, endpoint string) int64 {
	t.Helper()
	res := f.db.Exec(
		`INSERT INTO push_subscription (user_id, endpoint, p256dh, auth) VALUES (?, ?, ?, ?)`,
		userID, endpoint, "p256dh", "auth",
	)
	if res.Error != nil {
		t.Fatalf("seed sub %q: %v", endpoint, res.Error)
	}
	var id int64
	if err := f.db.Raw(`SELECT MAX(id) FROM push_subscription`).Scan(&id).Error; err != nil {
		t.Fatalf("read sub id: %v", err)
	}
	return id
}

// queue re-reads a push_queue row fresh from SQL (the persisted state the
// integrator's tables would hold), independent of the service's view.
func (f *fixture) queue(t *testing.T, id int64) queueRow {
	t.Helper()
	var q queueRow
	if err := f.db.Where("id = ?", id).First(&q).Error; err != nil {
		t.Fatalf("read queue %d: %v", id, err)
	}
	return q
}

// subCount returns the number of push_subscription rows.
func (f *fixture) subCount(t *testing.T) int {
	t.Helper()
	var n int64
	if err := f.db.Raw(`SELECT COUNT(*) FROM push_subscription`).Scan(&n).Error; err != nil {
		t.Fatalf("count subs: %v", err)
	}
	return int(n)
}

// subExists reports whether a subscription row is still present.
func (f *fixture) subExists(t *testing.T, id int64) bool {
	t.Helper()
	var n int64
	if err := f.db.Raw(`SELECT COUNT(*) FROM push_subscription WHERE id = ?`, id).Scan(&n).Error; err != nil {
		t.Fatalf("count sub %d: %v", id, err)
	}
	return n > 0
}

// TestGormRepoReplayIdempotentOverSQL is the G05 重放·游标幂等 acceptance pushed
// down to real SQL (v11 PushJobTest.php:229 shape — 3 subscriptions, batch of
// 2, repeated delivery must not re-push): the cursor is re-read from the row on
// every SendBatch, already-advanced subscriptions are skipped, and the sent
// counter is never double-counted.
func TestGormRepoReplayIdempotentOverSQL(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)

	s1 := f.seedSub(t, 0, "https://a.example/p")
	s2 := f.seedSub(t, 0, "https://b.example/p")
	s3 := f.seedSub(t, 0, "https://c.example/p")
	qid := f.seedQueue(t, dispatch.StatusSending, 0)

	// Batch #1 (batch_size=2) covers s1,s2; more remain.
	res, err := f.svc.SendBatch(ctx, qid, 1, 2, now)
	if err != nil {
		t.Fatalf("SendBatch #1: %v", err)
	}
	if res.Outcome != dispatch.OutcomeNextBatch || res.Processed != 2 {
		t.Fatalf("SendBatch #1 = %+v, want OutcomeNextBatch processed=2", res)
	}
	if q := f.queue(t, qid); q.Sent != 2 || q.Failed != 0 || q.LastID != s2 || q.Status != int8(dispatch.StatusSending) {
		t.Fatalf("queue after batch #1 = %+v, want sent=2 failed=0 last_id=%d status=sending", q, s2)
	}

	// Replay of the same job (queue still sending): s1,s2 skipped, only s3
	// remains, then the batch completes.
	res, err = f.svc.SendBatch(ctx, qid, 1, 2, now)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if res.Outcome != dispatch.OutcomeCompleted || res.Processed != 1 {
		t.Fatalf("replay = %+v, want OutcomeCompleted processed=1", res)
	}
	if q := f.queue(t, qid); q.Sent != 3 || q.Failed != 0 || q.LastID != s3 || q.Status != int8(dispatch.StatusCompleted) {
		t.Fatalf("queue after replay = %+v, want sent=3 failed=0 last_id=%d status=completed", q, s3)
	}

	// Replay after completion is dropped and must not mutate counters.
	res, err = f.svc.SendBatch(ctx, qid, 1, 2, now)
	if err != nil {
		t.Fatalf("post-complete replay: %v", err)
	}
	if res.Outcome != dispatch.OutcomeDrop {
		t.Fatalf("post-complete replay = %+v, want OutcomeDrop", res)
	}
	if q := f.queue(t, qid); q.Sent != 3 || q.Failed != 0 {
		t.Fatalf("post-complete replay mutated queue: %+v, want sent=3 failed=0", q)
	}

	// Delivery order: each subscription exactly once, never re-pushed.
	if got, want := f.sender.seenIDs(), []int64{s1, s2, s3}; !reflect.DeepEqual(got, want) {
		t.Fatalf("delivered = %v, want %v (no re-push)", got, want)
	}
}

// TestGormRepoConcurrentCursorPreemptionNoDoubleCount exercises the
// optimistic-lock guard at the SQL level: a concurrent worker advances the
// cursor with its own conditional UPDATE before this execution's AdvanceCursor
// runs; the service must observe rows-affected 0 and stop with
// OutcomeConcurrent, leaving only the concurrent worker's single count.
func TestGormRepoConcurrentCursorPreemptionNoDoubleCount(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)

	s1 := f.seedSub(t, 0, "https://a.example/p")
	_ = f.seedSub(t, 0, "https://b.example/p")
	qid := f.seedQueue(t, dispatch.StatusSending, 0)

	// Simulate another node's PushJob: on the first send, advance the cursor for
	// s1 directly at the SQL level before this execution's own optimistic
	// update (WHERE last_id=0) can win.
	f.sender.onSend = func(sub dispatch.Subscription) {
		if sub.ID != s1 {
			return
		}
		if err := f.db.Exec(
			`UPDATE push_queue SET last_id = ?, sent = sent + 1 WHERE id = ? AND status = ? AND last_id = ?`,
			s1, qid, int8(dispatch.StatusSending), int64(0),
		).Error; err != nil {
			t.Fatalf("concurrent advance: %v", err)
		}
	}

	res, err := f.svc.SendBatch(ctx, qid, 1, 2, now)
	if err != nil {
		t.Fatalf("SendBatch: %v", err)
	}
	if res.Outcome != dispatch.OutcomeConcurrent {
		t.Fatalf("SendBatch = %+v, want OutcomeConcurrent", res)
	}
	// Only the concurrent worker's single count is persisted; this execution
	// must not add a second one.
	if q := f.queue(t, qid); q.Sent != 1 || q.Failed != 0 || q.LastID != s1 || q.Status != int8(dispatch.StatusSending) {
		t.Fatalf("queue = %+v, want sent=1 failed=0 last_id=%d status=sending", q, s1)
	}
}

// TestGormRepoGoneDeletesAndContinues is the G04 故障·批次不卡死 acceptance at
// the SQL level: a 404/410 (ResultGone) deletes the subscription row, counts
// failed+1, and the batch continues to the next subscription without stalling.
func TestGormRepoGoneDeletesAndContinues(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)

	gone := f.seedSub(t, 0, "https://gone.example/p")
	ok := f.seedSub(t, 0, "https://ok.example/p")
	f.sender.byEndpoint["https://gone.example/p"] = dispatch.ResultGone
	qid := f.seedQueue(t, dispatch.StatusSending, 0)

	res, err := f.svc.SendBatch(ctx, qid, 1, 2, now)
	if err != nil {
		t.Fatalf("SendBatch: %v", err)
	}
	if res.Outcome != dispatch.OutcomeNextBatch || res.Processed != 2 {
		t.Fatalf("SendBatch = %+v, want OutcomeNextBatch processed=2", res)
	}
	if f.subExists(t, gone) {
		t.Fatalf("gone subscription %d still present after delivery", gone)
	}
	if !f.subExists(t, ok) {
		t.Fatalf("healthy subscription %d was wrongly deleted", ok)
	}
	if f.subCount(t) != 1 {
		t.Fatalf("subscription rows = %d, want 1 (gone deleted, ok retained)", f.subCount(t))
	}
	if q := f.queue(t, qid); q.Sent != 1 || q.Failed != 1 || q.LastID != ok {
		t.Fatalf("queue = %+v, want sent=1 failed=1 last_id=%d", q, ok)
	}

	// Follow-up finds no more subscriptions and completes the batch.
	res, err = f.svc.SendBatch(ctx, qid, 1, 2, now)
	if err != nil {
		t.Fatalf("follow-up: %v", err)
	}
	if res.Outcome != dispatch.OutcomeCompleted {
		t.Fatalf("follow-up = %+v, want OutcomeCompleted", res)
	}
}

// TestGormRepoWatchdogResetsStuckNotClaim is the G04 watchdog acceptance at the
// SQL level: a status=1 queue whose updated_at is older than the threshold is
// reset back to status=0, a fresh one is untouched, and a reset is not a claim
// (the reset queue stays pending for the next ClaimDue run).
func TestGormRepoWatchdogResetsStuckNotClaim(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)

	stuck := f.seedQueueAt(t, dispatch.StatusSending, 0, now.Add(-2*time.Minute))
	running := f.seedQueueAt(t, dispatch.StatusSending, 0, now.Add(-10*time.Second))

	res, err := f.svc.ClaimDue(ctx, dispatch.ClaimOptions{
		MaxDispatch:  0,
		StuckTimeout: 60 * time.Second,
		Now:          now,
	})
	if err != nil {
		t.Fatalf("ClaimDue: %v", err)
	}
	if res.Reset != 1 {
		t.Fatalf("Reset = %d, want 1", res.Reset)
	}
	if got := f.queue(t, stuck).Status; got != int8(dispatch.StatusPending) {
		t.Fatalf("stuck queue status = %v, want pending", got)
	}
	if got := f.queue(t, running).Status; got != int8(dispatch.StatusSending) {
		t.Fatalf("fresh queue status = %v, want sending (untouched)", got)
	}
	if len(res.Claimed) != 0 {
		t.Fatalf("Claimed = %v, want empty (reset is not a claim)", res.Claimed)
	}
}

// TestGormRepoClaimThenDeliverFullLifecycle wires ClaimDue and SendBatch
// together over real SQL — the full integrator path: claim advances status
// 0->1 under the conditional UPDATE, delivery then walks the cursor, and a
// second claim run picks up the remaining pending queue exactly once.
func TestGormRepoClaimThenDeliverFullLifecycle(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)

	s1 := f.seedSub(t, 0, "https://a.example/p")
	s2 := f.seedSub(t, 0, "https://b.example/p")
	q1 := f.seedQueue(t, dispatch.StatusPending, 0)
	q2 := f.seedQueue(t, dispatch.StatusPending, 0)

	// Claim #1: only q1 (ascending id, limit 1), q2 stays pending.
	res, err := f.svc.ClaimDue(ctx, dispatch.ClaimOptions{MaxDispatch: 1, StuckTimeout: 60 * time.Second, Now: now})
	if err != nil {
		t.Fatalf("ClaimDue #1: %v", err)
	}
	if !reflect.DeepEqual(res.Claimed, []int64{q1}) {
		t.Fatalf("ClaimDue #1 claimed = %v, want [%d]", res.Claimed, q1)
	}
	if got := f.queue(t, q1).Status; got != int8(dispatch.StatusSending) {
		t.Fatalf("q1 status = %v, want sending", got)
	}
	if got := f.queue(t, q2).Status; got != int8(dispatch.StatusPending) {
		t.Fatalf("q2 status = %v, want pending", got)
	}

	// Deliver q1 across its two subscriptions in one batch (batch_size=3 > 2),
	// completing it.
	res2, err := f.svc.SendBatch(ctx, q1, 1, 3, now)
	if err != nil {
		t.Fatalf("SendBatch(q1): %v", err)
	}
	if res2.Outcome != dispatch.OutcomeCompleted || res2.Processed != 2 {
		t.Fatalf("SendBatch(q1) = %+v, want OutcomeCompleted processed=2", res2)
	}
	if q := f.queue(t, q1); q.Status != int8(dispatch.StatusCompleted) || q.Sent != 2 || q.LastID != s2 {
		t.Fatalf("q1 = %+v, want status=completed sent=2 last_id=%d", q, s2)
	}
	if got, want := f.sender.seenIDs(), []int64{s1, s2}; !reflect.DeepEqual(got, want) {
		t.Fatalf("delivered = %v, want %v", got, want)
	}

	// Claim #2 picks up only q2 (q1 is completed, not pending).
	res, err = f.svc.ClaimDue(ctx, dispatch.ClaimOptions{MaxDispatch: 1, StuckTimeout: 60 * time.Second, Now: now})
	if err != nil {
		t.Fatalf("ClaimDue #2: %v", err)
	}
	if !reflect.DeepEqual(res.Claimed, []int64{q2}) {
		t.Fatalf("ClaimDue #2 claimed = %v, want [%d]", res.Claimed, q2)
	}
}

// TestGormRepoBatchFailureMarksFailedWithoutDeleting exercises the FailQueue
// SQL path and the wave-5 P0 返工 at the SQL layer: a batch-level config error
// marks the queue status=-1 and must never delete healthy subscriptions.
func TestGormRepoBatchFailureMarksFailedWithoutDeleting(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)

	s1 := f.seedSub(t, 0, "https://a.example/p")
	_ = f.seedSub(t, 0, "https://b.example/p")
	qid := f.seedQueue(t, dispatch.StatusSending, 0)
	f.sender.configErr = errVapid

	res, err := f.svc.SendBatch(ctx, qid, 1, 2, now)
	if !errors.Is(err, errVapid) {
		t.Fatalf("SendBatch err = %v, want the batch-level config error", err)
	}
	if res.Outcome != dispatch.OutcomeFailed {
		t.Fatalf("SendBatch = %+v, want OutcomeFailed", res)
	}
	if q := f.queue(t, qid); q.Status != int8(dispatch.StatusFailed) {
		t.Fatalf("queue status = %v, want failed(-1)", q.Status)
	}
	// The misconfigured batch must NOT have deleted the healthy subscription.
	if !f.subExists(t, s1) || f.subCount(t) != 2 {
		t.Fatalf("healthy subscription deleted on batch-level error (subs=%d)", f.subCount(t))
	}
}
