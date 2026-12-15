package task

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"
)

func TestStatus(t *testing.T) {
	if !StatusInProgress.Valid() || !StatusClaimable.Valid() || !StatusClaimed.Valid() {
		t.Fatal("all three defined statuses must be valid")
	}
	for _, s := range []Status{-1, 3, 4} {
		if s.Valid() {
			t.Fatalf("Status(%d).Valid() = true, want false", s)
		}
	}
	if StatusInProgress.String() != "in_progress" ||
		StatusClaimable.String() != "claimable" ||
		StatusClaimed.String() != "claimed" {
		t.Fatalf("unexpected Status.String(): %q %q %q",
			StatusInProgress.String(), StatusClaimable.String(), StatusClaimed.String())
	}
}

func TestResolveLogDate(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC)
	if got := ResolveLogDate(TypeDaily, now); got != "2026-12-15" {
		t.Fatalf("ResolveLogDate(daily) = %q, want 2026-12-15", got)
	}
	// Onboarding ignores the clock entirely.
	if got := ResolveLogDate(TypeOnboarding, now); got != OnboardingLogDate {
		t.Fatalf("ResolveLogDate(onboarding) = %q, want %q", got, OnboardingLogDate)
	}
	if got := ResolveLogDate(TypeOnboarding, time.Time{}); got != OnboardingLogDate {
		t.Fatalf("ResolveLogDate(onboarding, zero) = %q, want %q", got, OnboardingLogDate)
	}
}

func TestCodeHelper(t *testing.T) {
	if got := Code(&Error{Code: CodeTaskNotReady}); got != CodeTaskNotReady {
		t.Fatalf("Code() = %q, want %q", got, CodeTaskNotReady)
	}
	if got := Code(nil); got != "" {
		t.Fatalf("Code(nil) = %q, want empty", got)
	}
	if got := Code(context.Canceled); got != "" {
		t.Fatalf("Code(non-Error) = %q, want empty", got)
	}
}

func TestClaimIdempotencyKey(t *testing.T) {
	if got := claimIdempotencyKey(7, "2026-12-15"); got != "task:7:2026-12-15" {
		t.Fatalf("claimIdempotencyKey() = %q, want task:7:2026-12-15", got)
	}
	if got := claimIdempotencyKey(7, OnboardingLogDate); got != "task:7:1970-01-01" {
		t.Fatalf("claimIdempotencyKey(onboarding) = %q, want task:7:1970-01-01", got)
	}
}

// logKey is the task_log unique key (user_id, task_id, log_date), used only by
// the in-memory repository below.
func logKey(userID, taskID int64, logDate string) string {
	return strconv.FormatInt(userID, 10) + ":" + strconv.FormatInt(taskID, 10) + ":" + logDate
}

type logRow struct {
	status    Status
	points    int64
	claimedAt time.Time
}

type memRepo struct {
	mu    sync.Mutex
	tasks map[int64]Task
	// enabled records task.status==1; a task in tasks but not enabled is
	// disabled and FindTask reports found=false.
	enabled map[int64]bool
	logs    map[string]*logRow

	findTaskCalls int
	findLogCalls  int
	claimLogCalls int
	findTaskErr   error
	findLogErr    error
	claimErr      error
	// claimHook, when non-nil, replaces ClaimLog's default atomic transition
	// (used to deterministically simulate the loser of a concurrent claim).
	claimHook func(userID, taskID int64, logDate string, points int64, claimedAt time.Time) int
}

func newMemRepo() *memRepo {
	return &memRepo{
		tasks:   map[int64]Task{},
		enabled: map[int64]bool{},
		logs:    map[string]*logRow{},
	}
}

func (m *memRepo) addTask(t Task, enabled bool) {
	m.tasks[t.ID] = t
	m.enabled[t.ID] = enabled
}

func (m *memRepo) setLog(userID, taskID int64, logDate string, status Status, points int64) {
	m.logs[logKey(userID, taskID, logDate)] = &logRow{status: status, points: points}
}

func (m *memRepo) FindTask(_ context.Context, taskID int64) (*Task, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.findTaskCalls++
	if m.findTaskErr != nil {
		return nil, false, m.findTaskErr
	}
	t, ok := m.tasks[taskID]
	if !ok || !m.enabled[taskID] {
		return nil, false, nil
	}
	tt := t
	return &tt, true, nil
}

func (m *memRepo) FindLog(_ context.Context, userID, taskID int64, logDate string) (*TaskLog, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.findLogCalls++
	if m.findLogErr != nil {
		return nil, false, m.findLogErr
	}
	r, ok := m.logs[logKey(userID, taskID, logDate)]
	if !ok {
		return nil, false, nil
	}
	return &TaskLog{Status: r.status, Points: r.points}, true, nil
}

func (m *memRepo) ClaimLog(_ context.Context, userID, taskID int64, logDate string, points int64, claimedAt time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.claimLogCalls++
	if m.claimErr != nil {
		return 0, m.claimErr
	}
	if m.claimHook != nil {
		return m.claimHook(userID, taskID, logDate, points, claimedAt), nil
	}
	r, ok := m.logs[logKey(userID, taskID, logDate)]
	if !ok || r.status != StatusClaimable {
		return 0, nil
	}
	r.status = StatusClaimed
	r.points = points
	r.claimedAt = claimedAt
	return 1, nil
}

type ledgerCall struct {
	uid     int64
	bizType string
	key     string
	delta   int64
	bizID   string
	remark  string
}

type memLedger struct {
	mu           sync.Mutex
	balanceAfter int64
	err          error
	calls        []ledgerCall
}

func newMemLedger() *memLedger { return &memLedger{} }

func (m *memLedger) Record(_ context.Context, uid int64, bizType, idempotencyKey string, delta int64, bizID, remark string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, ledgerCall{uid: uid, bizType: bizType, key: idempotencyKey, delta: delta, bizID: bizID, remark: remark})
	if m.err != nil {
		return 0, m.err
	}
	return m.balanceAfter, nil
}

func (m *memLedger) callsSnapshot() []ledgerCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ledgerCall, len(m.calls))
	copy(out, m.calls)
	return out
}

// truncate drops ledger calls at index >= n (used by memClaimTx.Rollback to
// undo a failed Record).
func (m *memLedger) truncate(n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n < len(m.calls) {
		m.calls = m.calls[:n]
	}
}

func fixedClock(y, mo, d, h, mi int) func() time.Time {
	return func() time.Time { return time.Date(y, time.Month(mo), d, h, mi, 0, 0, time.UTC) }
}

// memClaimer is a Repository that also implements BeginClaimer. Its BeginClaim
// returns a memClaimTx binding the repo's guarded update and the ledger record
// into one rollback-able unit, emulating the GORM adapter's single transaction.
type memClaimer struct {
	repo      *memRepo
	ledger    *memLedger
	beginErr  error
	commitErr error
}

func (c *memClaimer) FindTask(ctx context.Context, taskID int64) (*Task, bool, error) {
	return c.repo.FindTask(ctx, taskID)
}

func (c *memClaimer) FindLog(ctx context.Context, userID, taskID int64, logDate string) (*TaskLog, bool, error) {
	return c.repo.FindLog(ctx, userID, taskID, logDate)
}

func (c *memClaimer) ClaimLog(ctx context.Context, userID, taskID int64, logDate string, points int64, claimedAt time.Time) (int, error) {
	return c.repo.ClaimLog(ctx, userID, taskID, logDate, points, claimedAt)
}

func (c *memClaimer) BeginClaim(_ context.Context) (ClaimTx, error) {
	if c.beginErr != nil {
		return nil, c.beginErr
	}
	return &memClaimTx{repo: c.repo, ledger: c.ledger, commitErr: c.commitErr}, nil
}

// memClaimTx is one claim's rollback-able unit over the in-memory repo and
// ledger. It snapshots the task_log row before the guarded update and the
// ledger call count before Record, so Rollback can undo both writes.
type memClaimTx struct {
	repo   *memRepo
	ledger *memLedger
	key    string

	before      logRow
	beforeFound bool
	// wrote records whether this transaction's guarded update actually flipped
	// the row (affected==1). A lost race (affected==0) means another request
	// wrote the row, so Rollback must not revert the winner's committed write.
	wrote     bool
	ledgerN   int
	finalized bool
	commitErr error
}

func (tx *memClaimTx) ClaimLog(_ context.Context, userID, taskID int64, logDate string, points int64, claimedAt time.Time) (int, error) {
	tx.key = logKey(userID, taskID, logDate)
	tx.repo.mu.Lock()
	if r, ok := tx.repo.logs[tx.key]; ok {
		tx.before = *r
		tx.beforeFound = true
	}
	tx.repo.mu.Unlock()
	affected, err := tx.repo.ClaimLog(context.Background(), userID, taskID, logDate, points, claimedAt)
	tx.wrote = affected == 1
	return affected, err
}

func (tx *memClaimTx) Record(_ context.Context, uid int64, bizType, idempotencyKey string, delta int64, bizID, remark string) (int64, error) {
	tx.ledgerN = len(tx.ledger.callsSnapshot())
	return tx.ledger.Record(context.Background(), uid, bizType, idempotencyKey, delta, bizID, remark)
}

func (tx *memClaimTx) Commit() error {
	tx.finalized = true
	return tx.commitErr
}

func (tx *memClaimTx) Rollback() error {
	if tx.finalized {
		return nil
	}
	tx.finalized = true
	if tx.wrote {
		tx.repo.mu.Lock()
		if tx.beforeFound {
			r := tx.before
			tx.repo.logs[tx.key] = &r
		} else {
			delete(tx.repo.logs, tx.key)
		}
		tx.repo.mu.Unlock()
	}
	tx.ledger.truncate(tx.ledgerN)
	return nil
}

func TestClaimTaskNotFound(t *testing.T) {
	repo := newMemRepo()
	svc := New(repo, newMemLedger())

	_, err := svc.Claim(context.Background(), 1, 999)
	if got := Code(err); got != CodeTaskNotFound {
		t.Fatalf("missing task code = %q, want %q", got, CodeTaskNotFound)
	}

	// A present but disabled task is also task_not_found (claim()'s
	// WHERE status=1 lookup).
	repo.addTask(Task{ID: 7, Type: TypeDaily, Name: "每日", Points: 10}, false)
	_, err = svc.Claim(context.Background(), 1, 7)
	if got := Code(err); got != CodeTaskNotFound {
		t.Fatalf("disabled task code = %q, want %q", got, CodeTaskNotFound)
	}
	if repo.findTaskCalls != 2 {
		t.Fatalf("FindTask calls = %d, want 2", repo.findTaskCalls)
	}
}

func TestClaimNotReady(t *testing.T) {
	repo := newMemRepo()
	ledger := newMemLedger()
	svc := New(repo, ledger)
	svc.now = fixedClock(2026, 12, 15, 10, 0)

	repo.addTask(Task{ID: 7, Type: TypeDaily, Name: "每日", Points: 10}, true)

	t.Run("no progress row", func(t *testing.T) {
		_, err := svc.Claim(context.Background(), 1, 7)
		if got := Code(err); got != CodeTaskNotReady {
			t.Fatalf("code = %q, want %q", got, CodeTaskNotReady)
		}
	})

	t.Run("in progress", func(t *testing.T) {
		repo.setLog(1, 7, "2026-12-15", StatusInProgress, 0)
		_, err := svc.Claim(context.Background(), 1, 7)
		if got := Code(err); got != CodeTaskNotReady {
			t.Fatalf("code = %q, want %q", got, CodeTaskNotReady)
		}
	})

	if repo.claimLogCalls != 0 || len(ledger.callsSnapshot()) != 0 {
		t.Fatalf("not-ready path must not claim or record: claim=%d ledger=%d",
			repo.claimLogCalls, len(ledger.callsSnapshot()))
	}
}

func TestClaimAlreadyClaimedIdempotent(t *testing.T) {
	repo := newMemRepo()
	ledger := newMemLedger()
	svc := New(repo, ledger)
	svc.now = fixedClock(2026, 12, 15, 10, 0)

	repo.addTask(Task{ID: 7, Type: TypeDaily, Name: "每日", Points: 10}, true)
	repo.setLog(1, 7, "2026-12-15", StatusClaimed, 10)

	got, err := svc.Claim(context.Background(), 1, 7)
	if err != nil {
		t.Fatalf("Claim() error = %v", err)
	}
	if !got.AlreadyClaimed || got.Points != 10 || got.BalanceAfter != nil {
		t.Fatalf("Claim() = %+v, want already_claimed with points=10 and no balance", got)
	}
	if repo.claimLogCalls != 0 || len(ledger.callsSnapshot()) != 0 {
		t.Fatalf("already-claimed path must not claim or record: claim=%d ledger=%d",
			repo.claimLogCalls, len(ledger.callsSnapshot()))
	}
}

func TestClaimFresh(t *testing.T) {
	repo := newMemRepo()
	ledger := newMemLedger()
	ledger.balanceAfter = 42
	svc := New(repo, ledger)
	svc.now = fixedClock(2026, 12, 15, 10, 30)

	repo.addTask(Task{ID: 7, Type: TypeDaily, Name: "每日评论", Points: 10}, true)
	repo.setLog(1, 7, "2026-12-15", StatusClaimable, 0)

	got, err := svc.Claim(context.Background(), 1, 7)
	if err != nil {
		t.Fatalf("Claim() error = %v", err)
	}
	if got.AlreadyClaimed || got.Points != 10 || got.TaskID != 7 {
		t.Fatalf("Claim() = %+v, want fresh task 7 with points 10", got)
	}
	if got.BalanceAfter == nil || *got.BalanceAfter != 42 {
		t.Fatalf("Claim() balance_after = %v, want 42", got.BalanceAfter)
	}

	// The row flipped to claimed with the reward points and the resolved time.
	repo.mu.Lock()
	row := repo.logs[logKey(1, 7, "2026-12-15")]
	repo.mu.Unlock()
	if row == nil || row.status != StatusClaimed || row.points != 10 {
		t.Fatalf("log row after claim = %+v, want claimed points=10", row)
	}
	if want := time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC); !row.claimedAt.Equal(want) {
		t.Fatalf("claimed_at = %v, want %v", row.claimedAt, want)
	}

	// The ledger recorded exactly one task_reward row with the v11 parameters.
	calls := ledger.callsSnapshot()
	if len(calls) != 1 {
		t.Fatalf("ledger calls = %d, want 1", len(calls))
	}
	want := ledgerCall{uid: 1, bizType: BizTypeTaskReward, key: "task:7:2026-12-15", delta: 10, bizID: "7", remark: "每日评论"}
	if calls[0] != want {
		t.Fatalf("ledger call = %+v, want %+v", calls[0], want)
	}
}

func TestClaimRacedLoser(t *testing.T) {
	repo := newMemRepo()
	ledger := newMemLedger()
	svc := New(repo, ledger)
	svc.now = fixedClock(2026, 12, 15, 10, 0)

	repo.addTask(Task{ID: 7, Type: TypeDaily, Name: "每日", Points: 10}, true)
	repo.setLog(1, 7, "2026-12-15", StatusClaimable, 0)
	// Simulate the concurrent winner: the conditional update finds the row
	// already claimed (affected=0) and the winner had issued 99 points.
	repo.claimHook = func(userID, taskID int64, logDate string, _ int64, _ time.Time) int {
		repo.logs[logKey(userID, taskID, logDate)] = &logRow{status: StatusClaimed, points: 99}
		return 0
	}

	got, err := svc.Claim(context.Background(), 1, 7)
	if err != nil {
		t.Fatalf("Claim() error = %v", err)
	}
	if !got.AlreadyClaimed || got.Points != 99 || got.BalanceAfter != nil {
		t.Fatalf("raced Claim() = %+v, want already_claimed points=99 no balance", got)
	}
	if len(ledger.callsSnapshot()) != 0 {
		t.Fatalf("raced path must not record: ledger calls = %d", len(ledger.callsSnapshot()))
	}
}

func TestClaimRacedLoserRowGone(t *testing.T) {
	repo := newMemRepo()
	ledger := newMemLedger()
	svc := New(repo, ledger)
	svc.now = fixedClock(2026, 12, 15, 10, 0)

	repo.addTask(Task{ID: 7, Type: TypeDaily, Name: "每日", Points: 10}, true)
	repo.setLog(1, 7, "2026-12-15", StatusClaimable, 0)
	// Affected=0 and the re-read row is somehow gone: v11 falls back to the
	// task's points.
	repo.claimHook = func(userID, taskID int64, logDate string, _ int64, _ time.Time) int {
		delete(repo.logs, logKey(userID, taskID, logDate))
		return 0
	}

	got, err := svc.Claim(context.Background(), 1, 7)
	if err != nil {
		t.Fatalf("Claim() error = %v", err)
	}
	if !got.AlreadyClaimed || got.Points != 10 {
		t.Fatalf("raced Claim() = %+v, want already_claimed points=10 (fallback)", got)
	}
}

func TestClaimLedgerErrorPropagates(t *testing.T) {
	repo := newMemRepo()
	ledger := newMemLedger()
	ledger.err = context.Canceled
	svc := New(repo, ledger)
	svc.now = fixedClock(2026, 12, 15, 10, 0)

	repo.addTask(Task{ID: 7, Type: TypeDaily, Name: "每日", Points: 10}, true)
	repo.setLog(1, 7, "2026-12-15", StatusClaimable, 0)

	_, err := svc.Claim(context.Background(), 1, 7)
	if err != context.Canceled {
		t.Fatalf("Claim() error = %v, want the ledger error to propagate", err)
	}
	// memRepo does not implement BeginClaimer, so this exercises the legacy
	// two-call path (no package-owned rollback). The ledger error must still
	// propagate unchanged; the adapter is responsible for rolling the status
	// flip back (see the package doc and TestClaimAtomicLedgerErrorRollsBack).
	if calls := ledger.callsSnapshot(); len(calls) != 1 || calls[0].key != "task:7:2026-12-15" {
		t.Fatalf("ledger calls = %+v, want one task_reward call", calls)
	}
}

// TestClaimAtomicLedgerErrorRollsBack is the D18 transaction-boundary
// regression: with a BeginClaimer repository, a ledger failure must roll the
// guarded status flip back so no task_log row stays at status=2 without its
// issued points (v11 Db::transaction).
func TestClaimAtomicLedgerErrorRollsBack(t *testing.T) {
	repo := newMemRepo()
	ledger := newMemLedger()
	ledger.err = context.Canceled
	claimer := &memClaimer{repo: repo, ledger: ledger}
	svc := New(claimer, ledger)
	svc.now = fixedClock(2026, 12, 15, 10, 0)

	repo.addTask(Task{ID: 7, Type: TypeDaily, Name: "每日", Points: 10}, true)
	repo.setLog(1, 7, "2026-12-15", StatusClaimable, 0)

	_, err := svc.Claim(context.Background(), 1, 7)
	if err != context.Canceled {
		t.Fatalf("Claim() error = %v, want the ledger error to propagate", err)
	}

	// The claim transaction must roll the 1→2 flip back on ledger failure.
	repo.mu.Lock()
	row := repo.logs[logKey(1, 7, "2026-12-15")]
	repo.mu.Unlock()
	if row == nil || row.status != StatusClaimable || row.points != 0 || !row.claimedAt.IsZero() {
		t.Fatalf("task_log after ledger failure = %+v, want rollback to status=1 points=0 claimed_at=nil", row)
	}
	if calls := ledger.callsSnapshot(); len(calls) != 0 {
		t.Fatalf("ledger calls after rollback = %d, want 0 (rolled back)", len(calls))
	}
}

// TestClaimAtomicCommit drives the happy atomic path: a winning claim commits
// the status flip and the ledger record together.
func TestClaimAtomicCommit(t *testing.T) {
	repo := newMemRepo()
	ledger := newMemLedger()
	ledger.balanceAfter = 42
	claimer := &memClaimer{repo: repo, ledger: ledger}
	svc := New(claimer, ledger)
	svc.now = fixedClock(2026, 12, 15, 10, 30)

	repo.addTask(Task{ID: 7, Type: TypeDaily, Name: "每日评论", Points: 10}, true)
	repo.setLog(1, 7, "2026-12-15", StatusClaimable, 0)

	got, err := svc.Claim(context.Background(), 1, 7)
	if err != nil {
		t.Fatalf("Claim() error = %v", err)
	}
	if got.AlreadyClaimed || got.Points != 10 || got.BalanceAfter == nil || *got.BalanceAfter != 42 {
		t.Fatalf("Claim() = %+v, want fresh with balance_after 42", got)
	}

	repo.mu.Lock()
	row := repo.logs[logKey(1, 7, "2026-12-15")]
	repo.mu.Unlock()
	if row == nil || row.status != StatusClaimed || row.points != 10 {
		t.Fatalf("task_log after commit = %+v, want status=2 points=10", row)
	}
	if calls := ledger.callsSnapshot(); len(calls) != 1 {
		t.Fatalf("ledger calls after commit = %d, want 1", len(calls))
	}
}

// TestClaimConcurrentMutualExclusion is the D18 acceptance for task claims:
// two racing claims of the same claimable row yield exactly one fresh claim and
// one already-claimed loser, and the ledger records the reward exactly once.
func TestClaimConcurrentMutualExclusion(t *testing.T) {
	repo := newMemRepo()
	ledger := newMemLedger()
	ledger.balanceAfter = 500
	svc := New(repo, ledger)
	svc.now = fixedClock(2026, 12, 15, 10, 0)

	repo.addTask(Task{ID: 7, Type: TypeDaily, Name: "每日", Points: 50}, true)
	repo.setLog(1, 7, "2026-12-15", StatusClaimable, 0)

	const n = 2
	errs := make(chan error, n)
	results := make(chan *ClaimResult, n)
	for i := 0; i < n; i++ {
		go func() {
			r, err := svc.Claim(context.Background(), 1, 7)
			errs <- err
			results <- r
		}()
	}

	fresh, claimed := 0, 0
	for i := 0; i < n; i++ {
		if err := <-errs; err != nil {
			t.Fatalf("Claim() error = %v", err)
		}
		r := <-results
		if r.AlreadyClaimed {
			claimed++
		} else {
			fresh++
		}
	}
	if fresh != 1 || claimed != 1 {
		t.Fatalf("fresh=%d claimed=%d, want 1 and 1", fresh, claimed)
	}
	if calls := ledger.callsSnapshot(); len(calls) != 1 {
		t.Fatalf("ledger calls = %d, want exactly 1", len(calls))
	}
}

// ——— 失败路径回归：读/开事务/条件更新/提交错误传播 ———

// TestClaimFindTaskErrorPropagates covers the FindTask failure branch in Claim:
// a repository read error (e.g. DB unavailable) must propagate unchanged, with
// no further repository calls and no ledger write.
func TestClaimFindTaskErrorPropagates(t *testing.T) {
	repo := newMemRepo()
	repo.findTaskErr = context.Canceled
	ledger := newMemLedger()
	svc := New(repo, ledger)

	_, err := svc.Claim(context.Background(), 1, 7)
	if err != context.Canceled {
		t.Fatalf("Claim() error = %v, want context.Canceled", err)
	}
	if len(ledger.callsSnapshot()) != 0 {
		t.Fatalf("FindTask error must not reach the ledger: calls = %d", len(ledger.callsSnapshot()))
	}
}

// TestClaimFindLogErrorPropagates covers the FindLog failure branch in Claim: a
// progress-row read error must propagate unchanged.
func TestClaimFindLogErrorPropagates(t *testing.T) {
	repo := newMemRepo()
	repo.findLogErr = context.Canceled
	ledger := newMemLedger()
	svc := New(repo, ledger)
	svc.now = fixedClock(2026, 12, 15, 10, 0)

	repo.addTask(Task{ID: 7, Type: TypeDaily, Name: "每日", Points: 10}, true)

	_, err := svc.Claim(context.Background(), 1, 7)
	if err != context.Canceled {
		t.Fatalf("Claim() error = %v, want context.Canceled", err)
	}
	if len(ledger.callsSnapshot()) != 0 {
		t.Fatalf("FindLog error must not reach the ledger: calls = %d", len(ledger.callsSnapshot()))
	}
}

// TestClaimBeginErrorPropagates covers the BeginClaimer.BeginClaim failure
// branch: a transaction that cannot start (e.g. DB begin fails) must propagate
// and leave the row and ledger untouched.
func TestClaimBeginErrorPropagates(t *testing.T) {
	repo := newMemRepo()
	ledger := newMemLedger()
	claimer := &memClaimer{repo: repo, ledger: ledger, beginErr: context.Canceled}
	svc := New(claimer, ledger)
	svc.now = fixedClock(2026, 12, 15, 10, 0)

	repo.addTask(Task{ID: 7, Type: TypeDaily, Name: "每日", Points: 10}, true)
	repo.setLog(1, 7, "2026-12-15", StatusClaimable, 0)

	_, err := svc.Claim(context.Background(), 1, 7)
	if err != context.Canceled {
		t.Fatalf("Claim() error = %v, want context.Canceled", err)
	}
	repo.mu.Lock()
	row := repo.logs[logKey(1, 7, "2026-12-15")]
	repo.mu.Unlock()
	if row == nil || row.status != StatusClaimable || row.points != 0 {
		t.Fatalf("task_log after begin failure = %+v, want unchanged status=1 points=0", row)
	}
	if len(ledger.callsSnapshot()) != 0 {
		t.Fatalf("BeginClaim error must not reach the ledger: calls = %d", len(ledger.callsSnapshot()))
	}
}

// TestClaimAtomicClaimLogErrorRollsBack covers the guarded-update failure branch
// inside claimWithTx: when the conditional UPDATE itself errors, the error must
// propagate and the transaction must be rolled back, leaving the row claimable
// and the ledger empty (no status=2 row without its reward).
func TestClaimAtomicClaimLogErrorRollsBack(t *testing.T) {
	repo := newMemRepo()
	repo.claimErr = context.Canceled
	ledger := newMemLedger()
	claimer := &memClaimer{repo: repo, ledger: ledger}
	svc := New(claimer, ledger)
	svc.now = fixedClock(2026, 12, 15, 10, 0)

	repo.addTask(Task{ID: 7, Type: TypeDaily, Name: "每日", Points: 10}, true)
	repo.setLog(1, 7, "2026-12-15", StatusClaimable, 0)

	_, err := svc.Claim(context.Background(), 1, 7)
	if err != context.Canceled {
		t.Fatalf("Claim() error = %v, want context.Canceled", err)
	}
	repo.mu.Lock()
	row := repo.logs[logKey(1, 7, "2026-12-15")]
	repo.mu.Unlock()
	if row == nil || row.status != StatusClaimable || row.points != 0 || !row.claimedAt.IsZero() {
		t.Fatalf("task_log after ClaimLog error = %+v, want unchanged status=1 points=0 claimed_at=nil", row)
	}
	if len(ledger.callsSnapshot()) != 0 {
		t.Fatalf("ClaimLog error must not reach the ledger: calls = %d", len(ledger.callsSnapshot()))
	}
}

// TestClaimAtomicCommitErrorPropagates covers the Commit failure branch: after a
// successful guarded update and ledger record, a commit failure must propagate
// unchanged.
func TestClaimAtomicCommitErrorPropagates(t *testing.T) {
	repo := newMemRepo()
	ledger := newMemLedger()
	ledger.balanceAfter = 42
	claimer := &memClaimer{repo: repo, ledger: ledger, commitErr: context.Canceled}
	svc := New(claimer, ledger)
	svc.now = fixedClock(2026, 12, 15, 10, 0)

	repo.addTask(Task{ID: 7, Type: TypeDaily, Name: "每日", Points: 10}, true)
	repo.setLog(1, 7, "2026-12-15", StatusClaimable, 0)

	_, err := svc.Claim(context.Background(), 1, 7)
	if err != context.Canceled {
		t.Fatalf("Claim() error = %v, want context.Canceled", err)
	}
	// The guarded update and ledger record both ran before the commit failed.
	if calls := ledger.callsSnapshot(); len(calls) != 1 || calls[0].key != "task:7:2026-12-15" {
		t.Fatalf("ledger calls after commit error = %+v, want one task_reward call", calls)
	}
}

// TestClaimAtomicRacedLoser covers the atomic-path lost-race branch: with a
// BeginClaimer repository, a claim whose guarded update matches 0 rows (the
// concurrent winner already committed) must roll back its empty transaction
// without reverting the winner's committed write, then re-read the winner's row
// and return the already-claimed result with the winner's points and no ledger
// write.
func TestClaimAtomicRacedLoser(t *testing.T) {
	repo := newMemRepo()
	ledger := newMemLedger()
	claimer := &memClaimer{repo: repo, ledger: ledger}
	svc := New(claimer, ledger)
	svc.now = fixedClock(2026, 12, 15, 10, 0)

	repo.addTask(Task{ID: 7, Type: TypeDaily, Name: "每日", Points: 10}, true)
	repo.setLog(1, 7, "2026-12-15", StatusClaimable, 0)
	// Simulate the concurrent winner committing first: by the time this claim's
	// guarded update runs, the row is already claimed with 99 points.
	repo.claimHook = func(userID, taskID int64, logDate string, _ int64, _ time.Time) int {
		repo.logs[logKey(userID, taskID, logDate)] = &logRow{status: StatusClaimed, points: 99}
		return 0
	}

	got, err := svc.Claim(context.Background(), 1, 7)
	if err != nil {
		t.Fatalf("Claim() error = %v", err)
	}
	if !got.AlreadyClaimed || got.Points != 99 || got.BalanceAfter != nil {
		t.Fatalf("atomic raced Claim() = %+v, want already_claimed points=99 no balance", got)
	}
	if len(ledger.callsSnapshot()) != 0 {
		t.Fatalf("atomic raced path must not record: ledger calls = %d", len(ledger.callsSnapshot()))
	}
	// The winner's committed row must survive the loser's rollback intact.
	repo.mu.Lock()
	row := repo.logs[logKey(1, 7, "2026-12-15")]
	repo.mu.Unlock()
	if row == nil || row.status != StatusClaimed || row.points != 99 {
		t.Fatalf("task_log after atomic race = %+v, want winner's status=2 points=99 intact", row)
	}
}
