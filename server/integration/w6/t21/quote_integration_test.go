// Package w6t21 is the wave-6 cross-package integration slice for the
// read-only quote module (server/service/trade/quote, D09 recharge-order
// pricing). quote is a pure package (no Store, no Service); this package
// drives it from an external package and wires its output into the real
// `payment_order` table shape, verifying the pricing contract end to end.
//
// The slice asserts the parts quote owns, nothing more:
//
//   - 精确金额（A04/B）: amounts travel as int64 cents or decimal strings,
//     never float64. "0.29" is exactly 29 cents, so points = 100×29/100 = 29;
//     v11's float path (int)(scale * 0.29) truncates to 28 — Go keeps the
//     documented tightening (see wave5 R07 P2 note).
//   - 积分报价: points = scale × original-yuan, truncated toward zero. A coupon
//     only reduces cash, never points, so points are quoted on the original
//     amount; this slice has no coupon, so original == input amount.
//   - 应付金额: the DB column `payment_order.price` is decimal(12,2) and is
//     written with quote.FormatCents (fixed two decimals, "10.00"); the API
//     `price` field is QuoteResult.Price (YuanAmount::normalize semantics:
//     "10" for whole yuan, "10.5" otherwise) — the string input the future
//     int|float JSON conversion consumes.
//   - 最低充值额: min>0 and amount<min returns quote.ErrValidationFailed with
//     machine code "validation_failed" (HTTP 422) and writes no row.
//
// Not integrated here (dependencies not yet built, see "待联调" at the bottom):
// OrderService.CreateOrder, coupon pricing/reserve, order-code collision retry,
// config.pay.min/scale reading, the QuoteResult.Price→int|float JSON form, and
// A02's "no pay_url / no payment driver".
package w6t21

import (
	"errors"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/quote"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// priceShape is the fixed-two-decimal form every DB-ready price must satisfy
// (payment_order.price is decimal(12,2)).
var priceShape = regexp.MustCompile(`^\d+\.\d{2}$`)

// paymentOrderRow mirrors the payment_order columns the recharge-order pricing
// slice touches (database/migrations/20260910000009_create_points_trade_tables.php:92-119):
// id (bigint unsigned), user_id, status tinyint (0/1/2), code varchar(30)
// unique, price decimal(12,2), points int, pay_type varchar(20).
type paymentOrderRow struct {
	ID      int64  `gorm:"column:id"`
	UserID  int64  `gorm:"column:user_id"`
	Status  int8   `gorm:"column:status"`
	Code    string `gorm:"column:code"`
	Price   string `gorm:"column:price"`
	Points  int64  `gorm:"column:points"`
	PayType string `gorm:"column:pay_type"`
}

// newFixture opens a temp-file SQLite database and creates the payment_order
// table. `price` is declared TEXT because SQLite has no decimal(12,2) affinity
// that preserves trailing zeros ("10.00" would be coerced to 10.0); MySQL's
// decimal(12,2) stores the same two-decimal literal, so the column holds the
// exact string quote.FormatCents produces. `uk_code` mirrors the real unique
// index the future OrderService's collision-retry loop relies on. All data is
// synthetic and lives in t.TempDir().
func newFixture(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "quote.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	stmts := []string{
		`CREATE TABLE payment_order (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL DEFAULT 0,
			status INTEGER NOT NULL DEFAULT 0,
			code TEXT NOT NULL DEFAULT '',
			price TEXT NOT NULL DEFAULT '0.00',
			points INTEGER NOT NULL DEFAULT 0,
			pay_type TEXT NOT NULL DEFAULT '',
			created_at DATETIME
		)`,
		`CREATE UNIQUE INDEX uk_code ON payment_order (code)`,
	}
	for _, s := range stmts {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create payment_order schema: %v", err)
		}
	}
	return db
}

// placeOrder is the recharge-order pricing wiring the future
// OrderService.CreateOrder will own: it runs the read-only quote against the
// amount/scale/min and, on success, persists a status=0 payment_order row with
// the DB-ready price (quote.FormatCents) and the credited points. On a quote
// error it returns the zero result and writes no row. The order code is taken
// as given (code generation + collision retry belong to the not-yet-built
// OrderService, not to quote).
func placeOrder(db *gorm.DB, userID int64, amountCents, scale, minCents int64, code string) (quote.QuoteResult, int64, error) {
	q, err := quote.Quote(amountCents, scale, minCents)
	if err != nil {
		return quote.QuoteResult{}, 0, err
	}
	row := paymentOrderRow{
		UserID:  userID,
		Status:  0,
		Code:    code,
		Price:   quote.FormatCents(q.AmountCents),
		Points:  q.Points,
		PayType: "alipay", // synthetic driver id; driver selection is placeOrder's job, not quote's.
	}
	if err := db.Table("payment_order").Create(&row).Error; err != nil {
		return quote.QuoteResult{}, 0, err
	}
	return q, row.ID, nil
}

func readOrder(t *testing.T, db *gorm.DB, id int64) paymentOrderRow {
	t.Helper()
	var row paymentOrderRow
	if err := db.Table("payment_order").Where("id = ?", id).Take(&row).Error; err != nil {
		t.Fatalf("read payment_order id=%d: %v", id, err)
	}
	return row
}

// TestD09 is the 09-trade domain entry; G02 is the recharge-order pricing
// acceptance (domain spec 09-trade.md G2, "充值下单定价").
func TestD09(t *testing.T) {
	t.Run("G02", func(t *testing.T) {
		t.Run("recharge_pricing_persisted", testG02RechargePricingPersisted)
		t.Run("exact_amount_no_float_drift", testG02ExactAmountNoFloatDrift)
		t.Run("below_min_validation_failed_no_row", testG02BelowMinValidationFailedNoRow)
		t.Run("price_decimal_12_2_boundary", testG02PriceDecimalBoundary)
	})
}

// testG02RechargePricingPersisted verifies the G2 recharge pricing end to end:
// amount 10.00 元 × scale 100 → points 1000, DB price "10.00", API price "10",
// status=0, code/user_id preserved.
func testG02RechargePricingPersisted(t *testing.T) {
	db := newFixture(t)
	const uid int64 = 7

	q, id, err := placeOrder(db, uid, 1000, 100, 100, "W20261215000001")
	if err != nil {
		t.Fatalf("placeOrder: %v", err)
	}
	if id == 0 {
		t.Fatal("placeOrder returned id 0, want a persisted row")
	}
	if q.AmountCents != 1000 || q.Points != 1000 || q.Price != "10" {
		t.Fatalf("quote = %+v, want amount=1000 points=1000 price=%q", q, "10")
	}

	row := readOrder(t, db, id)
	if row.UserID != uid || row.Status != 0 || row.Code != "W20261215000001" {
		t.Fatalf("row = %+v, want uid=%d status=0 code set", row, uid)
	}
	if row.Price != "10.00" {
		t.Fatalf("row.Price = %q, want %q (decimal(12,2) fixed form)", row.Price, "10.00")
	}
	if row.Points != 1000 {
		t.Fatalf("row.Points = %d, want 1000", row.Points)
	}
	// The API `price` field is the normalized int form for whole yuan
	// (v11 YuanAmount::normalize(10.00) -> int 10).
	if q.Price != "10" {
		t.Fatalf("api price = %q, want %q", q.Price, "10")
	}
}

// testG02ExactAmountNoFloatDrift verifies A04/B at the DB boundary: "0.29" is
// exactly 29 cents and yields points 29 (not v11's float-truncated 28), and the
// price round-trips as "0.29" through the decimal column.
func testG02ExactAmountNoFloatDrift(t *testing.T) {
	db := newFixture(t)

	cents, ok := quote.Parse("0.29")
	if !ok || cents != 29 {
		t.Fatalf("Parse(%q) = (%d, %v), want (29, true)", "0.29", cents, ok)
	}

	q, id, err := placeOrder(db, 9, cents, 100, 0, "W20261215000002")
	if err != nil {
		t.Fatalf("placeOrder: %v", err)
	}
	if q.Points != 29 {
		t.Fatalf("points = %d, want 29 (exact integer, not v11 float 28)", q.Points)
	}
	if q.Price != "0.29" {
		t.Fatalf("api price = %q, want %q", q.Price, "0.29")
	}

	row := readOrder(t, db, id)
	if row.Price != "0.29" || row.Points != 29 {
		t.Fatalf("row = %+v, want price %q points 29", row, "0.29")
	}
}

// testG02BelowMinValidationFailedNoRow verifies the minimum-recharge negative
// case: amount below min returns ErrValidationFailed with machine code
// "validation_failed" (HTTP 422) and writes no payment_order row.
func testG02BelowMinValidationFailedNoRow(t *testing.T) {
	db := newFixture(t)

	q, id, err := placeOrder(db, 11, 400, 100, 500, "W20261215000003")
	if !errors.Is(err, quote.ErrValidationFailed) {
		t.Fatalf("err = %v, want ErrValidationFailed", err)
	}
	if got := quote.Code(err); got != "validation_failed" {
		t.Fatalf("Code(err) = %q, want %q", got, "validation_failed")
	}
	if id != 0 || q != (quote.QuoteResult{}) {
		t.Fatalf("below-min returned id=%d q=%+v, want zero result", id, q)
	}

	var n int64
	if err := db.Table("payment_order").Count(&n).Error; err != nil {
		t.Fatalf("count payment_order: %v", err)
	}
	if n != 0 {
		t.Fatalf("payment_order has %d rows, want 0 (below-min must not persist)", n)
	}
}

// testG02PriceDecimalBoundary verifies quote.FormatCents always emits the fixed
// two-decimal form decimal(12,2) requires, up to the column width, and that the
// maximum value round-trips exactly.
func testG02PriceDecimalBoundary(t *testing.T) {
	db := newFixture(t)

	cases := []struct {
		cents int64
		want  string
	}{
		{999999999999, "9999999999.99"}, // 10 integer digits + 2 fraction = 12 total
		{123456789012, "1234567890.12"},
		{7, "0.07"},
		{5, "0.05"},
	}
	for _, c := range cases {
		got := quote.FormatCents(c.cents)
		if got != c.want {
			t.Fatalf("FormatCents(%d) = %q, want %q", c.cents, got, c.want)
		}
		if !priceShape.MatchString(got) {
			t.Fatalf("FormatCents(%d) = %q, not fixed-two-decimal", c.cents, got)
		}
		if len(got) > 13 { // "9999999999.99" is 13 chars incl. the dot
			t.Fatalf("FormatCents(%d) = %q exceeds decimal(12,2) width", c.cents, got)
		}
	}

	// The decimal(12,2) maximum round-trips through the table unchanged.
	_, id, err := placeOrder(db, 12, 999999999999, 1, 0, "W20261215000004")
	if err != nil {
		t.Fatalf("placeOrder(max): %v", err)
	}
	if row := readOrder(t, db, id); row.Price != "9999999999.99" {
		t.Fatalf("max price read back = %q, want %q", row.Price, "9999999999.99")
	}
}
