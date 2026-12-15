package cash

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ——— 夹具 ———

// cashSchemaDDL is the minimal synthetic schema for the GormStore regression
// tests, mirroring the v11 `user`, `points_log` and `cash` column shapes. The
// ledger's GormStore drives `user`/`points_log`; this adapter drives `cash`.
// money is decimal(12,2) in v11 and is carried as TEXT here so the two-decimal
// string round-trips without SQLite numeric coercion.
var cashSchemaDDL = []string{
	`CREATE TABLE user (
		id INTEGER PRIMARY KEY,
		points INTEGER NOT NULL DEFAULT 0,
		points_froze INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE TABLE points_log (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
		peer_uid INTEGER NOT NULL DEFAULT 0,
		type INTEGER NOT NULL DEFAULT 1,
		points INTEGER NOT NULL DEFAULT 0,
		biz_type TEXT NOT NULL DEFAULT '',
		biz_id TEXT NOT NULL DEFAULT '',
		idempotency_key TEXT,
		remarks TEXT NOT NULL DEFAULT '',
		balance_after INTEGER NOT NULL DEFAULT 0,
		created_at TEXT
	)`,
	`CREATE UNIQUE INDEX uk_idempotency_key ON points_log (idempotency_key)`,
	`CREATE TABLE cash (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
		status INTEGER NOT NULL DEFAULT 0,
		points INTEGER NOT NULL DEFAULT 0,
		money TEXT NOT NULL DEFAULT '0.00',
		bank_name TEXT NOT NULL DEFAULT '',
		bank_no TEXT NOT NULL DEFAULT '',
		payee_name TEXT NOT NULL DEFAULT '',
		audited_at datetime NULL,
		audited_by INTEGER NOT NULL DEFAULT 0,
		created_at datetime NULL
	)`,
}

// openCashTestDB opens a temp-file SQLite database with the synthetic schema.
// `_txlock=immediate` acquires the write lock at BEGIN and busy_timeout makes
// concurrent transactions wait instead of failing, so the concurrent
// approve/cancel race genuinely overlaps the conditional update.
func openCashTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "cash.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	for _, s := range cashSchemaDDL {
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

func readAccount(t *testing.T, db *gorm.DB, id int64) (points, frozen int64) {
	t.Helper()
	if err := db.Raw("SELECT points, points_froze FROM user WHERE id = ?", id).Row().Scan(&points, &frozen); err != nil {
		t.Fatalf("read account %d: %v", id, err)
	}
	return points, frozen
}

// logRow is one points_log row as the GormStore's settle writes it.
type logRow struct {
	ID             int64  `gorm:"column:id"`
	UserID         int64  `gorm:"column:user_id"`
	Points         int64  `gorm:"column:points"`
	BizType        string `gorm:"column:biz_type"`
	BizID          string `gorm:"column:biz_id"`
	IdempotencyKey string `gorm:"column:idempotency_key"`
	Remarks        string `gorm:"column:remarks"`
	BalanceAfter   int64  `gorm:"column:balance_after"`
}

func readPointsLog(t *testing.T, db *gorm.DB) []logRow {
	t.Helper()
	var rows []logRow
	if err := db.Raw(
		"SELECT id, user_id, points, biz_type, biz_id, idempotency_key, remarks, balance_after FROM points_log ORDER BY id",
	).Scan(&rows).Error; err != nil {
		t.Fatalf("read points_log: %v", err)
	}
	return rows
}

func readCash(t *testing.T, db *gorm.DB, id int64) cashRow {
	t.Helper()
	var row cashRow
	if err := db.Table("cash").Where("id = ?", id).Take(&row).Error; err != nil {
		t.Fatalf("read cash %d: %v", id, err)
	}
	return row
}

// serviceLedger adapts the real 18-domain ledger.Service to cash.Ledger. The
// GormStore ignores the injected Ledger (it builds its own transaction-scoped
// ledger), so this bridge only satisfies cash.New's signature and would only be
// exercised by MemoryStore; it is never called in these tests.
type serviceLedger struct{ svc *ledger.Service }

func (b *serviceLedger) Freeze(ctx context.Context, uid, amount int64) error {
	return b.svc.Freeze(ctx, uid, amount)
}
func (b *serviceLedger) Unfreeze(ctx context.Context, uid, amount int64) error {
	return b.svc.Unfreeze(ctx, uid, amount)
}
func (b *serviceLedger) SettleFrozen(ctx context.Context, uid int64, bizType, idempotencyKey string, amount int64, bizID, remark string) error {
	_, err := b.svc.SettleFrozen(ctx, uid, bizType, idempotencyKey, amount, bizID, remark)
	return err
}

// newGormService wires the real GormStore over the real ledger.GormStore (the
// two share the same *gorm.DB), so every cash write is one DB transaction with
// its ledger effect.
func newGormService(t *testing.T, db *gorm.DB) *Service {
	t.Helper()
	ledgerSvc := ledger.New(ledger.NewGormStore(db), nil, nil)
	store := NewGormStore(db)
	cfg := staticConfig(Config{Enabled: true, Ratio: 10, MinPoints: 1})
	return New(store, &serviceLedger{svc: ledgerSvc}, cfg)
}

// ——— 验收（TestD09/G04） ———

// TestD09 is the 09-trade domain entry; G04 is the withdrawal state-machine
// acceptance (提现状态机互斥 + 撤销) exercised over the real GormStore +
// ledger.GormStore against a real SQL database (SQLite).
func TestD09(t *testing.T) {
	t.Run("G04", func(t *testing.T) {
		t.Run("apply_freezes_points", testApplyFreezesPoints)
		t.Run("approve_records_negative_cash_withdraw", testApproveRecordsNegativeCashWithdraw)
		t.Run("cancel_unfreezes_no_ledger_status_3", testCancelUnfreezesNoLedgerStatus3)
		t.Run("concurrent_approve_cancel_exactly_one_wins", testConcurrentApproveCancelExactlyOneWins)
		t.Run("settle_failure_rolls_back_status", testSettleFailureRollsBackStatus)
	})
}

// testApplyFreezesPoints asserts the G4 prerequisite: after apply the user's
// available points are 0 and frozen points are 3000, and the status=0 row is
// persisted (money as the two-decimal string, no float).
func testApplyFreezesPoints(t *testing.T) {
	db := openCashTestDB(t)
	seedUser(t, db, 7, 3000, 0)
	svc := newGormService(t, db)

	v, err := svc.Apply(context.Background(), 7, 3000, "工商银行", "6222000000000000", "张三")
	if err != nil {
		t.Fatalf("Apply err = %v, want nil", err)
	}
	if v.Status != StatusPending {
		t.Fatalf("status = %v, want pending", v.Status)
	}
	if v.Money != "300.00" {
		t.Fatalf("money = %q, want 300.00", v.Money)
	}

	points, froze := readAccount(t, db, 7)
	if points != 0 || froze != 3000 {
		t.Fatalf("points/points_froze = %d/%d, want 0/3000", points, froze)
	}

	row := readCash(t, db, v.ID)
	if row.Status != int8(StatusPending) || row.Points != 3000 || row.Money != "300.00" {
		t.Fatalf("cash row status/points/money = %d/%d/%q, want 0/3000/300.00", row.Status, row.Points, row.Money)
	}
}

// testApproveRecordsNegativeCashWithdraw asserts approve settles the frozen
// points and writes exactly one negative cash_withdraw ledger row under the
// v11 idempotency key `cash_withdraw:<uid>:cash:<id>`.
func testApproveRecordsNegativeCashWithdraw(t *testing.T) {
	db := openCashTestDB(t)
	seedUser(t, db, 7, 3000, 0)
	svc := newGormService(t, db)

	applied, err := svc.Apply(context.Background(), 7, 3000, "b", "n", "p")
	if err != nil {
		t.Fatalf("Apply err = %v", err)
	}

	v, err := svc.Approve(context.Background(), applied.ID, 42)
	if err != nil {
		t.Fatalf("Approve err = %v, want nil", err)
	}
	if v.Status != StatusPaid {
		t.Fatalf("status = %v, want paid", v.Status)
	}

	points, froze := readAccount(t, db, 7)
	if points != 0 || froze != 0 {
		t.Fatalf("points/froze = %d/%d, want 0/0 after approve", points, froze)
	}

	// status/audited_at/audited_by are written in the same conditional UPDATE.
	row := readCash(t, db, applied.ID)
	if row.Status != int8(StatusPaid) || row.AuditedBy != 42 || row.AuditedAt == nil {
		t.Fatalf("cash row status/audited_by/audited_at = %d/%d/%v, want 1/42/non-nil",
			row.Status, row.AuditedBy, row.AuditedAt)
	}

	rows := readPointsLog(t, db)
	if len(rows) != 1 {
		t.Fatalf("points_log rows = %d, want 1", len(rows))
	}
	r := rows[0]
	if r.UserID != 7 || r.Points != -3000 || r.BizType != "cash_withdraw" || r.BizID != strconv.FormatInt(applied.ID, 10) {
		t.Fatalf("ledger row = %+v, want user_id=7 points=-3000 biz_type=cash_withdraw biz_id=%d", r, applied.ID)
	}
	wantKey := ledger.BuildIdempotencyKey(BizTypeCashWithdraw, 7, "cash:"+strconv.FormatInt(applied.ID, 10))
	if r.IdempotencyKey != wantKey {
		t.Fatalf("idempotency_key = %q, want %q", r.IdempotencyKey, wantKey)
	}
}

// testCancelUnfreezesNoLedgerStatus3 asserts cancel returns the frozen points
// without writing any ledger row and leaves the row status=3 with audited_by
// untouched.
func testCancelUnfreezesNoLedgerStatus3(t *testing.T) {
	db := openCashTestDB(t)
	seedUser(t, db, 7, 3000, 0)
	svc := newGormService(t, db)

	applied, err := svc.Apply(context.Background(), 7, 3000, "b", "n", "p")
	if err != nil {
		t.Fatalf("Apply err = %v", err)
	}

	v, err := svc.Cancel(context.Background(), 7, applied.ID)
	if err != nil {
		t.Fatalf("Cancel err = %v, want nil", err)
	}
	if v.Status != StatusCanceled {
		t.Fatalf("status = %v, want canceled", v.Status)
	}

	points, froze := readAccount(t, db, 7)
	if points != 3000 || froze != 0 {
		t.Fatalf("points/froze = %d/%d, want 3000/0 after cancel", points, froze)
	}

	if rows := readPointsLog(t, db); len(rows) != 0 {
		t.Fatalf("points_log rows = %d, want 0 (cancel must not settle)", len(rows))
	}

	row := readCash(t, db, applied.ID)
	if row.Status != int8(StatusCanceled) || row.AuditedBy != 0 {
		t.Fatalf("cash status/audited_by = %d/%d, want 3/0", row.Status, row.AuditedBy)
	}
}

// testConcurrentApproveCancelExactlyOneWins races approve against cancel and
// asserts the G4 contract: exactly one transition wins, the loser gets
// cash_not_pending (422), and the terminal state agrees with the winner.
func testConcurrentApproveCancelExactlyOneWins(t *testing.T) {
	db := openCashTestDB(t)
	seedUser(t, db, 7, 3000, 0)
	svc := newGormService(t, db)

	applied, err := svc.Apply(context.Background(), 7, 3000, "b", "n", "p")
	if err != nil {
		t.Fatalf("Apply err = %v", err)
	}

	type outcome struct {
		name string
		err  error
	}
	outcomes := make(chan outcome, 2)
	var wg sync.WaitGroup
	for _, f := range []struct {
		name string
		run  func() error
	}{
		{"approve", func() error { _, err := svc.Approve(context.Background(), applied.ID, 1); return err }},
		{"cancel", func() error { _, err := svc.Cancel(context.Background(), 7, applied.ID); return err }},
	} {
		wg.Add(1)
		go func(f struct {
			name string
			run  func() error
		}) {
			defer wg.Done()
			outcomes <- outcome{f.name, f.run()}
		}(f)
	}
	wg.Wait()
	close(outcomes)

	wins, notPending := 0, 0
	for o := range outcomes {
		switch {
		case o.err == nil:
			wins++
		case errors.Is(o.err, ErrCashNotPending):
			notPending++
			if code := Code(o.err); code != "cash_not_pending" {
				t.Fatalf("loser code = %q, want cash_not_pending", code)
			}
			if http := HTTPStatus(o.err); http != 422 {
				t.Fatalf("loser http = %d, want 422", http)
			}
		default:
			t.Fatalf("unexpected outcome %s err = %v", o.name, o.err)
		}
	}
	if wins != 1 || notPending != 1 {
		t.Fatalf("wins/not_pending = %d/%d, want 1/1", wins, notPending)
	}

	// The terminal state must agree with whichever transition won.
	row := readCash(t, db, applied.ID)
	points, froze := readAccount(t, db, 7)
	logs := readPointsLog(t, db)
	switch Status(row.Status) {
	case StatusPaid:
		if points != 0 || froze != 0 {
			t.Fatalf("after approve win: points/froze = %d/%d, want 0/0", points, froze)
		}
		if len(logs) != 1 || logs[0].Points != -3000 {
			t.Fatalf("ledger after approve win = %+v, want one -3000 row", logs)
		}
	case StatusCanceled:
		if points != 3000 || froze != 0 {
			t.Fatalf("after cancel win: points/froze = %d/%d, want 3000/0", points, froze)
		}
		if len(logs) != 0 {
			t.Fatalf("ledger after cancel win = %d rows, want 0", len(logs))
		}
	default:
		t.Fatalf("terminal status = %v, want paid or canceled", Status(row.Status))
	}
}

// testSettleFailureRollsBackStatus injects a ledger failure into approve and
// asserts the single-transaction contract: the status 0→1 update rolls back
// with the settle, so the row stays pending and no ledger row is written.
func testSettleFailureRollsBackStatus(t *testing.T) {
	db := openCashTestDB(t)
	seedUser(t, db, 7, 3000, 0)
	svc := newGormService(t, db)

	applied, err := svc.Apply(context.Background(), 7, 3000, "b", "n", "p")
	if err != nil {
		t.Fatalf("Apply err = %v", err)
	}

	// Drain the frozen balance so settleFrozen hits points_froze < amount.
	if err := db.Exec("UPDATE user SET points_froze = 0 WHERE id = ?", 7).Error; err != nil {
		t.Fatalf("tamper frozen: %v", err)
	}

	if _, err := svc.Approve(context.Background(), applied.ID, 1); err == nil {
		t.Fatal("Approve err = nil, want a settle failure")
	}

	// The status change must have rolled back with the failed settle.
	row := readCash(t, db, applied.ID)
	if row.Status != int8(StatusPending) || row.AuditedAt != nil || row.AuditedBy != 0 {
		t.Fatalf("cash row after failed approve = status %d audited_at %v audited_by %d, want 0/nil/0",
			row.Status, row.AuditedAt, row.AuditedBy)
	}
	if logs := readPointsLog(t, db); len(logs) != 0 {
		t.Fatalf("points_log rows = %d, want 0 after rolled-back settle", len(logs))
	}
}

// ——— 读取路径 ———

// TestGormStoreRejectUnfreezes pins the third mutually-exclusive transition:
// reject advances status 0→2, sets audited_by, unfreezes the points and writes
// no ledger row.
func TestGormStoreRejectUnfreezes(t *testing.T) {
	db := openCashTestDB(t)
	seedUser(t, db, 7, 3000, 0)
	svc := newGormService(t, db)

	applied, err := svc.Apply(context.Background(), 7, 3000, "b", "n", "p")
	if err != nil {
		t.Fatalf("Apply err = %v", err)
	}

	v, err := svc.Reject(context.Background(), applied.ID, 42)
	if err != nil {
		t.Fatalf("Reject err = %v, want nil", err)
	}
	if v.Status != StatusRejected {
		t.Fatalf("status = %v, want rejected", v.Status)
	}

	points, froze := readAccount(t, db, 7)
	if points != 3000 || froze != 0 {
		t.Fatalf("points/froze = %d/%d, want 3000/0 after reject", points, froze)
	}
	if rows := readPointsLog(t, db); len(rows) != 0 {
		t.Fatalf("points_log rows = %d, want 0 (reject must not settle)", len(rows))
	}
	row := readCash(t, db, applied.ID)
	if row.Status != int8(StatusRejected) || row.AuditedBy != 42 || row.AuditedAt == nil {
		t.Fatalf("cash status/audited_by/audited_at = %d/%d/%v, want 2/42/non-nil",
			row.Status, row.AuditedBy, row.AuditedAt)
	}
}

// TestGormStoreFindAndOwn pins the adapter's read path: the money decimal
// string round-trips to cents, and FindOwn merges "not found / not yours".
func TestGormStoreFindAndOwn(t *testing.T) {
	db := openCashTestDB(t)
	seedUser(t, db, 7, 3000, 0)
	svc := newGormService(t, db)

	applied, err := svc.Apply(context.Background(), 7, 3000, "工商银行", "6222000000000000", "张三")
	if err != nil {
		t.Fatalf("Apply err = %v", err)
	}

	store := NewGormStore(db)
	got, found, err := store.Find(context.Background(), applied.ID)
	if err != nil || !found {
		t.Fatalf("Find = found=%v err=%v, want found", found, err)
	}
	if got.MoneyCents != 30000 || got.Status != StatusPending || got.BankName != "工商银行" {
		t.Fatalf("Find = %+v, want moneyCents=30000 status=pending bank=工商银行", got)
	}

	if _, found, err := store.FindOwn(context.Background(), applied.ID, 8); err != nil || found {
		t.Fatalf("FindOwn(other user) = found=%v err=%v, want not found", found, err)
	}
	if _, found, err := store.FindOwn(context.Background(), applied.ID, 7); err != nil || !found {
		t.Fatalf("FindOwn(owner) = found=%v err=%v, want found", found, err)
	}
	if _, found, err := store.Find(context.Background(), 99999); err != nil || found {
		t.Fatalf("Find(missing) = found=%v err=%v, want not found", found, err)
	}
}
