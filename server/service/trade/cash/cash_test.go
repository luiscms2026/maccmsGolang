package cash

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
)

// ---- fake ledger ---------------------------------------------------------

// Test-local ledger failure sentinels. They stand in for the 18-domain's own
// error codes until that package lands; the cash package treats them as opaque
// and propagates them verbatim, so the tests assert propagation (not a mapping
// this package does not own).
var (
	errLedgerValidation   = errors.New("ledger: validation_failed")
	errLedgerInsufficient = errors.New("ledger: points_insufficient_balance")
	errLedgerInternal     = errors.New("ledger: internal_error")
)

type settleCall struct {
	uid              int64
	bizType, idemKey string
	amount           int64
	bizID, remark    string
}

type fakeLedger struct {
	mu          sync.Mutex
	points      map[int64]int64
	froze       map[int64]int64
	freezeErr   error
	unfreezeErr error
	settleErr   error

	freezeCalls   int
	unfreezeCalls int
	settleCalls   []settleCall
}

func newFakeLedger(points, froze map[int64]int64) *fakeLedger {
	if points == nil {
		points = map[int64]int64{}
	}
	if froze == nil {
		froze = map[int64]int64{}
	}
	return &fakeLedger{points: points, froze: froze}
}

func (l *fakeLedger) Freeze(_ context.Context, uid, amount int64) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.freezeErr != nil {
		return l.freezeErr
	}
	if amount <= 0 {
		return errLedgerValidation
	}
	if l.points[uid] < amount {
		return errLedgerInsufficient
	}
	l.points[uid] -= amount
	l.froze[uid] += amount
	l.freezeCalls++
	return nil
}

func (l *fakeLedger) Unfreeze(_ context.Context, uid, amount int64) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.unfreezeErr != nil {
		return l.unfreezeErr
	}
	if amount <= 0 {
		return errLedgerValidation
	}
	if l.froze[uid] < amount {
		return errLedgerInternal
	}
	l.froze[uid] -= amount
	l.points[uid] += amount
	l.unfreezeCalls++
	return nil
}

func (l *fakeLedger) SettleFrozen(_ context.Context, uid int64, bizType, idemKey string, amount int64, bizID, remark string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.settleErr != nil {
		return l.settleErr
	}
	if amount <= 0 {
		return errLedgerValidation
	}
	if l.froze[uid] < amount {
		return errLedgerInternal
	}
	l.froze[uid] -= amount
	l.settleCalls = append(l.settleCalls, settleCall{
		uid: uid, bizType: bizType, idemKey: idemKey, amount: amount, bizID: bizID, remark: remark,
	})
	return nil
}

// ---- helpers -------------------------------------------------------------

func staticConfig(c Config) ConfigSource {
	return ConfigFunc(func(context.Context) (Config, error) { return c, nil })
}

func newService(t *testing.T, cfg Config, points map[int64]int64) (*Service, *MemoryStore, *fakeLedger) {
	t.Helper()
	store := NewMemoryStore()
	ledger := newFakeLedger(points, nil)
	return New(store, ledger, staticConfig(cfg)), store, ledger
}

// ---- Apply ---------------------------------------------------------------

func TestApplyFreezesAndInsertsPending(t *testing.T) {
	svc, store, ledger := newService(t, Config{Enabled: true, Ratio: 10, MinPoints: 1},
		map[int64]int64{7: 1000})

	v, err := svc.Apply(context.Background(), 7, 300, "工商银行", "6222000000000000", "张三")
	if err != nil {
		t.Fatalf("Apply err = %v, want nil", err)
	}
	if v.Status != StatusPending {
		t.Fatalf("status = %v, want pending", v.Status)
	}
	if v.Points != 300 {
		t.Fatalf("points = %d, want 300", v.Points)
	}
	if v.Money != "30.00" {
		t.Fatalf("money = %q, want %q", v.Money, "30.00")
	}
	if v.AuditedBy != nil {
		t.Fatalf("member-facing view must not expose audited_by, got %v", *v.AuditedBy)
	}

	// freeze moved 300 out of available balance, no ledger row written.
	ledger.mu.Lock()
	gotPoints, gotFroze := ledger.points[7], ledger.froze[7]
	ledger.mu.Unlock()
	if gotPoints != 700 || gotFroze != 300 {
		t.Fatalf("points/froze = %d/%d, want 700/300", gotPoints, gotFroze)
	}
	if ledger.freezeCalls != 1 {
		t.Fatalf("freezeCalls = %d, want 1", ledger.freezeCalls)
	}

	row, found, err := store.Find(context.Background(), v.ID)
	if err != nil || !found {
		t.Fatalf("Find(%d) = found=%v err=%v, want found", v.ID, found, err)
	}
	if row.Status != StatusPending || row.MoneyCents != 3000 {
		t.Fatalf("row status/moneyCents = %v/%d, want pending/3000", row.Status, row.MoneyCents)
	}
}

func TestApplyDisabled(t *testing.T) {
	svc, store, ledger := newService(t, Config{Enabled: false, Ratio: 10, MinPoints: 1},
		map[int64]int64{7: 1000})

	_, err := svc.Apply(context.Background(), 7, 100, "b", "n", "p")
	if !errors.Is(err, ErrCashDisabled) {
		t.Fatalf("err = %v, want ErrCashDisabled", err)
	}
	if _, found, _ := store.FindOwn(context.Background(), 1, 7); found {
		t.Fatal("no row should be inserted when disabled")
	}
	if ledger.freezeCalls != 0 {
		t.Fatal("freeze must not be called when disabled")
	}
}

func TestApplyBelowMin(t *testing.T) {
	svc, _, ledger := newService(t, Config{Enabled: true, Ratio: 10, MinPoints: 100},
		map[int64]int64{7: 1000})

	_, err := svc.Apply(context.Background(), 7, 50, "b", "n", "p")
	if !errors.Is(err, ErrCashAmountBelowMin) {
		t.Fatalf("err = %v, want ErrCashAmountBelowMin", err)
	}
	if ledger.freezeCalls != 0 {
		t.Fatal("freeze must not be called below the minimum")
	}
}

func TestApplyFloorMoney(t *testing.T) {
	// 300 / 7 = 42.857… → floor to 42.85 (never round up to 42.86).
	svc, _, _ := newService(t, Config{Enabled: true, Ratio: 7, MinPoints: 1},
		map[int64]int64{7: 1000})

	v, err := svc.Apply(context.Background(), 7, 300, "b", "n", "p")
	if err != nil {
		t.Fatalf("Apply err = %v", err)
	}
	if v.Money != "42.85" {
		t.Fatalf("money = %q, want %q", v.Money, "42.85")
	}
}

func TestApplyInsufficientBalancePropagatesAndNoRow(t *testing.T) {
	svc, store, _ := newService(t, Config{Enabled: true, Ratio: 10, MinPoints: 1},
		map[int64]int64{7: 10})

	_, err := svc.Apply(context.Background(), 7, 1000, "b", "n", "p")
	if !errors.Is(err, errLedgerInsufficient) {
		t.Fatalf("err = %v, want the ledger's insufficient-balance error", err)
	}
	if _, found, _ := store.FindOwn(context.Background(), 1, 7); found {
		t.Fatal("no row should be inserted when freeze fails")
	}
}

// ---- Approve / Reject / Cancel -------------------------------------------

func TestApproveSettlesFrozen(t *testing.T) {
	svc, store, ledger := newService(t, Config{Enabled: true, Ratio: 10, MinPoints: 1},
		map[int64]int64{7: 1000})
	applied, err := svc.Apply(context.Background(), 7, 300, "b", "n", "p")
	if err != nil {
		t.Fatalf("Apply err = %v", err)
	}

	v, err := svc.Approve(context.Background(), applied.ID, 42)
	if err != nil {
		t.Fatalf("Approve err = %v", err)
	}
	if v.Status != StatusPaid {
		t.Fatalf("status = %v, want paid", v.Status)
	}
	if v.AuditedBy == nil || *v.AuditedBy != 42 {
		t.Fatalf("audited_by = %v, want 42", v.AuditedBy)
	}
	if v.AuditedAt == nil {
		t.Fatal("audited_at must be set on approve")
	}

	// settlement args mirror v11 settleFrozen(uid, cash_withdraw, 'cash:<id>', points, '<id>', '提现打款').
	ledger.mu.Lock()
	calls := append([]settleCall(nil), ledger.settleCalls...)
	ledger.mu.Unlock()
	if len(calls) != 1 {
		t.Fatalf("settle calls = %d, want 1", len(calls))
	}
	c := calls[0]
	if c.uid != 7 || c.amount != 300 || c.bizType != BizTypeCashWithdraw ||
		c.idemKey != "cash:"+strconv.FormatInt(applied.ID, 10) || c.bizID != strconv.FormatInt(applied.ID, 10) || c.remark != SettleRemark {
		t.Fatalf("settle call = %+v", c)
	}

	row, _, _ := store.Find(context.Background(), applied.ID)
	if row.Status != StatusPaid {
		t.Fatalf("stored status = %v, want paid", row.Status)
	}
}

func TestRejectUnfreezes(t *testing.T) {
	svc, store, ledger := newService(t, Config{Enabled: true, Ratio: 10, MinPoints: 1},
		map[int64]int64{7: 1000})
	applied, _ := svc.Apply(context.Background(), 7, 300, "b", "n", "p")

	v, err := svc.Reject(context.Background(), applied.ID, 42)
	if err != nil {
		t.Fatalf("Reject err = %v", err)
	}
	if v.Status != StatusRejected {
		t.Fatalf("status = %v, want rejected", v.Status)
	}
	if v.AuditedBy == nil || *v.AuditedBy != 42 {
		t.Fatalf("audited_by = %v, want 42", v.AuditedBy)
	}

	// reject unfreezes (returns points) and writes no ledger row.
	if ledger.unfreezeCalls != 1 {
		t.Fatalf("unfreezeCalls = %d, want 1", ledger.unfreezeCalls)
	}
	if len(ledger.settleCalls) != 0 {
		t.Fatalf("reject must not settle, settleCalls = %d", len(ledger.settleCalls))
	}
	ledger.mu.Lock()
	gotPoints, gotFroze := ledger.points[7], ledger.froze[7]
	ledger.mu.Unlock()
	if gotPoints != 1000 || gotFroze != 0 {
		t.Fatalf("points/froze = %d/%d, want 1000/0 after reject", gotPoints, gotFroze)
	}

	row, _, _ := store.Find(context.Background(), applied.ID)
	if row.Status != StatusRejected {
		t.Fatalf("stored status = %v, want rejected", row.Status)
	}
}

func TestCancelUnfreezes(t *testing.T) {
	svc, store, ledger := newService(t, Config{Enabled: true, Ratio: 10, MinPoints: 1},
		map[int64]int64{7: 1000})
	applied, _ := svc.Apply(context.Background(), 7, 300, "b", "n", "p")

	v, err := svc.Cancel(context.Background(), 7, applied.ID)
	if err != nil {
		t.Fatalf("Cancel err = %v", err)
	}
	if v.Status != StatusCanceled {
		t.Fatalf("status = %v, want canceled", v.Status)
	}
	if v.AuditedBy != nil {
		t.Fatalf("cancel must not set audited_by, got %v", *v.AuditedBy)
	}

	if ledger.unfreezeCalls != 1 {
		t.Fatalf("unfreezeCalls = %d, want 1", ledger.unfreezeCalls)
	}
	if len(ledger.settleCalls) != 0 {
		t.Fatalf("cancel must not settle, settleCalls = %d", len(ledger.settleCalls))
	}

	row, _, _ := store.Find(context.Background(), applied.ID)
	if row.Status != StatusCanceled {
		t.Fatalf("stored status = %v, want canceled", row.Status)
	}
}

// ---- mutual exclusion ----------------------------------------------------

func TestMutualExclusion(t *testing.T) {
	cases := []struct {
		name    string
		first   func(svc *Service, id int64) error
		second  func(svc *Service, id int64) error
		firstOK bool
	}{
		{"approve then reject", func(s *Service, id int64) error {
			_, err := s.Approve(context.Background(), id, 1)
			return err
		}, func(s *Service, id int64) error {
			_, err := s.Reject(context.Background(), id, 1)
			return err
		}, true},
		{"reject then cancel", func(s *Service, id int64) error {
			_, err := s.Reject(context.Background(), id, 1)
			return err
		}, func(s *Service, id int64) error {
			_, err := s.Cancel(context.Background(), 7, id)
			return err
		}, true},
		{"cancel then approve", func(s *Service, id int64) error {
			_, err := s.Cancel(context.Background(), 7, id)
			return err
		}, func(s *Service, id int64) error {
			_, err := s.Approve(context.Background(), id, 1)
			return err
		}, true},
		{"approve twice", func(s *Service, id int64) error {
			_, err := s.Approve(context.Background(), id, 1)
			return err
		}, func(s *Service, id int64) error {
			_, err := s.Approve(context.Background(), id, 2)
			return err
		}, true},
		{"cancel twice", func(s *Service, id int64) error {
			_, err := s.Cancel(context.Background(), 7, id)
			return err
		}, func(s *Service, id int64) error {
			_, err := s.Cancel(context.Background(), 7, id)
			return err
		}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, _, ledger := newService(t, Config{Enabled: true, Ratio: 10, MinPoints: 1},
				map[int64]int64{7: 1000})
			applied, err := svc.Apply(context.Background(), 7, 300, "b", "n", "p")
			if err != nil {
				t.Fatalf("Apply err = %v", err)
			}

			if err := tc.first(svc, applied.ID); !errors.Is(err, nil) {
				t.Fatalf("first transition err = %v, want nil", err)
			}
			if err := tc.second(svc, applied.ID); !errors.Is(err, ErrCashNotPending) {
				t.Fatalf("second transition err = %v, want ErrCashNotPending", err)
			}

			// exactly one settle + unfreeze in total (only the winner ran its ledger call).
			if n := len(ledger.settleCalls) + ledger.unfreezeCalls; n != 1 {
				t.Fatalf("total ledger effects = %d, want 1 (settles=%d unfreezes=%d)",
					n, len(ledger.settleCalls), ledger.unfreezeCalls)
			}
		})
	}
}

// ---- not found / ownership ----------------------------------------------

func TestApproveNotFound(t *testing.T) {
	svc, _, _ := newService(t, Config{Enabled: true, Ratio: 10, MinPoints: 1}, nil)
	if _, err := svc.Approve(context.Background(), 999, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if _, err := svc.Reject(context.Background(), 999, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestCancelOwnership(t *testing.T) {
	svc, _, _ := newService(t, Config{Enabled: true, Ratio: 10, MinPoints: 1},
		map[int64]int64{7: 1000})
	applied, _ := svc.Apply(context.Background(), 7, 300, "b", "n", "p")

	// Another user cancelling the same id: merged "not found / not yours" 404.
	if _, err := svc.Cancel(context.Background(), 8, applied.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound for another user", err)
	}
	// Nonexistent id.
	if _, err := svc.Cancel(context.Background(), 7, 999999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound for missing id", err)
	}
}

// ---- atomicity -----------------------------------------------------------

func TestApproveSettleFailureRollsBack(t *testing.T) {
	svc, store, ledger := newService(t, Config{Enabled: true, Ratio: 10, MinPoints: 1},
		map[int64]int64{7: 1000})
	applied, _ := svc.Apply(context.Background(), 7, 300, "b", "n", "p")

	ledger.settleErr = errLedgerInternal
	if _, err := svc.Approve(context.Background(), applied.ID, 1); !errors.Is(err, errLedgerInternal) {
		t.Fatalf("err = %v, want ledger internal error", err)
	}

	// the conditional update must have rolled back: row is still pending and
	// untouched by a second (successful) transition.
	row, _, _ := store.Find(context.Background(), applied.ID)
	if row.Status != StatusPending {
		t.Fatalf("status = %v, want still pending after settle failure", row.Status)
	}
	if row.AuditedAt != nil || row.AuditedBy != 0 {
		t.Fatalf("row must not carry audit fields after rollback: at=%v by=%d", row.AuditedAt, row.AuditedBy)
	}

	ledger.settleErr = nil
	if v, err := svc.Approve(context.Background(), applied.ID, 2); err != nil || v.Status != StatusPaid {
		t.Fatalf("re-approve after rollback: v=%v err=%v, want paid", v, err)
	}
}

func TestRejectUnfreezeFailureRollsBack(t *testing.T) {
	svc, store, ledger := newService(t, Config{Enabled: true, Ratio: 10, MinPoints: 1},
		map[int64]int64{7: 1000})
	applied, _ := svc.Apply(context.Background(), 7, 300, "b", "n", "p")

	ledger.unfreezeErr = errLedgerInternal
	if _, err := svc.Reject(context.Background(), applied.ID, 1); !errors.Is(err, errLedgerInternal) {
		t.Fatalf("err = %v, want ledger internal error", err)
	}

	// the conditional update must have rolled back: row is still pending and
	// the frozen points were not returned.
	row, _, _ := store.Find(context.Background(), applied.ID)
	if row.Status != StatusPending {
		t.Fatalf("status = %v, want still pending after unfreeze failure", row.Status)
	}
	if row.AuditedAt != nil || row.AuditedBy != 0 {
		t.Fatalf("row must not carry audit fields after rollback: at=%v by=%d", row.AuditedAt, row.AuditedBy)
	}

	ledger.mu.Lock()
	gotPoints, gotFroze := ledger.points[7], ledger.froze[7]
	ledger.mu.Unlock()
	if gotPoints != 700 || gotFroze != 300 {
		t.Fatalf("points/froze = %d/%d, want 700/300 after failed reject", gotPoints, gotFroze)
	}

	ledger.unfreezeErr = nil
	if v, err := svc.Reject(context.Background(), applied.ID, 2); err != nil || v.Status != StatusRejected {
		t.Fatalf("re-reject after rollback: v=%v err=%v, want rejected", v, err)
	}
}

func TestCancelUnfreezeFailureRollsBack(t *testing.T) {
	svc, store, ledger := newService(t, Config{Enabled: true, Ratio: 10, MinPoints: 1},
		map[int64]int64{7: 1000})
	applied, _ := svc.Apply(context.Background(), 7, 300, "b", "n", "p")

	ledger.unfreezeErr = errLedgerInternal
	if _, err := svc.Cancel(context.Background(), 7, applied.ID); !errors.Is(err, errLedgerInternal) {
		t.Fatalf("err = %v, want ledger internal error", err)
	}

	// the conditional update must have rolled back: row is still pending and
	// the frozen points were not returned; cancel never writes audited_by.
	row, _, _ := store.Find(context.Background(), applied.ID)
	if row.Status != StatusPending {
		t.Fatalf("status = %v, want still pending after unfreeze failure", row.Status)
	}
	if row.AuditedAt != nil || row.AuditedBy != 0 {
		t.Fatalf("row must not carry audit fields after rollback: at=%v by=%d", row.AuditedAt, row.AuditedBy)
	}

	ledger.mu.Lock()
	gotPoints, gotFroze := ledger.points[7], ledger.froze[7]
	ledger.mu.Unlock()
	if gotPoints != 700 || gotFroze != 300 {
		t.Fatalf("points/froze = %d/%d, want 700/300 after failed cancel", gotPoints, gotFroze)
	}

	ledger.unfreezeErr = nil
	if v, err := svc.Cancel(context.Background(), 7, applied.ID); err != nil || v.Status != StatusCanceled {
		t.Fatalf("re-cancel after rollback: v=%v err=%v, want canceled", v, err)
	}
}

// ---- concurrency ---------------------------------------------------------

func TestConcurrentTransitionsExactlyOneWins(t *testing.T) {
	svc, store, ledger := newService(t, Config{Enabled: true, Ratio: 10, MinPoints: 1},
		map[int64]int64{7: 1000})
	applied, _ := svc.Apply(context.Background(), 7, 300, "b", "n", "p")

	type outcome struct {
		name string
		err  error
	}
	outcomes := make(chan outcome, 3)
	var wg sync.WaitGroup
	for _, f := range []struct {
		name string
		run  func() error
	}{
		{"approve", func() error { _, err := svc.Approve(context.Background(), applied.ID, 1); return err }},
		{"reject", func() error { _, err := svc.Reject(context.Background(), applied.ID, 1); return err }},
		{"cancel", func() error { _, err := svc.Cancel(context.Background(), 7, applied.ID); return err }},
	} {
		wg.Add(1)
		go func(f struct {
			name string
			run  func() error
		}) {
			defer wg.Done()
			outcomes <- outcome{name: f.name, err: f.run()}
		}(f)
	}
	wg.Wait()
	close(outcomes)

	ok, notPending := 0, 0
	for o := range outcomes {
		switch {
		case o.err == nil:
			ok++
		case errors.Is(o.err, ErrCashNotPending):
			notPending++
		default:
			t.Fatalf("unexpected outcome %s err = %v", o.name, o.err)
		}
	}
	if ok != 1 || notPending != 2 {
		t.Fatalf("wins/not_pending = %d/%d, want 1/2", ok, notPending)
	}

	// exactly one ledger effect (settle if approve won, else one unfreeze).
	if n := len(ledger.settleCalls) + ledger.unfreezeCalls; n != 1 {
		t.Fatalf("total ledger effects = %d, want 1 (settles=%d unfreezes=%d)",
			n, len(ledger.settleCalls), ledger.unfreezeCalls)
	}

	row, _, _ := store.Find(context.Background(), applied.ID)
	if row.Status == StatusPending {
		t.Fatal("row must have left the pending state")
	}
}

// ---- helpers -------------------------------------------------------------

func TestFormatMoney(t *testing.T) {
	cases := []struct {
		cents int64
		want  string
	}{
		{3000, "30.00"},
		{4285, "42.85"},
		{4250, "42.50"},
		{4205, "42.05"},
		{5, "0.05"},
		{10, "0.10"},
		{0, "0.00"},
		{100000, "1000.00"},
	}
	for _, c := range cases {
		if got := FormatMoney(c.cents); got != c.want {
			t.Errorf("FormatMoney(%d) = %q, want %q", c.cents, got, c.want)
		}
	}
}

func TestCodeAndHTTPStatus(t *testing.T) {
	cases := []struct {
		err  error
		code string
		http int
	}{
		{ErrCashDisabled, "cash_disabled", 403},
		{ErrCashAmountBelowMin, "cash_amount_below_min", 422},
		{ErrCashNotPending, "cash_not_pending", 422},
		{ErrNotFound, "not_found", 404},
		{ErrInternalError, "internal_error", 500},
		{errLedgerInsufficient, "", 0}, // ledger errors are the 18-domain's to map
	}
	for _, c := range cases {
		if got := Code(c.err); got != c.code {
			t.Errorf("Code(%v) = %q, want %q", c.err, got, c.code)
		}
		if got := HTTPStatus(c.err); got != c.http {
			t.Errorf("HTTPStatus(%v) = %d, want %d", c.err, got, c.http)
		}
	}
}
