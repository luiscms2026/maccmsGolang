// Package t18 holds the D18 「连续签到日期计算」 cross-package integration
// slice. The sign package (service/points/sign) is a pure date-arithmetic
// slice whose only persistence boundary is a sign.RowLookup the service owner
// wires to the sign_log table (SELECT serial_days FROM sign_log WHERE user_id=?
// AND sign_date=?). This slice exercises that wiring for real instead of with
// the in-package map: a synthetic SQLite sign_log table backs the lookup and
// the checkin insert, driving sign.NextSerialDays / sign.CurrentSerialDays over
// calendar month / year / leap-day boundaries, a broken-streak reset and the
// sign_already_signed duplicate the owner's PK insert must produce.
//
// It also composes sign with the milestone slice (service/points/milestone)
// over a real points ledger (service/points/ledger), verifying the documented
// cross-package wiring CurrentSerialDays → Claim → Record. No rule is
// re-modeled here: the invariants stay in the service packages; this slice only
// wires them together over synthetic SQLite data.
package t18

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/milestone"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/sign"
)

// fixture holds the synthetic SQLite database (sign_log, sign_milestone,
// sign_milestone_log) the composition touches. All data is synthetic; the file
// lives in t.TempDir() and is removed automatically.
type fixture struct {
	db *gorm.DB
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "t18.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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

	stmts := []string{
		// sign_log: the only table the sign slice's RowLookup reads; the
		// composite PK (user_id, sign_date) is the v11 duplicate guard
		// (sign_already_signed).
		`CREATE TABLE sign_log (
			user_id INTEGER NOT NULL,
			sign_date TEXT NOT NULL,
			serial_days INTEGER NOT NULL,
			PRIMARY KEY (user_id, sign_date)
		)`,
		// sign_milestone / sign_milestone_log: the milestone slice's tables.
		`CREATE TABLE sign_milestone (
			id INTEGER PRIMARY KEY,
			name TEXT,
			days INTEGER NOT NULL,
			points INTEGER NOT NULL,
			status INTEGER NOT NULL
		)`,
		`CREATE TABLE sign_milestone_log (
			user_id INTEGER NOT NULL,
			milestone_id INTEGER NOT NULL,
			days INTEGER NOT NULL,
			points INTEGER NOT NULL,
			PRIMARY KEY (user_id, milestone_id)
		)`,
	}
	for _, s := range stmts {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}
	return &fixture{db: db}
}

// lookupDate performs the sign_log read the sign package declares
// (SELECT serial_days FROM sign_log WHERE user_id=? AND sign_date=?).
func (f *fixture) lookupDate(userID int64, date string) (serialDays int, ok bool, err error) {
	var row struct{ SerialDays int }
	err = f.db.Table("sign_log").
		Select("serial_days").
		Where("user_id = ? AND sign_date = ?", userID, date).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return row.SerialDays, true, nil
}

// signRowLookup adapts lookupDate to the sign.RowLookup shape the sign package
// consumes. RowLookup has no error channel, so a query failure fails the test.
func (f *fixture) signRowLookup(t *testing.T, userID int64) sign.RowLookup {
	t.Helper()
	return func(date string) (int, bool) {
		sd, ok, err := f.lookupDate(userID, date)
		if err != nil {
			t.Fatalf("sign_log lookup(%s): %v", date, err)
		}
		return sd, ok
	}
}

// checkin mirrors the v11 SignInService::checkin wiring the sign owner
// performs: compute serial_days with sign.NextSerialDays over the DB lookup,
// then insert the sign_log row. It returns the computed serial_days.
func (f *fixture) checkin(t *testing.T, userID int64, today string) int {
	t.Helper()
	sd, err := sign.NextSerialDays(today, f.signRowLookup(t, userID))
	if err != nil {
		t.Fatalf("NextSerialDays(%q): %v", today, err)
	}
	if err := f.db.Exec(
		`INSERT INTO sign_log (user_id, sign_date, serial_days) VALUES (?, ?, ?)`,
		userID, today, sd,
	).Error; err != nil {
		t.Fatalf("insert sign_log(%q): %v", today, err)
	}
	return sd
}

// tryCheckin inserts a sign_log row the way checkin does but returns the
// insert error instead of failing, so the caller can assert the v11
// sign_already_signed duplicate on the (user_id, sign_date) PK.
func (f *fixture) tryCheckin(t *testing.T, userID int64, today string) error {
	t.Helper()
	sd, err := sign.NextSerialDays(today, f.signRowLookup(t, userID))
	if err != nil {
		t.Fatalf("NextSerialDays(%q): %v", today, err)
	}
	return f.db.Exec(
		`INSERT INTO sign_log (user_id, sign_date, serial_days) VALUES (?, ?, ?)`,
		userID, today, sd,
	).Error
}

// currentSerialDays reports the user's effective streak via the DB-backed
// lookup (v11 info()).
func (f *fixture) currentSerialDays(t *testing.T, userID int64, today string) int {
	t.Helper()
	sd, err := sign.CurrentSerialDays(today, f.signRowLookup(t, userID))
	if err != nil {
		t.Fatalf("CurrentSerialDays(%q): %v", today, err)
	}
	return sd
}

// countSignLog returns the number of sign_log rows for userID.
func (f *fixture) countSignLog(t *testing.T, userID int64) int64 {
	t.Helper()
	var n int64
	if err := f.db.Table("sign_log").
		Where("user_id = ?", userID).
		Count(&n).Error; err != nil {
		t.Fatalf("count sign_log: %v", err)
	}
	return n
}

// seedMilestone inserts a sign_milestone row.
func (f *fixture) seedMilestone(t *testing.T, id int64, name string, days int, points int64, status int) {
	t.Helper()
	if err := f.db.Exec(
		`INSERT INTO sign_milestone (id, name, days, points, status) VALUES (?, ?, ?, ?, ?)`,
		id, name, days, points, status,
	).Error; err != nil {
		t.Fatalf("seed milestone %d: %v", id, err)
	}
}

// milestoneStore implements milestone.Store over the SQLite sign_milestone /
// sign_milestone_log tables, delegating the points grant to a real
// ledger.Service. RecordClaim is v11's single transaction owner: it inserts
// the claim log inside a SQLite transaction and rolls that row back if the
// ledger grant fails (the mutex additionally serializes concurrent claims).
// Production wiring will need the GORM ledger.Store on the same *gorm.DB
// transaction so the durable ledger row shares the same commit/rollback.
type milestoneStore struct {
	mu     sync.Mutex
	db     *gorm.DB
	ledger *ledger.Service
}

func newMilestoneStore(db *gorm.DB, mem *ledger.MemoryStore) *milestoneStore {
	return &milestoneStore{db: db, ledger: ledger.New(mem, nil, nil)}
}

func (s *milestoneStore) Milestone(_ context.Context, id int64) (*milestone.Milestone, bool, error) {
	var row struct {
		ID     int64
		Name   string
		Days   int
		Points int64
		Status int
	}
	err := s.db.Table("sign_milestone").Where("id = ?", id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &milestone.Milestone{ID: row.ID, Name: row.Name, Days: row.Days, Points: row.Points, Status: row.Status}, true, nil
}

func (s *milestoneStore) Claimed(_ context.Context, userID, milestoneID int64) (*milestone.ClaimRecord, bool, error) {
	var row struct {
		Days   int
		Points int64
	}
	err := s.db.Table("sign_milestone_log").
		Where("user_id = ? AND milestone_id = ?", userID, milestoneID).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &milestone.ClaimRecord{Days: row.Days, Points: row.Points}, true, nil
}

func (s *milestoneStore) RecordClaim(ctx context.Context, userID int64, m *milestone.Milestone) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx := s.db.WithContext(ctx).Begin()
	if tx.Error != nil {
		return 0, tx.Error
	}
	rollback := func(err error) (int64, error) {
		_ = tx.Rollback().Error
		return 0, err
	}

	// The (user_id, milestone_id) PK guard mirrors v11's DuplicateException:
	// a concurrent duplicate claim surfaces as ErrAlreadyClaimed and grants
	// nothing.
	var existing struct {
		Days   int
		Points int64
	}
	err := tx.Table("sign_milestone_log").
		Select("days, points").
		Where("user_id = ? AND milestone_id = ?", userID, m.ID).
		Take(&existing).Error
	if err == nil {
		return rollback(milestone.ErrAlreadyClaimed)
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return rollback(err)
	}

	// Insert the claim row first inside the transaction so a ledger failure
	// rolls it back; only a committed claim row can stand alongside the grant.
	if err := tx.Exec(
		`INSERT INTO sign_milestone_log (user_id, milestone_id, days, points) VALUES (?, ?, ?, ?)`,
		userID, m.ID, m.Days, m.Points,
	).Error; err != nil {
		return rollback(err)
	}

	// The real ledger grant v11 SignInService::claimMilestone performs:
	// biz_type sign_milestone, caller key milestone:{id}, biz_id milestone id,
	// remark milestone name.
	entry, err := s.ledger.Record(ctx, userID, ledger.BizSignMilestone, milestone.IdempotencyKey(m.ID), m.Points, strconv.FormatInt(m.ID, 10), m.Name)
	if err != nil {
		return rollback(err)
	}
	if err := tx.Commit().Error; err != nil {
		return 0, err
	}

	return entry.BalanceAfter, nil
}

// TestD18 is the D18 domain entry. It owns the cross-package composition of
// the sign slice's serial-day arithmetic with a real SQLite-backed sign_log
// read, and its wiring into the milestone + ledger chain.
func TestD18(t *testing.T) {
	t.Run("sign_log_serial_arithmetic", testD18SignLogSerialArithmetic)
	t.Run("sign_milestone_composition", testD18SignMilestoneComposition)
	t.Run("sign_milestone_ledger_failure_rolls_back", testD18SignMilestoneLedgerFailureRollback)
}

// testD18SignMilestoneLedgerFailureRollback verifies the composition's single
// transaction owner: when the ledger grant fails (missing account), the
// sign_milestone_log claim row must be rolled back and nothing is granted.
func testD18SignMilestoneLedgerFailureRollback(t *testing.T) {
	f := newFixture(t)
	const uid = 9
	const milestoneID = 6
	mem := ledger.NewMemoryStore()
	f.seedMilestone(t, milestoneID, "连签 3 天", 3, 30, milestone.StatusEnabled)
	svc := milestone.NewService(newMilestoneStore(f.db, mem))

	_, err := svc.Claim(context.Background(), uid, milestoneID, 3)
	if !errors.Is(err, ledger.ErrNotFound) {
		t.Fatalf("Claim() error = %v, want ledger.ErrNotFound", err)
	}
	var n int64
	if err := f.db.Table("sign_milestone_log").
		Where("user_id = ? AND milestone_id = ?", uid, milestoneID).
		Count(&n).Error; err != nil {
		t.Fatalf("count sign_milestone_log: %v", err)
	}
	if n != 0 {
		t.Fatalf("sign_milestone_log rows after failed grant = %d, want 0 (rollback)", n)
	}
	if got := mem.RowCount(); got != 0 {
		t.Fatalf("ledger rows after failed grant = %d, want 0", got)
	}
}

// testD18SignLogSerialArithmetic drives the checkin/info flow the v11 owner
// performs, over a real sign_log table rather than the in-package map. Each
// subtest uses its own user so the boundary cases stay independent.
func testD18SignLogSerialArithmetic(t *testing.T) {
	f := newFixture(t)

	t.Run("month_boundary", func(t *testing.T) {
		const uid = 1
		for _, c := range []struct {
			date string
			want int
		}{
			{"2026-01-30", 1},
			{"2026-01-31", 2},
			{"2026-02-01", 3},
			{"2026-02-02", 4},
		} {
			if got := f.checkin(t, uid, c.date); got != c.want {
				t.Fatalf("checkin(%s) = %d, want %d", c.date, got, c.want)
			}
		}
		// info() on the signed day sees today's row; the next unsigned day
		// falls back to yesterday (streak not yet broken).
		if got := f.currentSerialDays(t, uid, "2026-02-02"); got != 4 {
			t.Fatalf("info(2026-02-02) = %d, want 4", got)
		}
		if got := f.currentSerialDays(t, uid, "2026-02-03"); got != 4 {
			t.Fatalf("info(2026-02-03) = %d, want 4 (yesterday fallback)", got)
		}
	})

	t.Run("leap_day_boundary", func(t *testing.T) {
		const uid = 2
		for _, c := range []struct {
			date string
			want int
		}{
			{"2024-02-28", 1},
			{"2024-02-29", 2},
			{"2024-03-01", 3},
		} {
			if got := f.checkin(t, uid, c.date); got != c.want {
				t.Fatalf("checkin(%s) = %d, want %d", c.date, got, c.want)
			}
		}
	})

	t.Run("year_boundary", func(t *testing.T) {
		const uid = 3
		for _, c := range []struct {
			date string
			want int
		}{
			{"2025-12-31", 1},
			{"2026-01-01", 2},
			{"2026-01-02", 3},
		} {
			if got := f.checkin(t, uid, c.date); got != c.want {
				t.Fatalf("checkin(%s) = %d, want %d", c.date, got, c.want)
			}
		}
	})

	t.Run("broken_streak_resets", func(t *testing.T) {
		const uid = 4
		if got := f.checkin(t, uid, "2026-03-01"); got != 1 {
			t.Fatalf("checkin(03-01) = %d, want 1", got)
		}
		if got := f.checkin(t, uid, "2026-03-02"); got != 2 {
			t.Fatalf("checkin(03-02) = %d, want 2", got)
		}
		// Skip 03-03; 03-04 sees no yesterday row and resets to 1 (断签归1).
		if got := f.checkin(t, uid, "2026-03-04"); got != 1 {
			t.Fatalf("checkin(03-04) after gap = %d, want 1", got)
		}
	})

	t.Run("already_signed_duplicate", func(t *testing.T) {
		const uid = 5
		if got := f.checkin(t, uid, "2026-04-01"); got != 1 {
			t.Fatalf("checkin(04-01) = %d, want 1", got)
		}
		// The owner's PK insert rejects a repeat (v11 sign_already_signed);
		// the stored serial_days must not advance and no second row persists.
		if err := f.tryCheckin(t, uid, "2026-04-01"); err == nil {
			t.Fatal("repeat checkin(04-01) insert error = nil, want duplicate")
		}
		if got := f.currentSerialDays(t, uid, "2026-04-01"); got != 1 {
			t.Fatalf("info(04-01) after duplicate = %d, want 1", got)
		}
		if n := f.countSignLog(t, uid); n != 1 {
			t.Fatalf("sign_log rows for uid %d = %d, want 1", uid, n)
		}
	})
}

// testD18SignMilestoneComposition wires the sign slice's CurrentSerialDays
// (computed from a real sign_log table) into milestone.Claim, whose grant is
// recorded through the real points ledger. This is the cross-package chain the
// milestone package documents but only unit-tests with in-memory maps.
func testD18SignMilestoneComposition(t *testing.T) {
	f := newFixture(t)
	const uid = 7
	const milestoneID = 3

	// Seed a 3-day streak ending 2026-12-17 in sign_log (serial 1..3).
	for i, date := range []string{"2026-12-15", "2026-12-16", "2026-12-17"} {
		if got := f.checkin(t, uid, date); got != i+1 {
			t.Fatalf("checkin(%s) = %d, want %d", date, got, i+1)
		}
	}

	// The points ledger the milestone grant must reach (seed the account).
	mem := ledger.NewMemoryStore()
	mem.SeedUser(uid, 0, 0)

	f.seedMilestone(t, milestoneID, "连签 3 天", 3, 30, milestone.StatusEnabled)
	svc := milestone.NewService(newMilestoneStore(f.db, mem))

	// today 2026-12-18 is unsigned: CurrentSerialDays falls back to yesterday.
	const today = "2026-12-18"
	serialDays := f.currentSerialDays(t, uid, today)
	if serialDays != 3 {
		t.Fatalf("CurrentSerialDays(%s) = %d, want 3", today, serialDays)
	}

	got, err := svc.Claim(context.Background(), uid, milestoneID, serialDays)
	if err != nil {
		t.Fatalf("Claim() error = %v, want nil", err)
	}
	if got.AlreadyClaimed {
		t.Fatal("Claim() AlreadyClaimed = true, want false")
	}
	if got.Points != 30 || got.BalanceAfter != 30 {
		t.Fatalf("Claim() = %+v, want points 30 / balance_after 30", got)
	}

	// The ledger got exactly one sign_milestone row.
	if n := mem.RowCount(); n != 1 {
		t.Fatalf("ledger rows = %d, want 1", n)
	}
	rows := mem.Rows()
	if rows[0].BizType != ledger.BizSignMilestone || rows[0].Delta != 30 || rows[0].BalanceAfter != 30 || rows[0].BizID != "3" {
		t.Fatalf("ledger row = %+v, want biz sign_milestone / +30 / balance 30 / biz_id 3", rows[0])
	}
	if pts, _, _ := mem.Account(uid); pts != 30 {
		t.Fatalf("ledger balance = %d, want 30", pts)
	}

	// A repeat claim is idempotent and never re-grants.
	again, err := svc.Claim(context.Background(), uid, milestoneID, serialDays)
	if err != nil {
		t.Fatalf("repeat Claim() error = %v, want nil", err)
	}
	if !again.AlreadyClaimed {
		t.Fatal("repeat Claim() AlreadyClaimed = false, want true")
	}
	if again.Points != 30 {
		t.Fatalf("repeat Claim() Points = %d, want 30", again.Points)
	}
	if n := mem.RowCount(); n != 1 {
		t.Fatalf("ledger rows after repeat = %d, want 1 (no re-grant)", n)
	}

	// A streak below the milestone's days is not eligible and grants nothing.
	const uid2 = 8
	const milestoneID2 = 5
	f.seedMilestone(t, milestoneID2, "连签 5 天", 5, 50, milestone.StatusEnabled)
	for i, date := range []string{"2026-12-16", "2026-12-17"} {
		if got := f.checkin(t, uid2, date); got != i+1 {
			t.Fatalf("checkin(%s) = %d, want %d", date, got, i+1)
		}
	}
	mem.SeedUser(uid2, 0, 0)
	serial2 := f.currentSerialDays(t, uid2, today)
	if serial2 != 2 {
		t.Fatalf("CurrentSerialDays(uid2) = %d, want 2", serial2)
	}
	if _, err := svc.Claim(context.Background(), uid2, milestoneID2, serial2); milestone.NotEligibleCode(err) != milestone.CodeNotEligible {
		t.Fatalf("Claim(not eligible) error = %v, want CodeNotEligible", err)
	}
	if n := mem.RowCount(); n != 1 {
		t.Fatalf("ledger rows after ineligible = %d, want 1 (no grant)", n)
	}
}
