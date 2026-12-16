package cards

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ——— 夹具 ———

// cardsSchemaDDL is the minimal synthetic schema for the GormStore regression
// tests, mirroring the v11 `user`, `points_log` and `card` column shapes. The
// ledger's GormStore drives `user`/`points_log`; this adapter drives `card`.
// money is decimal(12,2) in v11 and is carried as TEXT here so the two-decimal
// string round-trips without SQLite numeric coercion; used_at/created_at are
// datetime and round-trip as time.Time (the same treatment as the cash
// adapter's audited_at/created_at).
var cardsSchemaDDL = []string{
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
	`CREATE TABLE card (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		no TEXT NOT NULL DEFAULT '',
		password TEXT NOT NULL DEFAULT '',
		money TEXT NOT NULL DEFAULT '0.00',
		points INTEGER NOT NULL DEFAULT 0,
		use_status INTEGER NOT NULL DEFAULT 0,
		sale_status INTEGER NOT NULL DEFAULT 0,
		user_id INTEGER NOT NULL DEFAULT 0,
		used_at datetime NULL,
		created_at datetime NULL
	)`,
	`CREATE UNIQUE INDEX uk_no ON card (no)`,
}

// openCardsTestDB opens a temp-file SQLite database with the synthetic schema.
// `_txlock=immediate` acquires the write lock at BEGIN and busy_timeout makes
// concurrent transactions wait instead of failing, so a concurrent redemption
// race genuinely overlaps the conditional update.
func openCardsTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "cards.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	for _, s := range cardsSchemaDDL {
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

func seedCardRow(t *testing.T, db *gorm.DB, no, passwordHash, money string, points int64, useStatus, saleStatus int8) {
	t.Helper()
	now := time.Now()
	if err := db.Table("card").Create(&cardRow{
		No: no, Password: passwordHash, Money: money, Points: points,
		UseStatus: useStatus, SaleStatus: saleStatus, UserID: 0, CreatedAt: &now,
	}).Error; err != nil {
		t.Fatalf("seed card %q: %v", no, err)
	}
}

func readCard(t *testing.T, db *gorm.DB, no string) cardRow {
	t.Helper()
	var row cardRow
	if err := db.Table("card").Where("no = ?", no).Take(&row).Error; err != nil {
		t.Fatalf("read card %q: %v", no, err)
	}
	return row
}

func readAccount(t *testing.T, db *gorm.DB, id int64) (points, frozen int64) {
	t.Helper()
	if err := db.Raw("SELECT points, points_froze FROM user WHERE id = ?", id).Row().Scan(&points, &frozen); err != nil {
		t.Fatalf("read account %d: %v", id, err)
	}
	return points, frozen
}

// logRow is one points_log row as the GormStore's credit writes it.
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

// newGormService wires the real GormStore over the real ledger.GormStore via
// GormLedger (the two share the same *gorm.DB), so a redeem's card update and
// points credit are one DB transaction.
func newGormService(t *testing.T, db *gorm.DB, limiter Limiter, rate RateProvider) *Service {
	t.Helper()
	return New(NewGormStore(db), NewGormLedger(db), limiter, rate)
}

// ——— 验收（TestD09/G03） ———

// TestD09 is the 09-trade domain entry; G03 is the card-redemption acceptance
// (卡密核销互斥 + 防探测) exercised over the real GormStore + ledger.GormStore
// against a real SQL database (SQLite): first redeem credits points=5000 with
// use_status/sale_status both 1; a second redeem reports card_already_used;
// wrong password and unknown number both report card_invalid; the per-user
// rate limit precedes card lookup; and a credit failure rolls the card update
// back so the card can be retried.
func TestD09(t *testing.T) {
	t.Run("G03", func(t *testing.T) {
		t.Run("first_redeem_credits_5000_and_consumes", testFirstRedeemCredits5000AndConsumes)
		t.Run("second_redeem_card_already_used", testSecondRedeemCardAlreadyUsed)
		t.Run("wrong_password_and_unknown_both_card_invalid", testWrongPasswordAndUnknownBothCardInvalid)
		t.Run("rate_limit_by_user", testRateLimitByUser)
		t.Run("credit_failure_rolls_back_and_retry_succeeds", testCreditFailureRollsBackAndRetrySucceeds)
	})
}

func testFirstRedeemCredits5000AndConsumes(t *testing.T) {
	db := openCardsTestDB(t)
	seedUser(t, db, 42, 0, 0)
	seedCardRow(t, db, "CARD-5000", HashPassword("secret"), "100.00", 5000, 0, 0)
	svc := newGormService(t, db, nil, nil)

	got, err := svc.Redeem(context.Background(), 42, "CARD-5000", "secret")
	if err != nil {
		t.Fatalf("Redeem err = %v, want nil", err)
	}
	if got.No != "CARD-5000" || got.Points != 5000 {
		t.Fatalf("result = %+v, want {CARD-5000 5000}", got)
	}

	// Both statuses flip to 1 in the same conditional update (issue #1266).
	row := readCard(t, db, "CARD-5000")
	if row.UseStatus != 1 || row.SaleStatus != 1 {
		t.Fatalf("use_status/sale_status = %d/%d, want 1/1", row.UseStatus, row.SaleStatus)
	}
	if row.UserID != 42 || row.UsedAt == nil {
		t.Fatalf("user_id/used_at = %d/%v, want 42/non-nil", row.UserID, row.UsedAt)
	}

	// The ledger credited 5000 points (never a conversion of money=100.00).
	points, froze := readAccount(t, db, 42)
	if points != 5000 || froze != 0 {
		t.Fatalf("points/points_froze = %d/%d, want 5000/0", points, froze)
	}

	logs := readPointsLog(t, db)
	if len(logs) != 1 {
		t.Fatalf("points_log rows = %d, want 1", len(logs))
	}
	r := logs[0]
	if r.UserID != 42 || r.Points != 5000 || r.BizType != BizTypeCardRedeem || r.BizID != "CARD-5000" || r.Remarks != "卡密充值" {
		t.Fatalf("ledger row = %+v, want user=42 points=5000 biz=card_redeem biz_id=CARD-5000 remark=卡密充值", r)
	}
	wantKey := ledger.BuildIdempotencyKey(BizTypeCardRedeem, 42, "card:CARD-5000")
	if r.IdempotencyKey != wantKey {
		t.Fatalf("idempotency_key = %q, want %q", r.IdempotencyKey, wantKey)
	}
}

func testSecondRedeemCardAlreadyUsed(t *testing.T) {
	db := openCardsTestDB(t)
	seedUser(t, db, 42, 0, 0)
	seedCardRow(t, db, "CARD-U", HashPassword("pw"), "1.00", 100, 0, 0)
	svc := newGormService(t, db, nil, nil)

	if _, err := svc.Redeem(context.Background(), 42, "CARD-U", "pw"); err != nil {
		t.Fatalf("first Redeem err = %v, want nil", err)
	}

	_, err := svc.Redeem(context.Background(), 42, "CARD-U", "pw")
	if !errors.Is(err, ErrCardAlreadyUsed) {
		t.Fatalf("second Redeem err = %v, want ErrCardAlreadyUsed", err)
	}
	if Code(err) != CodeCardAlreadyUsed {
		t.Fatalf("code = %q, want %q", Code(err), CodeCardAlreadyUsed)
	}

	// The second attempt must not credit again.
	if logs := readPointsLog(t, db); len(logs) != 1 {
		t.Fatalf("points_log rows = %d, want 1 (no double credit)", len(logs))
	}
}

func testWrongPasswordAndUnknownBothCardInvalid(t *testing.T) {
	db := openCardsTestDB(t)
	seedUser(t, db, 42, 0, 0)
	seedCardRow(t, db, "CARD-W", HashPassword("right"), "1.00", 100, 0, 0)
	svc := newGormService(t, db, nil, nil)

	// Wrong password on an existing card.
	_, err := svc.Redeem(context.Background(), 42, "CARD-W", "wrong")
	if !errors.Is(err, ErrCardInvalid) {
		t.Fatalf("wrong-password err = %v, want ErrCardInvalid", err)
	}
	if Code(err) != CodeCardInvalid {
		t.Fatalf("wrong-password code = %q, want %q", Code(err), CodeCardInvalid)
	}

	// Unknown card number — same code (anti-probe merge).
	_, err = svc.Redeem(context.Background(), 42, "NOPE", "pw")
	if !errors.Is(err, ErrCardInvalid) {
		t.Fatalf("unknown-no err = %v, want ErrCardInvalid", err)
	}
	if Code(err) != CodeCardInvalid {
		t.Fatalf("unknown-no code = %q, want %q", Code(err), CodeCardInvalid)
	}

	// Neither path consumed the card nor credited the ledger.
	row := readCard(t, db, "CARD-W")
	if row.UseStatus != 0 {
		t.Fatalf("use_status = %d, want 0 (wrong password must not consume)", row.UseStatus)
	}
	if logs := readPointsLog(t, db); len(logs) != 0 {
		t.Fatalf("points_log rows = %d, want 0", len(logs))
	}
}

func testRateLimitByUser(t *testing.T) {
	db := openCardsTestDB(t)
	seedUser(t, db, 1, 0, 0)
	seedUser(t, db, 2, 0, 0)
	seedCardRow(t, db, "CARD-1", HashPassword("pw"), "1.00", 100, 0, 0)
	seedCardRow(t, db, "CARD-2", HashPassword("pw"), "1.00", 100, 0, 0)
	svc := newGormService(t, db, newCountingLimiter(), func() RateConfig {
		return RateConfig{Max: 1, Window: 60}
	})

	// First attempt (user 1) succeeds.
	if _, err := svc.Redeem(context.Background(), 1, "CARD-1", "pw"); err != nil {
		t.Fatalf("first redeem: %v", err)
	}
	// Second attempt by the same user is rate-limited before touching CARD-2.
	_, err := svc.Redeem(context.Background(), 1, "CARD-2", "pw")
	if !errors.Is(err, ErrTooManyRequests) {
		t.Fatalf("err = %v, want ErrTooManyRequests", err)
	}
	if Code(err) != CodeTooManyRequests {
		t.Fatalf("code = %q, want %q", Code(err), CodeTooManyRequests)
	}
	// Rate limit short-circuits before the card lookup, so CARD-2 is untouched.
	row := readCard(t, db, "CARD-2")
	if row.UseStatus != 0 {
		t.Fatalf("use_status = %d, want 0 (rate limit must precede lookup)", row.UseStatus)
	}
	// A different user has a separate bucket.
	if _, err := svc.Redeem(context.Background(), 2, "CARD-2", "pw"); err != nil {
		t.Fatalf("other user must not be rate limited: %v", err)
	}
}

func testCreditFailureRollsBackAndRetrySucceeds(t *testing.T) {
	db := openCardsTestDB(t)
	seedCardRow(t, db, "CARD-R", HashPassword("pw"), "100.00", 5000, 0, 0)
	// User 9 deliberately missing: the ledger's positive credit
	// `UPDATE user SET points = points + ? WHERE id = ?` matches 0 rows and
	// returns not_found, which must roll the card update back.
	svc := newGormService(t, db, nil, nil)

	_, err := svc.Redeem(context.Background(), 9, "CARD-R", "pw")
	if err == nil {
		t.Fatal("Redeem err = nil, want a ledger credit failure")
	}
	if ledger.Code(err) != "not_found" {
		t.Fatalf("credit error code = %q, want not_found", ledger.Code(err))
	}

	// The conditional card update rolled back with the failed credit.
	row := readCard(t, db, "CARD-R")
	if row.UseStatus != 0 || row.SaleStatus != 0 || row.UserID != 0 || row.UsedAt != nil {
		t.Fatalf("card state after failed credit = use=%d sale=%d user=%d used_at=%v, want untouched unused",
			row.UseStatus, row.SaleStatus, row.UserID, row.UsedAt)
	}
	if logs := readPointsLog(t, db); len(logs) != 0 {
		t.Fatalf("points_log rows = %d, want 0 after rolled-back credit", len(logs))
	}

	// The account now exists; a retry succeeds.
	seedUser(t, db, 9, 0, 0)
	got, err := svc.Redeem(context.Background(), 9, "CARD-R", "pw")
	if err != nil {
		t.Fatalf("retry Redeem: %v", err)
	}
	if got.Points != 5000 {
		t.Fatalf("retry points = %d, want 5000", got.Points)
	}
	row = readCard(t, db, "CARD-R")
	if row.UseStatus != 1 || row.SaleStatus != 1 {
		t.Fatalf("retry card status = %d/%d, want 1/1", row.UseStatus, row.SaleStatus)
	}
	if points, _ := readAccount(t, db, 9); points != 5000 {
		t.Fatalf("retry account points = %d, want 5000", points)
	}
}

// ——— 适配器读取/并发路径 ———

// TestGormStoreFindByNoIsCaseInsensitive pins the _ci-collation lookup: a
// lowercase card number resolves to the canonical stored row.
func TestGormStoreFindByNoIsCaseInsensitive(t *testing.T) {
	db := openCardsTestDB(t)
	seedCardRow(t, db, "CARD-ABC", HashPassword("pw"), "1.00", 100, 0, 0)

	store := NewGormStore(db)
	got, err := store.FindByNo(context.Background(), "card-abc")
	if err != nil {
		t.Fatalf("FindByNo: %v", err)
	}
	if got == nil || got.No != "CARD-ABC" {
		t.Fatalf("FindByNo(card-abc) = %+v, want CARD-ABC", got)
	}
	if _, err := store.FindByNo(context.Background(), "NOPE"); err != nil {
		t.Fatalf("FindByNo(missing): %v", err)
	}
}

// TestGormStoreConsumeConcurrentMutualExclusion races two redemptions of the
// same card over the real GormStore and asserts exactly one succeeds and one
// reports card_already_used — the conditional update's mutual exclusion, not
// the in-memory lock.
func TestGormStoreConsumeConcurrentMutualExclusion(t *testing.T) {
	db := openCardsTestDB(t)
	seedUser(t, db, 1, 0, 0)
	seedCardRow(t, db, "CARD-X", HashPassword("pw"), "1.00", 5000, 0, 0)
	svc := newGormService(t, db, nil, nil)

	const n = 4
	results := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() {
			_, err := svc.Redeem(context.Background(), 1, "CARD-X", "pw")
			results <- err
		}()
	}

	success, alreadyUsed := 0, 0
	for i := 0; i < n; i++ {
		switch err := <-results; {
		case err == nil:
			success++
		case errors.Is(err, ErrCardAlreadyUsed):
			alreadyUsed++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if success != 1 || alreadyUsed != n-1 {
		t.Fatalf("success/alreadyUsed = %d/%d, want 1/%d", success, alreadyUsed, n-1)
	}
	if logs := readPointsLog(t, db); len(logs) != 1 {
		t.Fatalf("points_log rows = %d, want 1 (exactly one credit)", len(logs))
	}
}
