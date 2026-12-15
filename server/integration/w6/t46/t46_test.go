package t46

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/milestone"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/sign"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ——— 夹具 ———

// openTestDB opens a temp-file SQLite database with the synthetic schema.
// `_txlock=immediate` acquires the write lock at BEGIN (the closest SQLite
// analogue to MySQL row-level FOR UPDATE) and busy_timeout makes concurrent
// transactions wait instead of failing, so the two-goroutine duplicate-claim
// test genuinely overlaps its primary-key conflict. The file lives in
// t.TempDir() and is removed automatically.
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "t46.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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

func seedUser(t *testing.T, db *gorm.DB, id, points, frozen int64) {
	t.Helper()
	if err := db.Exec("INSERT INTO user (id, points, points_froze) VALUES (?, ?, ?)", id, points, frozen).Error; err != nil {
		t.Fatalf("seed user %d: %v", id, err)
	}
}

func seedMilestone(t *testing.T, db *gorm.DB, id int64, name string, days, points, status int) {
	t.Helper()
	if err := db.Exec("INSERT INTO sign_milestone (id, name, days, points, status) VALUES (?, ?, ?, ?, ?)", id, name, days, points, status).Error; err != nil {
		t.Fatalf("seed milestone %d: %v", id, err)
	}
}

// seedStreak inserts n consecutive sign_log rows ending on end (inclusive),
// with serial_days 1..n — the exact shape sign.CurrentSerialDays consumes.
func seedStreak(t *testing.T, db *gorm.DB, userID int64, end string, n int) {
	t.Helper()
	endT, err := time.Parse("2006-01-02", end)
	if err != nil {
		t.Fatalf("parse end %q: %v", end, err)
	}
	for i := 0; i < n; i++ {
		d := endT.AddDate(0, 0, -(n - 1 - i)).Format("2006-01-02")
		if err := db.Exec("INSERT INTO sign_log (user_id, sign_date, serial_days) VALUES (?, ?, ?)", userID, d, i+1).Error; err != nil {
			t.Fatalf("seed sign_log %s: %v", d, err)
		}
	}
}

// serialDaysFor computes the user's current streak by wiring sign.CurrentSerialDays
// to the real sign_log table (the cross-package composition the caller performs).
func serialDaysFor(t *testing.T, db *gorm.DB, userID int64, today string) int {
	t.Helper()
	lookup := sign.RowLookup(func(date string) (int, bool) {
		var sd int
		err := db.Raw("SELECT serial_days FROM sign_log WHERE user_id = ? AND sign_date = ?", userID, date).Row().Scan(&sd)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, false
		}
		if err != nil {
			return 0, false
		}
		return sd, true
	})
	sd, err := sign.CurrentSerialDays(today, lookup)
	if err != nil {
		t.Fatalf("CurrentSerialDays(%q): %v", today, err)
	}
	return sd
}

func userPoints(t *testing.T, db *gorm.DB, id int64) int64 {
	t.Helper()
	var pts int64
	if err := db.Raw("SELECT points FROM user WHERE id = ?", id).Row().Scan(&pts); err != nil {
		t.Fatalf("userPoints(%d): %v", id, err)
	}
	return pts
}

func countSignMilestoneLog(t *testing.T, db *gorm.DB, userID, milestoneID int64) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM sign_milestone_log WHERE user_id = ? AND milestone_id = ?", userID, milestoneID).Row().Scan(&n); err != nil {
		t.Fatalf("count sign_milestone_log: %v", err)
	}
	return n
}

func countPointsLog(t *testing.T, db *gorm.DB, bizType string) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM points_log WHERE biz_type = ?", bizType).Row().Scan(&n); err != nil {
		t.Fatalf("count points_log: %v", err)
	}
	return n
}

type pointsLogRow struct {
	UserID         int64
	Delta          int64
	BalanceAfter   int64
	BizType        string
	BizID          string
	Remark         string
	IdempotencyKey string
}

func firstPointsLog(t *testing.T, db *gorm.DB, bizType string) pointsLogRow {
	t.Helper()
	var r pointsLogRow
	err := db.Raw(
		"SELECT user_id, delta, balance_after, biz_type, biz_id, remark, idempotency_key FROM points_log WHERE biz_type = ? LIMIT 1",
		bizType,
	).Row().Scan(&r.UserID, &r.Delta, &r.BalanceAfter, &r.BizType, &r.BizID, &r.Remark, &r.IdempotencyKey)
	if errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("no points_log row for biz_type %q", bizType)
	}
	if err != nil {
		t.Fatalf("read points_log: %v", err)
	}
	return r
}

// ——— 并发主键冲突夹具 ———

// barrier releases only after n goroutines arrive, so both duplicate claims
// pass the milestone store's Claimed read (neither has inserted yet) before
// either enters RecordClaim — deterministically exercising the real SQLite
// primary-key conflict, not the pre-check short-circuit.
type barrier struct {
	mu      sync.Mutex
	n       int
	count   int
	release chan struct{}
	once    sync.Once
}

func newBarrier(n int) *barrier {
	return &barrier{n: n, release: make(chan struct{})}
}

func (b *barrier) arrive() {
	b.mu.Lock()
	b.count++
	if b.count == b.n {
		b.once.Do(func() { close(b.release) })
	}
	b.mu.Unlock()
	<-b.release
}

// gatedStore wraps the real GORM milestone store and gates RecordClaim behind
// the barrier, keeping every other method (and the real DB) untouched.
type gatedStore struct {
	milestone.Store
	gate *barrier
}

func (s *gatedStore) RecordClaim(ctx context.Context, userID int64, m *milestone.Milestone) (int64, error) {
	s.gate.arrive()
	return s.Store.RecordClaim(ctx, userID, m)
}

// ——— 跨包联调 ———

const (
	today        = "2026-12-18"
	userID       = int64(1)
	milestoneID  = int64(18)
	streakDays   = 18
	milestonePts = int64(500)
)

// TestClaimGrantsThroughLedgerAcrossPackages wires the full chain over a real
// DB: sign.CurrentSerialDays reads the sign_log streak (18), milestone.Service
// grants, and the points ledger persists exactly one sign_milestone row with the
// v11 biz_type / idempotency key / biz_id / remark.
func TestClaimGrantsThroughLedgerAcrossPackages(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedUser(t, db, userID, 0, 0)
	seedMilestone(t, db, milestoneID, "连签 18 天", streakDays, int(milestonePts), milestone.StatusEnabled)
	seedStreak(t, db, userID, today, streakDays)

	svc := newMilestoneService(db)
	sd := serialDaysFor(t, db, userID, today)
	if sd != streakDays {
		t.Fatalf("serialDays = %d, want %d", sd, streakDays)
	}

	res, err := svc.Claim(ctx, userID, milestoneID, sd)
	if err != nil {
		t.Fatalf("Claim() error = %v", err)
	}
	if res.AlreadyClaimed {
		t.Fatal("first claim must be fresh")
	}
	if res.MilestoneID != milestoneID || res.Points != milestonePts || res.BalanceAfter != milestonePts {
		t.Fatalf("Claim() = %+v, want milestone 18 / points 500 / balance 500", res)
	}

	if n := countSignMilestoneLog(t, db, userID, milestoneID); n != 1 {
		t.Fatalf("sign_milestone_log rows = %d, want 1", n)
	}
	row := firstPointsLog(t, db, ledger.BizSignMilestone)
	if row.UserID != userID || row.Delta != milestonePts || row.BalanceAfter != milestonePts {
		t.Fatalf("points_log row = %+v, want uid 1 / delta 500 / balance 500", row)
	}
	if row.BizID != "18" || row.Remark != "连签 18 天" {
		t.Fatalf("points_log biz_id/remark = %q/%q, want 18/连签 18 天", row.BizID, row.Remark)
	}
	wantKey := ledger.BuildIdempotencyKey(ledger.BizSignMilestone, userID, milestone.IdempotencyKey(milestoneID))
	if row.IdempotencyKey != wantKey {
		t.Fatalf("idempotency_key = %q, want %q", row.IdempotencyKey, wantKey)
	}
	if got := userPoints(t, db, userID); got != milestonePts {
		t.Fatalf("balance = %d, want %d", got, milestonePts)
	}
}

// TestClaimNotEligibleBeforeStreak pins the 18-day threshold: 17 days is one
// short, so the claim is refused with no claim log and no ledger grant.
func TestClaimNotEligibleBeforeStreak(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedUser(t, db, userID, 0, 0)
	seedMilestone(t, db, milestoneID, "连签 18 天", streakDays, int(milestonePts), milestone.StatusEnabled)
	seedStreak(t, db, userID, today, streakDays-1) // 17 < 18

	svc := newMilestoneService(db)
	sd := serialDaysFor(t, db, userID, today)
	if sd != streakDays-1 {
		t.Fatalf("serialDays = %d, want %d", sd, streakDays-1)
	}

	_, err := svc.Claim(ctx, userID, milestoneID, sd)
	if milestone.NotEligibleCode(err) != milestone.CodeNotEligible {
		t.Fatalf("Claim() error = %v, want not_eligible", err)
	}
	if n := countSignMilestoneLog(t, db, userID, milestoneID); n != 0 {
		t.Fatalf("sign_milestone_log rows = %d, want 0", n)
	}
	if n := countPointsLog(t, db, ledger.BizSignMilestone); n != 0 {
		t.Fatalf("points_log rows = %d, want 0", n)
	}
	if got := userPoints(t, db, userID); got != 0 {
		t.Fatalf("balance = %d, want 0", got)
	}
}

func TestClaimNotFoundAndDisabled(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedUser(t, db, userID, 0, 0)
	seedMilestone(t, db, milestoneID, "连签 18 天", streakDays, int(milestonePts), milestone.StatusDisabled)

	svc := newMilestoneService(db)

	t.Run("missing", func(t *testing.T) {
		if _, err := svc.Claim(ctx, userID, 999, 30); milestone.NotFoundCode(err) != milestone.CodeNotFound {
			t.Fatalf("Claim(missing) error = %v, want not_found", err)
		}
	})
	t.Run("disabled", func(t *testing.T) {
		if _, err := svc.Claim(ctx, userID, milestoneID, 30); milestone.NotFoundCode(err) != milestone.CodeNotFound {
			t.Fatalf("Claim(disabled) error = %v, want not_found", err)
		}
	})
	if n := countSignMilestoneLog(t, db, userID, milestoneID); n != 0 {
		t.Fatalf("sign_milestone_log rows = %d, want 0", n)
	}
}

// TestClaimDuplicateSequentialIdempotent verifies a repeated claim returns
// already_claimed=true with the original points and never grants twice.
func TestClaimDuplicateSequentialIdempotent(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedUser(t, db, userID, 0, 0)
	seedMilestone(t, db, milestoneID, "连签 18 天", streakDays, int(milestonePts), milestone.StatusEnabled)
	seedStreak(t, db, userID, today, streakDays)

	svc := newMilestoneService(db)
	sd := serialDaysFor(t, db, userID, today)

	first, err := svc.Claim(ctx, userID, milestoneID, sd)
	if err != nil || first.AlreadyClaimed {
		t.Fatalf("first Claim() = %+v, %v; want fresh", first, err)
	}

	second, err := svc.Claim(ctx, userID, milestoneID, sd)
	if err != nil {
		t.Fatalf("second Claim() error = %v", err)
	}
	if !second.AlreadyClaimed {
		t.Fatal("second Claim() AlreadyClaimed = false, want true")
	}
	if second.Points != milestonePts {
		t.Fatalf("second Claim() Points = %d, want %d (original grant)", second.Points, milestonePts)
	}

	if n := countSignMilestoneLog(t, db, userID, milestoneID); n != 1 {
		t.Fatalf("sign_milestone_log rows = %d, want 1", n)
	}
	if n := countPointsLog(t, db, ledger.BizSignMilestone); n != 1 {
		t.Fatalf("points_log rows = %d, want 1", n)
	}
	if got := userPoints(t, db, userID); got != milestonePts {
		t.Fatalf("balance = %d, want %d (no double grant)", got, milestonePts)
	}
}

// TestClaimConcurrentDuplicateSingleGrant drives two goroutines through the real
// SQLite primary-key conflict (barrier-gated so both pass the Claimed pre-check
// before either inserts). Exactly one grant must land: one fresh, one
// already_claimed, one claim log row, one ledger row, balance granted once.
func TestClaimConcurrentDuplicateSingleGrant(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedUser(t, db, userID, 0, 0)
	seedMilestone(t, db, milestoneID, "连签 18 天", streakDays, int(milestonePts), milestone.StatusEnabled)
	seedStreak(t, db, userID, today, streakDays)

	svc := milestone.NewService(&gatedStore{Store: newGormMilestoneStore(db), gate: newBarrier(2)})
	sd := serialDaysFor(t, db, userID, today)

	var wg sync.WaitGroup
	results := make([]milestone.Result, 2)
	errs := make([]error, 2)
	wg.Add(2)
	go func() { defer wg.Done(); results[0], errs[0] = svc.Claim(ctx, userID, milestoneID, sd) }()
	go func() { defer wg.Done(); results[1], errs[1] = svc.Claim(ctx, userID, milestoneID, sd) }()
	wg.Wait()

	fresh, already := 0, 0
	for i := 0; i < 2; i++ {
		if errs[i] != nil {
			t.Fatalf("Claim[%d] error = %v", i, errs[i])
		}
		if results[i].AlreadyClaimed {
			already++
		} else {
			fresh++
		}
	}
	if fresh != 1 || already != 1 {
		t.Fatalf("concurrent claim: fresh=%d already=%d, want 1/1", fresh, already)
	}
	if n := countSignMilestoneLog(t, db, userID, milestoneID); n != 1 {
		t.Fatalf("sign_milestone_log rows = %d, want 1", n)
	}
	if n := countPointsLog(t, db, ledger.BizSignMilestone); n != 1 {
		t.Fatalf("points_log rows = %d, want 1", n)
	}
	if got := userPoints(t, db, userID); got != milestonePts {
		t.Fatalf("balance = %d, want %d (single grant)", got, milestonePts)
	}
}

// TestClaimOrderingBrokenStreakNotEligible pins v10's decision order over the
// real store: a member who claimed and then broke their streak gets
// not_eligible (the eligibility check runs before the already-claimed check).
func TestClaimOrderingBrokenStreakNotEligible(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedUser(t, db, userID, milestonePts, 0)
	seedMilestone(t, db, milestoneID, "连签 18 天", streakDays, int(milestonePts), milestone.StatusEnabled)
	seedStreak(t, db, userID, today, 3) // broke and restarted: now only 3
	if err := db.Exec(
		"INSERT INTO sign_milestone_log (user_id, milestone_id, days, points, created_at) VALUES (?, ?, ?, ?, ?)",
		userID, milestoneID, streakDays, milestonePts, "2026-12-01 00:00:00",
	).Error; err != nil {
		t.Fatalf("seed claim log: %v", err)
	}

	svc := newMilestoneService(db)
	sd := serialDaysFor(t, db, userID, today)
	if sd != 3 {
		t.Fatalf("serialDays = %d, want 3", sd)
	}

	_, err := svc.Claim(ctx, userID, milestoneID, sd)
	if milestone.NotEligibleCode(err) != milestone.CodeNotEligible {
		t.Fatalf("Claim() error = %v, want not_eligible (not already_claimed)", err)
	}
	if n := countPointsLog(t, db, ledger.BizSignMilestone); n != 0 {
		t.Fatalf("points_log rows = %d, want 0", n)
	}
}

// TestClaimLedgerFailureRollsBackClaimLog is the fault injection: no user
// account exists, so the ledger credit fails with not_found inside the
// transaction — the claim-log insert must roll back too, leaving no partial
// state (v11's single transaction).
func TestClaimLedgerFailureRollsBackClaimLog(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	// Deliberately no seedUser: ledger credit → not_found.
	seedMilestone(t, db, milestoneID, "连签 18 天", streakDays, int(milestonePts), milestone.StatusEnabled)
	seedStreak(t, db, userID, today, streakDays)

	svc := newMilestoneService(db)
	sd := serialDaysFor(t, db, userID, today)

	_, err := svc.Claim(ctx, userID, milestoneID, sd)
	if err == nil {
		t.Fatal("Claim() error = nil, want ledger not_found")
	}
	if ledger.Code(err) != "not_found" {
		t.Fatalf("Claim() error = %v, want ledger not_found", err)
	}

	if n := countSignMilestoneLog(t, db, userID, milestoneID); n != 0 {
		t.Fatalf("sign_milestone_log rows = %d, want 0 (rollback)", n)
	}
	if n := countPointsLog(t, db, ledger.BizSignMilestone); n != 0 {
		t.Fatalf("points_log rows = %d, want 0", n)
	}
}
