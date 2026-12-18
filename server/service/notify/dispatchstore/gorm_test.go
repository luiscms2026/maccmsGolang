package dispatchstore

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/dispatch"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/webpush"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// schemaDDL is the minimal synthetic schema for the GormStore regression tests,
// mirroring the v11 migration
// (database/migrations/20260910000010_create_notify_tables.php) column shapes:
// push_queue bigint id identity + status/counter/cursor/created_at/updated_at
// columns, and the push_subscription id/user_id/endpoint/p256dh/auth columns
// dispatch reads. The adapter never AutoMigrates; the schema here is test-owned.
var schemaDDL = []string{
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
		created_at TEXT,
		updated_at TEXT
	)`,
	`CREATE INDEX idx_status ON push_queue (status)`,
	`CREATE TABLE push_subscription (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
		endpoint TEXT NOT NULL DEFAULT '',
		p256dh TEXT NOT NULL DEFAULT '',
		auth TEXT NOT NULL DEFAULT ''
	)`,
}

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "dispatchstore.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	for _, s := range schemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func ctx() context.Context { return context.Background() }

// ——— 夹具 ———

// fixture wires the real dispatch.Dispatch over the production GormStore and a
// fakeSender, plus the *gorm.DB for seeding and SQL-level assertions.
type fixture struct {
	svc    *dispatch.Dispatch
	sender *fakeSender
	db     *gorm.DB
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db := openTestDB(t)
	sender := newFakeSender()
	return &fixture{
		svc:    dispatch.New(NewGormStore(db), sender),
		sender: sender,
		db:     db,
	}
}

func (f *fixture) seedQueueAt(t *testing.T, status dispatch.Status, lastID int64, updatedAt time.Time) int64 {
	t.Helper()
	res := f.db.Exec(
		`INSERT INTO push_queue (title, body, url, icon, sent, failed, last_id, status, created_at, updated_at)
		 VALUES (?, ?, ?, ?, 0, 0, ?, ?, ?, ?)`,
		"title", "body", "/url", "/icon", lastID, int8(status), timeText(updatedAt), timeText(updatedAt),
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

func (f *fixture) seedQueue(t *testing.T, status dispatch.Status, lastID int64) int64 {
	return f.seedQueueAt(t, status, lastID, time.Now())
}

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

func (f *fixture) queue(t *testing.T, id int64) pushQueueRow {
	t.Helper()
	var q pushQueueRow
	if err := f.db.Where("id = ?", id).First(&q).Error; err != nil {
		t.Fatalf("read queue %d: %v", id, err)
	}
	return q
}

func (f *fixture) subExists(t *testing.T, id int64) bool {
	t.Helper()
	var n int64
	if err := f.db.Raw(`SELECT COUNT(*) FROM push_subscription WHERE id = ?`, id).Scan(&n).Error; err != nil {
		t.Fatalf("count sub %d: %v", id, err)
	}
	return n > 0
}

func (f *fixture) subCount(t *testing.T) int {
	t.Helper()
	var n int64
	if err := f.db.Raw(`SELECT COUNT(*) FROM push_subscription`).Scan(&n).Error; err != nil {
		t.Fatalf("count subs: %v", err)
	}
	return int(n)
}

// fakeSender is the Web Push transport test double: it returns a synthetic
// per-endpoint SendResult (default ResultSent), records delivered ids in order,
// and can run a hook before returning (used to simulate a concurrent worker
// advancing the cursor). It never opens a network connection.
type fakeSender struct {
	mu         sync.Mutex
	byEndpoint map[string]dispatch.SendResult
	configErr  error
	err        error
	seen       []int64
	onSend     func(dispatch.Subscription)
}

func newFakeSender() *fakeSender {
	return &fakeSender{byEndpoint: map[string]dispatch.SendResult{}}
}

func (f *fakeSender) AssertConfigured(_ context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.configErr
}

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
	if f.err != nil {
		return dispatch.ResultSent, f.err
	}
	if r, ok := f.byEndpoint[sub.Endpoint]; ok {
		return r, nil
	}
	return dispatch.ResultSent, nil
}

func (f *fakeSender) seenIDs() []int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]int64, len(f.seen))
	copy(out, f.seen)
	return out
}

var errVapid = errors.New("config.webpush 未配置 VAPID 密钥")

// ——— G04：看门狗卡死复位 + 404/410 删行 failed+1 继续 ———

func TestG04WatchdogResetsStuckNotClaim(t *testing.T) {
	f := newFixture(t)
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)

	stuck := f.seedQueueAt(t, dispatch.StatusSending, 0, now.Add(-2*time.Minute))
	running := f.seedQueueAt(t, dispatch.StatusSending, 0, now.Add(-10*time.Second))

	res, err := f.svc.ClaimDue(ctx(), dispatch.ClaimOptions{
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
		t.Fatalf("stuck queue status = %v, want pending(0)", got)
	}
	if got := f.queue(t, running).Status; got != int8(dispatch.StatusSending) {
		t.Fatalf("fresh queue status = %v, want sending(1) untouched", got)
	}
	if len(res.Claimed) != 0 {
		t.Fatalf("Claimed = %v, want empty (reset is not a claim)", res.Claimed)
	}
}

func TestG04GoneDeletesSubscriptionAndContinues(t *testing.T) {
	f := newFixture(t)
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)

	gone := f.seedSub(t, 0, "https://gone.example/p")
	ok := f.seedSub(t, 0, "https://ok.example/p")
	f.sender.byEndpoint["https://gone.example/p"] = dispatch.ResultGone
	qid := f.seedQueue(t, dispatch.StatusSending, 0)

	res, err := f.svc.SendBatch(ctx(), qid, 1, 2, now)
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
	res, err = f.svc.SendBatch(ctx(), qid, 1, 2, now)
	if err != nil {
		t.Fatalf("follow-up: %v", err)
	}
	if res.Outcome != dispatch.OutcomeCompleted {
		t.Fatalf("follow-up = %+v, want OutcomeCompleted", res)
	}
}

// ——— G05：游标重复投递幂等 + 并发 AdvanceCursor 仅一方生效 ———

func TestG05ReplayIdempotentOverSQL(t *testing.T) {
	f := newFixture(t)
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)

	s1 := f.seedSub(t, 0, "https://a.example/p")
	s2 := f.seedSub(t, 0, "https://b.example/p")
	s3 := f.seedSub(t, 0, "https://c.example/p")
	qid := f.seedQueue(t, dispatch.StatusSending, 0)

	// Batch #1 (batch_size=2) covers s1,s2; more remain.
	res, err := f.svc.SendBatch(ctx(), qid, 1, 2, now)
	if err != nil {
		t.Fatalf("SendBatch #1: %v", err)
	}
	if res.Outcome != dispatch.OutcomeNextBatch || res.Processed != 2 {
		t.Fatalf("SendBatch #1 = %+v, want OutcomeNextBatch processed=2", res)
	}
	if q := f.queue(t, qid); q.Sent != 2 || q.Failed != 0 || q.LastID != s2 || q.Status != int8(dispatch.StatusSending) {
		t.Fatalf("queue after batch #1 = %+v, want sent=2 failed=0 last_id=%d status=sending", q, s2)
	}

	// Replay of the same job: already-advanced s1/s2 are skipped, only s3
	// remains, then the batch completes. sent must not double-count.
	res, err = f.svc.SendBatch(ctx(), qid, 1, 2, now)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if res.Outcome != dispatch.OutcomeCompleted || res.Processed != 1 {
		t.Fatalf("replay = %+v, want OutcomeCompleted processed=1", res)
	}
	if q := f.queue(t, qid); q.Sent != 3 || q.Failed != 0 || q.LastID != s3 || q.Status != int8(dispatch.StatusCompleted) {
		t.Fatalf("queue after replay = %+v, want sent=3 failed=0 last_id=%d status=completed", q, s3)
	}

	// Post-complete replay is dropped and must not mutate counters.
	res, err = f.svc.SendBatch(ctx(), qid, 1, 2, now)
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

func TestG05ConcurrentAdvanceOnlyOneSideWins(t *testing.T) {
	f := newFixture(t)
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)

	subID := f.seedSub(t, 0, "https://a.example/p")
	qid := f.seedQueue(t, dispatch.StatusSending, 0)
	repo := NewGormStore(f.db)

	// Two concurrent executions race to advance the cursor from the same
	// `before` (last_id=0). The conditional UPDATE guarantees exactly one side
	// observes rows-affected=1; the loser sees 0.
	const workers = 2
	start := make(chan struct{})
	var wg sync.WaitGroup
	results := make([]int64, workers)
	errs := make([]error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			n, err := repo.AdvanceCursor(context.Background(), qid, 0, subID, 1, 0, now)
			results[i] = n
			errs[i] = err
		}(i)
	}
	close(start)
	wg.Wait()

	var wins int
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d AdvanceCursor error = %v", i, errs[i])
		}
		if results[i] == 1 {
			wins++
		} else if results[i] != 0 {
			t.Fatalf("worker %d rows-affected = %d, want 0 or 1", i, results[i])
		}
	}
	if wins != 1 {
		t.Fatalf("exactly one side must win; got %d winners (results=%v)", wins, results)
	}
	// Only one sent increment is persisted, never two.
	if q := f.queue(t, qid); q.Sent != 1 || q.Failed != 0 || q.LastID != subID {
		t.Fatalf("queue = %+v, want sent=1 failed=0 last_id=%d (no double count)", q, subID)
	}
}

func TestG05ConcurrentAdvanceServiceStops(t *testing.T) {
	f := newFixture(t)
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)

	s1 := f.seedSub(t, 0, "https://a.example/p")
	_ = f.seedSub(t, 0, "https://b.example/p")
	qid := f.seedQueue(t, dispatch.StatusSending, 0)

	// Simulate another node's PushJob advancing the cursor at the SQL level on
	// the first send, before this execution's own optimistic UPDATE runs.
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

	res, err := f.svc.SendBatch(ctx(), qid, 1, 2, now)
	if err != nil {
		t.Fatalf("SendBatch: %v", err)
	}
	if res.Outcome != dispatch.OutcomeConcurrent {
		t.Fatalf("SendBatch = %+v, want OutcomeConcurrent", res)
	}
	if q := f.queue(t, qid); q.Sent != 1 || q.Failed != 0 || q.LastID != s1 {
		t.Fatalf("queue = %+v, want sent=1 failed=0 last_id=%d (no double count)", q, s1)
	}
}

// ——— Repository 逐方法：条件更新守卫 + 读路径 ———

func TestRepositoryFindQueueNextSubscriptionDelete(t *testing.T) {
	f := newFixture(t)
	repo := NewGormStore(f.db)
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)

	qid := f.seedQueueAt(t, dispatch.StatusSending, 7, now)
	s1 := f.seedSub(t, 1, "https://a.example/p")
	s2 := f.seedSub(t, 2, "https://b.example/p")

	// FindQueue: full row mapping including updated_at.
	q, found, err := repo.FindQueue(ctx(), qid)
	if err != nil || !found {
		t.Fatalf("FindQueue = %+v/%t (err=%v), want found", q, found, err)
	}
	if q.ID != qid || q.LastID != 7 || q.Status != dispatch.StatusSending || !q.UpdatedAt.Equal(now) {
		t.Fatalf("FindQueue = %+v, want id %d last_id 7 status sending updated_at %v", q, qid, now)
	}

	// FindQueue missing.
	if _, found, err := repo.FindQueue(ctx(), 9999); err != nil || found {
		t.Fatalf("FindQueue(missing) = found %t err %v, want false/nil", found, err)
	}

	// NextSubscription id-ascending cursor scan.
	sub, found, err := repo.NextSubscription(ctx(), s1)
	if err != nil || !found {
		t.Fatalf("NextSubscription(after %d) = %+v/%t (err=%v), want found", s1, sub, found, err)
	}
	if sub.ID != s2 || sub.UserID != 2 || sub.Endpoint != "https://b.example/p" {
		t.Fatalf("NextSubscription = %+v, want id %d", sub, s2)
	}

	// Exhausted.
	if _, found, err := repo.NextSubscription(ctx(), s2); err != nil || found {
		t.Fatalf("NextSubscription(after %d) = found %t err %v, want false/nil", s2, found, err)
	}

	// DeleteSubscription.
	if err := repo.DeleteSubscription(ctx(), s1); err != nil {
		t.Fatalf("DeleteSubscription: %v", err)
	}
	if f.subExists(t, s1) || !f.subExists(t, s2) {
		t.Fatalf("delete removed wrong rows: s1=%t s2=%t", f.subExists(t, s1), f.subExists(t, s2))
	}
}

func TestRepositoryAdvanceCursorGuard(t *testing.T) {
	f := newFixture(t)
	repo := NewGormStore(f.db)
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)

	subID := f.seedSub(t, 0, "https://a.example/p")
	qid := f.seedQueue(t, dispatch.StatusSending, 0)

	// First advance from before=0 succeeds and increments sent by 2, failed by 1.
	n, err := repo.AdvanceCursor(ctx(), qid, 0, subID, 2, 1, now)
	if err != nil || n != 1 {
		t.Fatalf("AdvanceCursor #1 = %d (err=%v), want 1", n, err)
	}
	if q := f.queue(t, qid); q.LastID != subID || q.Sent != 2 || q.Failed != 1 {
		t.Fatalf("queue = %+v, want last_id=%d sent=2 failed=1", q, subID)
	}

	// Replay with the same stale before=0: 0 rows (another execution already
	// advanced). No double count.
	n, err = repo.AdvanceCursor(ctx(), qid, 0, subID, 2, 1, now)
	if err != nil || n != 0 {
		t.Fatalf("AdvanceCursor replay = %d (err=%v), want 0", n, err)
	}
	if q := f.queue(t, qid); q.Sent != 2 || q.Failed != 1 {
		t.Fatalf("queue after replay = %+v, want sent=2 failed=1 unchanged", q)
	}

	// Wrong status guard: a pending queue never advances.
	q2 := f.seedQueue(t, dispatch.StatusPending, 0)
	n, err = repo.AdvanceCursor(ctx(), q2, 0, subID, 1, 0, now)
	if err != nil || n != 0 {
		t.Fatalf("AdvanceCursor(pending) = %d (err=%v), want 0", n, err)
	}
}

func TestRepositoryCompleteFailClaimListReset(t *testing.T) {
	f := newFixture(t)
	repo := NewGormStore(f.db)
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)

	// ClaimQueue: only status=0 advances.
	p1 := f.seedQueue(t, dispatch.StatusPending, 0)
	p2 := f.seedQueue(t, dispatch.StatusPending, 0)
	n, err := repo.ClaimQueue(ctx(), p1, now)
	if err != nil || n != 1 {
		t.Fatalf("ClaimQueue(p1) = %d (err=%v), want 1", n, err)
	}
	if got := f.queue(t, p1).Status; got != int8(dispatch.StatusSending) {
		t.Fatalf("p1 status = %v, want sending", got)
	}
	// Re-claim: 0 rows.
	n, err = repo.ClaimQueue(ctx(), p1, now)
	if err != nil || n != 0 {
		t.Fatalf("ClaimQueue(p1 replay) = %d (err=%v), want 0", n, err)
	}

	// ListPending: only p2 remains, ascending.
	ids, err := repo.ListPending(ctx(), 10)
	if err != nil {
		t.Fatalf("ListPending: %v", err)
	}
	if !reflect.DeepEqual(ids, []int64{p2}) {
		t.Fatalf("ListPending = %v, want [%d]", ids, p2)
	}

	// CompleteQueue: status=1 + expected last_id -> status=2.
	n, err = repo.CompleteQueue(ctx(), p1, 0, now)
	if err != nil || n != 1 {
		t.Fatalf("CompleteQueue(p1) = %d (err=%v), want 1", n, err)
	}
	if got := f.queue(t, p1).Status; got != int8(dispatch.StatusCompleted) {
		t.Fatalf("p1 status = %v, want completed", got)
	}
	// Wrong last_id guard.
	n, err = repo.CompleteQueue(ctx(), p1, 999, now)
	if err != nil || n != 0 {
		t.Fatalf("CompleteQueue(p1 wrong last_id) = %d (err=%v), want 0", n, err)
	}

	// FailQueue: status=1 -> status=-1.
	sending := f.seedQueue(t, dispatch.StatusSending, 0)
	n, err = repo.FailQueue(ctx(), sending, now)
	if err != nil || n != 1 {
		t.Fatalf("FailQueue = %d (err=%v), want 1", n, err)
	}
	if got := f.queue(t, sending).Status; got != int8(dispatch.StatusFailed) {
		t.Fatalf("sending status = %v, want failed(-1)", got)
	}
	// Non-sending rows are not failed.
	n, err = repo.FailQueue(ctx(), p1, now)
	if err != nil || n != 0 {
		t.Fatalf("FailQueue(completed) = %d (err=%v), want 0", n, err)
	}

	// ResetStuck: only status=1 and stale updated_at reset to 0.
	stuck := f.seedQueueAt(t, dispatch.StatusSending, 0, now.Add(-2*time.Minute))
	fresh := f.seedQueueAt(t, dispatch.StatusSending, 0, now.Add(-10*time.Second))
	n, err = repo.ResetStuck(ctx(), now.Add(-time.Minute), now)
	if err != nil || n != 1 {
		t.Fatalf("ResetStuck = %d (err=%v), want 1", n, err)
	}
	if got := f.queue(t, stuck).Status; got != int8(dispatch.StatusPending) {
		t.Fatalf("stuck status = %v, want pending", got)
	}
	if got := f.queue(t, fresh).Status; got != int8(dispatch.StatusSending) {
		t.Fatalf("fresh status = %v, want sending untouched", got)
	}
}

func TestG04ClaimThenDeliverFullLifecycle(t *testing.T) {
	f := newFixture(t)
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)

	s1 := f.seedSub(t, 0, "https://a.example/p")
	s2 := f.seedSub(t, 0, "https://b.example/p")
	q1 := f.seedQueue(t, dispatch.StatusPending, 0)
	q2 := f.seedQueue(t, dispatch.StatusPending, 0)

	res, err := f.svc.ClaimDue(ctx(), dispatch.ClaimOptions{MaxDispatch: 1, StuckTimeout: 60 * time.Second, Now: now})
	if err != nil {
		t.Fatalf("ClaimDue #1: %v", err)
	}
	if !reflect.DeepEqual(res.Claimed, []int64{q1}) {
		t.Fatalf("ClaimDue #1 claimed = %v, want [%d]", res.Claimed, q1)
	}

	res2, err := f.svc.SendBatch(ctx(), q1, 1, 3, now)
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

	res, err = f.svc.ClaimDue(ctx(), dispatch.ClaimOptions{MaxDispatch: 1, StuckTimeout: 60 * time.Second, Now: now})
	if err != nil {
		t.Fatalf("ClaimDue #2: %v", err)
	}
	if !reflect.DeepEqual(res.Claimed, []int64{q2}) {
		t.Fatalf("ClaimDue #2 claimed = %v, want [%d]", res.Claimed, q2)
	}
}

func TestBatchConfigFailureMarksFailedWithoutDeleting(t *testing.T) {
	f := newFixture(t)
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.UTC)

	s1 := f.seedSub(t, 0, "https://a.example/p")
	_ = f.seedSub(t, 0, "https://b.example/p")
	qid := f.seedQueue(t, dispatch.StatusSending, 0)
	f.sender.configErr = errVapid

	res, err := f.svc.SendBatch(ctx(), qid, 1, 2, now)
	if !errors.Is(err, errVapid) {
		t.Fatalf("SendBatch err = %v, want the batch-level config error", err)
	}
	if res.Outcome != dispatch.OutcomeFailed {
		t.Fatalf("SendBatch = %+v, want OutcomeFailed", res)
	}
	if q := f.queue(t, qid); q.Status != int8(dispatch.StatusFailed) {
		t.Fatalf("queue status = %v, want failed(-1)", q.Status)
	}
	if !f.subExists(t, s1) || f.subCount(t) != 2 {
		t.Fatalf("healthy subscription deleted on batch-level error (subs=%d)", f.subCount(t))
	}
}

// ——— webpush.Store：Create 零网络单行、List 分页、Find ———

func TestWebpushStoreCreateZeroNetworkSingleRow(t *testing.T) {
	f := newFixture(t)
	store := NewGormStore(f.db)
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

	id, err := store.Create(ctx(), webpush.Queue{
		Title:     "合成推送",
		Body:      "body",
		URL:       "https://example.com/x",
		Icon:      "icon",
		Sent:      0,
		Failed:    0,
		LastID:    0,
		Status:    webpush.StatusPending,
		CreatedAt: now,
		UpdatedAt: now,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if id != 1 {
		t.Fatalf("Create id = %d, want 1", id)
	}

	q := f.queue(t, id)
	if q.Status != int8(webpush.StatusPending) {
		t.Fatalf("status = %d, want pending(0)", q.Status)
	}
	if q.Sent != 0 || q.Failed != 0 || q.LastID != 0 {
		t.Fatalf("counts/cursor = %d/%d/%d, want 0/0/0", q.Sent, q.Failed, q.LastID)
	}
	if q.Title != "合成推送" || q.Body != "body" || q.URL != "https://example.com/x" || q.Icon != "icon" {
		t.Fatalf("payload fields wrong: %+v", q)
	}
	if q.CreatedAt != timeText(now) || q.UpdatedAt != timeText(now) {
		t.Fatalf("timestamps = %q/%q, want %q", q.CreatedAt, q.UpdatedAt, timeText(now))
	}
	// Exactly one row and no network boundary exists in this slice (Create is a
	// single INSERT; the fakeSender is never consulted by the webpush.Store).
	var n int64
	if err := f.db.Raw(`SELECT COUNT(*) FROM push_queue`).Scan(&n).Error; err != nil || n != 1 {
		t.Fatalf("push_queue rows = %d (err=%v), want 1", n, err)
	}
}

func TestWebpushStoreListOrderAndPagination(t *testing.T) {
	f := newFixture(t)
	store := NewGormStore(f.db)
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

	for i := 1; i <= 5; i++ {
		if _, err := store.Create(ctx(), webpush.Queue{
			Title: "t", Status: webpush.StatusPending, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("Create #%d: %v", i, err)
		}
	}

	rows, total, err := store.List(ctx(), 1, 2) // offset 1, limit 2 -> ids 4,3
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 5 {
		t.Fatalf("total = %d, want 5", total)
	}
	if len(rows) != 2 || rows[0].ID != 4 || rows[1].ID != 3 {
		t.Fatalf("List(offset=1,limit=2) = %+v, want ids [4 3] (id DESC)", rows)
	}

	// Full page: id DESC order.
	rows, total, err = store.List(ctx(), 0, 20)
	if err != nil {
		t.Fatalf("List(all): %v", err)
	}
	if total != 5 || len(rows) != 5 {
		t.Fatalf("List(all) = total %d items %d, want 5/5", total, len(rows))
	}
	for i, wantID := range []int64{5, 4, 3, 2, 1} {
		if rows[i].ID != wantID {
			t.Fatalf("rows[%d].ID = %d, want %d (id DESC)", i, rows[i].ID, wantID)
		}
	}

	// Out-of-range offset returns empty but keeps total.
	rows, total, err = store.List(ctx(), 100, 20)
	if err != nil || len(rows) != 0 || total != 5 {
		t.Fatalf("List(out-of-range) = %d items total %d (err=%v), want 0/5", len(rows), total, err)
	}
}

func TestWebpushStoreFind(t *testing.T) {
	f := newFixture(t)
	store := NewGormStore(f.db)
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

	id, err := store.Create(ctx(), webpush.Queue{
		Title: "batch", Status: webpush.StatusSending, Sent: 3, LastID: 42,
		CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	q, found, err := store.Find(ctx(), id)
	if err != nil || !found {
		t.Fatalf("Find = %+v/%t (err=%v), want found", q, found, err)
	}
	if q.ID != id || q.Title != "batch" || q.Status != webpush.StatusSending || q.Sent != 3 || q.LastID != 42 {
		t.Fatalf("Find = %+v, want id %d title batch status sending sent 3 lastID 42", q, id)
	}
	if !q.CreatedAt.Equal(now) || !q.UpdatedAt.Equal(now) {
		t.Fatalf("Find timestamps = %v/%v, want %v", q.CreatedAt, q.UpdatedAt, now)
	}

	if _, found, err := store.Find(ctx(), 9999); err != nil || found {
		t.Fatalf("Find(missing) = found %t err %v, want false/nil", found, err)
	}
}

// ——— 时间字面量归一化 ———

func TestParseTimeText(t *testing.T) {
	cases := map[string]time.Time{
		"":                     {},
		"2026-12-15 10:00:00":  time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC),
		"2026-12-15T10:00:00Z": time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC),
		"not-a-time":           {},
	}
	for in, want := range cases {
		if got := parseTimeText(in); !got.Equal(want) {
			t.Errorf("parseTimeText(%q) = %v, want %v", in, got, want)
		}
	}
}
