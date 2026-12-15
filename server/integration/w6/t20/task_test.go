package t20

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/task"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB opens a temp-file SQLite database with the minimal `task` and
// `task_log` column shapes the claim transition touches (v11
// 20260910000009_create_points_trade_tables.php). All data is synthetic; the
// file lives in t.TempDir(). `_txlock=immediate` acquires the write lock at
// BEGIN and busy_timeout makes concurrent writers wait, the closest SQLite
// analogue to MySQL row locking, so the ClaimLog conditional update genuinely
// serializes racing claims.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "t20.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
		// Only the columns task.Repository touches (id, type, name, points,
		// status), mirroring the v11 task shape.
		`CREATE TABLE task (
			id INTEGER PRIMARY KEY,
			name TEXT NOT NULL DEFAULT '',
			type INTEGER NOT NULL DEFAULT 1,
			points INTEGER NOT NULL DEFAULT 0,
			status INTEGER NOT NULL DEFAULT 1
		)`,
		// task_log: the unique (user_id, task_id, log_date) key and the
		// status/points/claimed_at columns the claim transition reads/writes.
		`CREATE TABLE task_log (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL DEFAULT 0,
			task_id INTEGER NOT NULL DEFAULT 0,
			log_date TEXT NOT NULL,
			status INTEGER NOT NULL DEFAULT 0,
			points INTEGER NOT NULL DEFAULT 0,
			claimed_at DATETIME,
			UNIQUE (user_id, task_id, log_date)
		)`,
	}
	for _, s := range stmts {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}
	return db
}

// harness bundles the real task.Service with the GORM repository and the
// ledger service it is wired to, so tests drive the full cross-module flow.
type harness struct {
	db    *gorm.DB
	svc   *task.Service
	store *ledger.MemoryStore
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	db := newTestDB(t)
	store := ledger.NewMemoryStore()
	svc := task.New(NewRepository(db), NewLedgerBridge(ledger.New(store, nil, nil)))
	return &harness{db: db, svc: svc, store: store}
}

// claim runs one Claim in its own transaction context (Repository.ClaimLog and
// LedgerBridge.Record share a single SQL transaction). Every call gets a fresh
// slot, so concurrent claims stay independent.
func (h *harness) claim(ctx context.Context, userID, taskID int64) (*task.ClaimResult, error) {
	return h.svc.Claim(WithClaimTx(ctx), userID, taskID)
}

// seedTask inserts one synthetic task row with an explicit id. status follows
// v11 (0=disabled, 1=enabled); only enabled tasks are claimable.
func seedTask(t *testing.T, db *gorm.DB, id int64, typ task.TaskType, name string, points int64, status int) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO task (id, name, type, points, status) VALUES (?, ?, ?, ?, ?)`,
		id, name, int(typ), points, status,
	).Error; err != nil {
		t.Fatalf("seed task %d: %v", id, err)
	}
}

// seedTaskLog inserts one synthetic task_log row.
func seedTaskLog(t *testing.T, db *gorm.DB, userID, taskID int64, logDate string, status task.Status, points int64) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO task_log (user_id, task_id, log_date, status, points) VALUES (?, ?, ?, ?, ?)`,
		userID, taskID, logDate, int(status), points,
	).Error; err != nil {
		t.Fatalf("seed task_log (%d,%d,%s): %v", userID, taskID, logDate, err)
	}
}

// logState is the DB snapshot of one task_log row after a claim.
type logState struct {
	Status    int64      `gorm:"column:status"`
	Points    int64      `gorm:"column:points"`
	ClaimedAt *time.Time `gorm:"column:claimed_at"`
}

// readTaskLog reads the task_log row for this user/task/period, failing the
// test when the row is absent.
func readTaskLog(t *testing.T, db *gorm.DB, userID, taskID int64, logDate string) logState {
	t.Helper()
	var s logState
	if err := db.Table("task_log").
		Select("status, points, claimed_at").
		Where("user_id = ? AND task_id = ? AND log_date = ?", userID, taskID, logDate).
		Limit(1).
		Scan(&s).Error; err != nil {
		t.Fatalf("read task_log (%d,%d,%s): %v", userID, taskID, logDate, err)
	}
	return s
}

// ——— 端到端领取：真实库行翻转 + 真实台账桥接 ———

// TestClaimPersistsTransition drives a fresh claim over the real GORM adapter
// and the real ledger service, asserting the DB row actually flips 1→2 and the
// ledger bridge records exactly one task_reward row with the v11 parameters and
// returns balance_after. The in-memory unit fakes cannot observe any of this.
func TestClaimPersistsTransition(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	seedTask(t, h.db, 7, task.TypeOnboarding, "新手任务", 10, 1)
	seedTaskLog(t, h.db, 1, 7, task.OnboardingLogDate, task.StatusClaimable, 0)
	h.store.SeedUser(1, 100, 0)

	got, err := h.claim(ctx, 1, 7)
	if err != nil {
		t.Fatalf("Claim() error = %v", err)
	}
	if got.AlreadyClaimed || got.TaskID != 7 || got.Points != 10 {
		t.Fatalf("Claim() = %+v, want fresh task 7 with points 10", got)
	}
	if got.BalanceAfter == nil || *got.BalanceAfter != 110 {
		t.Fatalf("Claim() balance_after = %v, want 110", got.BalanceAfter)
	}

	// The row flipped in the database: status=2, points=10, claimed_at set.
	row := readTaskLog(t, h.db, 1, 7, task.OnboardingLogDate)
	if row.Status != int64(task.StatusClaimed) || row.Points != 10 || row.ClaimedAt == nil {
		t.Fatalf("task_log after claim = %+v, want status=2 points=10 claimed_at set", row)
	}

	// The ledger recorded exactly one task_reward row with the v11 parameters.
	rows := h.store.Rows()
	if len(rows) != 1 {
		t.Fatalf("ledger rows = %d, want 1", len(rows))
	}
	r := rows[0]
	if r.UserID != 1 || r.Delta != 10 || r.BalanceAfter != 110 ||
		r.BizType != ledger.BizTaskReward || r.BizID != "7" || r.Remark != "新手任务" {
		t.Fatalf("ledger row = %+v, want user 1 delta 10 balance 110 biz task_reward biz_id 7 remark 新手任务", r)
	}
}

// ——— 数据库级并发互斥 ———

// TestClaimConcurrentMutualExclusion is the integration-level D18 acceptance:
// two racing claims of the same claimable row against a real SQLite database
// (not an in-memory mutex) yield exactly one fresh claim and one
// already-claimed loser, the row ends at status=2, and the ledger records the
// reward exactly once. The guarded UPDATE — not a Go lock — is what serializes
// them here.
func TestClaimConcurrentMutualExclusion(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	seedTask(t, h.db, 7, task.TypeOnboarding, "新手任务", 50, 1)
	seedTaskLog(t, h.db, 1, 7, task.OnboardingLogDate, task.StatusClaimable, 0)
	h.store.SeedUser(1, 0, 0)

	const n = 2
	type claimOutcome struct {
		res *task.ClaimResult
		err error
	}
	outcomes := make(chan claimOutcome, n)
	for i := 0; i < n; i++ {
		go func() {
			res, err := h.claim(ctx, 1, 7)
			outcomes <- claimOutcome{res: res, err: err}
		}()
	}

	fresh, claimed := 0, 0
	for i := 0; i < n; i++ {
		o := <-outcomes
		if o.err != nil {
			t.Fatalf("concurrent Claim() error = %v", o.err)
		}
		if o.res.AlreadyClaimed {
			claimed++
		} else {
			fresh++
		}
	}
	if fresh != 1 || claimed != 1 {
		t.Fatalf("fresh=%d claimed=%d, want exactly 1 fresh and 1 already-claimed", fresh, claimed)
	}

	row := readTaskLog(t, h.db, 1, 7, task.OnboardingLogDate)
	if row.Status != int64(task.StatusClaimed) || row.Points != 50 {
		t.Fatalf("task_log after race = %+v, want status=2 points=50", row)
	}
	if rows := h.store.Rows(); len(rows) != 1 {
		t.Fatalf("ledger rows after race = %d, want exactly 1", len(rows))
	}
}

// ——— 适配器查询门闸：WHERE status=1 与列映射 ———

// TestClaimLookupGuards exercises the GORM adapter's SQL against the real
// tables: a missing or disabled task must be task_not_found (FindTask's
// `WHERE id=? AND status=1`), and a missing or in-progress progress row must be
// task_not_ready (FindLog's column mapping). No ledger write may happen.
func TestClaimLookupGuards(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	// Missing task.
	if _, err := h.claim(ctx, 1, 999); task.Code(err) != task.CodeTaskNotFound {
		t.Fatalf("missing task code = %q, want %q", task.Code(err), task.CodeTaskNotFound)
	}

	// Present but disabled task (status=0) is also task_not_found.
	seedTask(t, h.db, 7, task.TypeOnboarding, "禁用任务", 10, 0)
	if _, err := h.claim(ctx, 1, 7); task.Code(err) != task.CodeTaskNotFound {
		t.Fatalf("disabled task code = %q, want %q", task.Code(err), task.CodeTaskNotFound)
	}

	// Enabled task with no progress row is task_not_ready.
	seedTask(t, h.db, 8, task.TypeOnboarding, "启用任务", 10, 1)
	if _, err := h.claim(ctx, 1, 8); task.Code(err) != task.CodeTaskNotReady {
		t.Fatalf("no-log code = %q, want %q", task.Code(err), task.CodeTaskNotReady)
	}

	// In-progress (status=0) progress row is task_not_ready.
	seedTaskLog(t, h.db, 1, 8, task.OnboardingLogDate, task.StatusInProgress, 0)
	if _, err := h.claim(ctx, 1, 8); task.Code(err) != task.CodeTaskNotReady {
		t.Fatalf("in-progress code = %q, want %q", task.Code(err), task.CodeTaskNotReady)
	}

	if rows := h.store.Rows(); len(rows) != 0 {
		t.Fatalf("guarded paths must not write the ledger: rows = %d", len(rows))
	}
}

// ——— log_date 解析在真实库上的映射 ———

// TestClaimLogDateResolution verifies the log_date resolution against the real
// tables: an onboarding task (type=2) keys to the sentinel 1970-01-01
// regardless of the clock, while a daily task (type=1) keys to today — so a
// daily progress row dated yesterday is not claimable today. The daily "today"
// positive path is clock-dependent (the service reads time.Now) and is covered
// deterministically by the task package's own frozen-clock unit tests.
func TestClaimLogDateResolution(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	// Onboarding: only a 1970-01-01 row is claimable, and it is claimed.
	seedTask(t, h.db, 7, task.TypeOnboarding, "新手任务", 10, 1)
	seedTaskLog(t, h.db, 1, 7, task.OnboardingLogDate, task.StatusClaimable, 0)
	h.store.SeedUser(1, 0, 0)
	got, err := h.claim(ctx, 1, 7)
	if err != nil || got.AlreadyClaimed {
		t.Fatalf("onboarding Claim() = %+v, %v; want a fresh claim of the sentinel row", got, err)
	}

	// Daily: a progress row dated yesterday must not match today's resolution.
	yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	seedTask(t, h.db, 8, task.TypeDaily, "每日任务", 5, 1)
	seedTaskLog(t, h.db, 2, 8, yesterday, task.StatusClaimable, 0)
	if _, err := h.claim(ctx, 2, 8); task.Code(err) != task.CodeTaskNotReady {
		t.Fatalf("daily(yesterday) code = %q, want %q", task.Code(err), task.CodeTaskNotReady)
	}
}

// ——— 已领取幂等：真实库上不重复发放 ———

// TestClaimAlreadyClaimedIdempotent drives the already-claimed branch over the
// real adapter and ledger: a status=2 row returns the existing result, leaves
// the row untouched, and does not reach the ledger.
func TestClaimAlreadyClaimedIdempotent(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	seedTask(t, h.db, 7, task.TypeOnboarding, "新手任务", 10, 1)
	seedTaskLog(t, h.db, 1, 7, task.OnboardingLogDate, task.StatusClaimed, 10)
	h.store.SeedUser(1, 100, 0)

	got, err := h.claim(ctx, 1, 7)
	if err != nil {
		t.Fatalf("Claim() error = %v", err)
	}
	if !got.AlreadyClaimed || got.Points != 10 || got.BalanceAfter != nil {
		t.Fatalf("Claim() = %+v, want already_claimed points=10 no balance", got)
	}
	if rows := h.store.Rows(); len(rows) != 0 {
		t.Fatalf("already-claimed path must not write the ledger: rows = %d", len(rows))
	}
	row := readTaskLog(t, h.db, 1, 7, task.OnboardingLogDate)
	if row.Status != int64(task.StatusClaimed) || row.Points != 10 {
		t.Fatalf("task_log after idempotent claim = %+v, want unchanged status=2 points=10", row)
	}
}

// ——— 台账错误经桥接传播 ———

// TestClaimLedgerErrorPropagates verifies the ledger bridge surfaces a real
// ledger failure (a missing account → ledger.ErrNotFound) through task.Claim,
// and that the shared claim transaction rolls the guarded status flip back so
// no row ends up at status=2 without its reward (v11 Db::transaction contract).
func TestClaimLedgerErrorPropagates(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	seedTask(t, h.db, 7, task.TypeOnboarding, "新手任务", 10, 1)
	seedTaskLog(t, h.db, 1, 7, task.OnboardingLogDate, task.StatusClaimable, 0)
	// Deliberately no h.store.SeedUser: the ledger has no account for uid 1.

	_, err := h.claim(ctx, 1, 7)
	if !errors.Is(err, ledger.ErrNotFound) {
		t.Fatalf("Claim() error = %v, want ledger.ErrNotFound", err)
	}
	if rows := h.store.Rows(); len(rows) != 0 {
		t.Fatalf("failed ledger write must not persist a row: rows = %d", len(rows))
	}
	// The claim transaction must roll back the 1→2 flip on ledger failure.
	row := readTaskLog(t, h.db, 1, 7, task.OnboardingLogDate)
	if row.Status != int64(task.StatusClaimable) || row.Points != 0 || row.ClaimedAt != nil {
		t.Fatalf("task_log after ledger failure = %+v, want rollback to status=1 points=0 claimed_at=nil", row)
	}
}
