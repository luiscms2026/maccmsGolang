// Package d09 is the cross-package D09 integration slice. It owns the two
// 09-trade↔18-points business scenarios that the domain specs put at the
// package boundary rather than inside any one service, plus the A02
// "payment is config-only" route-absence negatives:
//
//   - G06 (cases.tsv:66, domains/09-trade.md:131): the group-upgrade
//     transaction (service/trade/upgrade) composes with the REAL 18-domain
//     points ledger (service/points/ledger.GormStore over an isolated SQLite
//     database) so that two concurrent same-key GROUP_UPGRADE deductions of
//     -100 from a 100-point balance leave the balance non-negative, exactly
//     one points_log row, and the replay returns the first-comer's result.
//   - G07 (cases.tsv:67, domains/09-trade.md:133): the A04/B wallet is the
//     points ledger itself — two concurrent same-key -60 deductions from 100
//     leave balance 40 with exactly one row, a different-key -60 is then
//     rejected with points_insufficient_balance and leaves points/frozen and
//     the ledger untouched, and no separate money/currency account is built.
//   - A02 negatives (V36838/V36906 /api/trade/pay/notify/:driver,
//     V39075/V39139/V39174 /admin/payment-callbacks): these v11 payment-
//     callback routes are A02-excluded and must not be registered. Each trade
//     package's Init*Router is mounted on a gin test engine, and the excluded
//     paths are asserted absent (404) with payment_order.status unchanged.
//
// Everything runs with synthetic data over an isolated in-memory SQLite
// database (t.TempDir()); no MySQL, Valkey, network or real credentials are
// touched, so the suite runs under `--network none`. The per-branch unit
// semantics stay in their owning packages (service/trade/upgrade,
// service/points/ledger, service/trade/order); this slice only asserts the
// cross-package contract where upgrade's transaction meets the real ledger and
// where the mounted routers do not register the A02-excluded payment paths.
package d09

import (
	"path/filepath"
	"sync"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// schemaDDL is the synthetic SQLite shape of the two tables the G06/G07 slices
// share, structurally identical to the v11 `user` and `points_log` columns and
// to service/points/ledger's own gorm_store_test schema: `user` carries only
// the two value columns points / points_froze (A04/B — no money/balance/wallet
// column), and points_log carries the signed delta, balance_after and the
// uk_idempotency_key unique index that backs the replay rule.
var schemaDDL = []string{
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
}

// openDB opens a temp-file SQLite database with the synthetic schema.
// `_txlock=immediate` acquires the write lock at BEGIN (the closest SQLite
// analogue to MySQL row-level locking) and busy_timeout makes concurrent
// transactions wait instead of failing, so the concurrent replay/deduction
// tests genuinely overlap their conditional-update / unique-index paths.
func openDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "d09.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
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

func userPoints(t *testing.T, db *gorm.DB, id int64) int64 {
	t.Helper()
	var pts int64
	if err := db.Raw("SELECT points FROM user WHERE id = ?", id).Row().Scan(&pts); err != nil {
		t.Fatalf("userPoints(%d): %v", id, err)
	}
	return pts
}

func userFrozen(t *testing.T, db *gorm.DB, id int64) int64 {
	t.Helper()
	var f int64
	if err := db.Raw("SELECT points_froze FROM user WHERE id = ?", id).Row().Scan(&f); err != nil {
		t.Fatalf("userFrozen(%d): %v", id, err)
	}
	return f
}

func countPointsLog(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM points_log").Row().Scan(&n); err != nil {
		t.Fatalf("count points_log: %v", err)
	}
	return n
}

// barrier releases only after n goroutines arrive, so n concurrent operations
// all pass the optimistic pre-check before any of them commits — exercising the
// true-concurrency conditional-update / unique-index path rather than a
// sequential short-circuit (the anti "顺序循环冒充并发" convention from
// v11 PointsConcurrencyTest.php).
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

// TestD09 is the D09 domain entry for this cross-package slice, so
// `go test ./... -run '^TestD09$'` exercises G06, G07 and the A02 route-absence
// negatives (the same convention as the per-package TestD09 entries and the
// contract100x packages).
func TestD09(t *testing.T) {
	t.Run("G06", func(t *testing.T) {
		t.Run("upgrade_deduction_single_row", testG06UpgradeDeduction)
		t.Run("concurrent_same_key_single_deduction", testG06ConcurrentSameKey)
		t.Run("insufficient_balance_rejected_no_grant", testG06InsufficientBalance)
	})
	t.Run("G07", func(t *testing.T) {
		t.Run("concurrent_same_key_deduct_60", testG07ConcurrentSameKey)
		t.Run("different_key_insufficient_rejected", testG07DifferentKeyInsufficientRejected)
		t.Run("wallet_is_points_ledger_not_money", testG07WalletIsPointsLedgerNotMoney)
	})
	t.Run("A02", func(t *testing.T) {
		t.Run("V36838_V36906_pay_notify", testA02PayNotifyAbsent)
		t.Run("V39075_V39139_V39174_payment_callbacks", testA02PaymentCallbacksAbsent)
	})
}
