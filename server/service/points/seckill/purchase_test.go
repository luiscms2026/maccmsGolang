package seckill

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"
)

// Test doubles for the purchase wiring (D18 gaps[3]): a recording Ledger, a
// recording Vip and a BeginPurchaser store whose transaction can snapshot and
// roll back the reservation, mirroring the one *gorm.DB transaction the GORM
// adapter must open around Reserve + Record + ExtendVip + RecordNote.

type ledgerRecordCall struct {
	uid     int64
	bizType string
	key     string
	delta   int64
	bizID   string
	remark  string
}

type ledgerNoteCall struct {
	uid     int64
	bizType string
	key     string
	remark  string
	bizID   string
}

type memLedger struct {
	mu           sync.Mutex
	balanceAfter int64
	recordErr    error
	noteErr      error
	records      []ledgerRecordCall
	notes        []ledgerNoteCall
}

func (m *memLedger) Record(_ context.Context, uid int64, bizType, idempotencyKey string, delta int64, bizID, remark string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.records = append(m.records, ledgerRecordCall{uid, bizType, idempotencyKey, delta, bizID, remark})
	if m.recordErr != nil {
		return 0, m.recordErr
	}
	return m.balanceAfter, nil
}

func (m *memLedger) RecordNote(_ context.Context, uid int64, bizType, idempotencyKey, remark, bizID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.notes = append(m.notes, ledgerNoteCall{uid, bizType, idempotencyKey, remark, bizID})
	return m.noteErr
}

func (m *memLedger) recordCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.records)
}

func (m *memLedger) noteCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.notes)
}

func (m *memLedger) recordsSnapshot() []ledgerRecordCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ledgerRecordCall, len(m.records))
	copy(out, m.records)
	return out
}

func (m *memLedger) notesSnapshot() []ledgerNoteCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ledgerNoteCall, len(m.notes))
	copy(out, m.notes)
	return out
}

func (m *memLedger) truncateRecords(n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n < len(m.records) {
		m.records = m.records[:n]
	}
}

func (m *memLedger) truncateNotes(n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n < len(m.notes) {
		m.notes = m.notes[:n]
	}
}

type vipCall struct {
	uid      int64
	groupID  int64
	duration string
}

type memVip struct {
	mu        sync.Mutex
	err       error
	vipEndAt  string
	groupName string
	calls     []vipCall
}

func (m *memVip) ExtendVip(_ context.Context, uid, groupID int64, duration string) (string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, vipCall{uid, groupID, duration})
	if m.err != nil {
		return "", "", m.err
	}
	return m.vipEndAt, m.groupName, nil
}

func (m *memVip) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.calls)
}

func (m *memVip) callsSnapshot() []vipCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]vipCall, len(m.calls))
	copy(out, m.calls)
	return out
}

func (m *memVip) truncateCalls(n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n < len(m.calls) {
		m.calls = m.calls[:n]
	}
}

// rollbackStore is a Store that also implements BeginPurchaser. Its transaction
// snapshots the MemoryStore reservation state before Reserve and restores it on
// Rollback, emulating the single *gorm.DB transaction the GORM adapter must
// provide (reservation, deduction, extension and note all commit or roll back
// together).
type rollbackStore struct {
	*MemoryStore
	ledger *memLedger
	vip    *memVip
}

func (r *rollbackStore) BeginPurchase(_ context.Context) (PurchaseTx, error) {
	return &rollbackTx{store: r.MemoryStore, ledger: r.ledger, vip: r.vip}, nil
}

type rollbackTx struct {
	store  *MemoryStore
	ledger *memLedger
	vip    *memVip

	seckillID int64
	userID    int64

	reserved      bool
	snapshotSold  int64
	slotsExisted  bool
	snapshotSlots map[int]string

	didRecord bool
	didNote   bool
	didVip    bool
	recordN   int
	noteN     int
	vipN      int

	finalized bool
}

func (tx *rollbackTx) Reserve(_ context.Context, seckillID, userID int64, perUser int, orderCode string) (int, error) {
	tx.seckillID = seckillID
	tx.userID = userID

	tx.store.mu.Lock()
	if sk := tx.store.seckills[seckillID]; sk != nil {
		tx.snapshotSold = sk.Sold
	}
	if slots := tx.store.purchases[purchaseKey{seckillID, userID}]; slots != nil {
		cp := make(map[int]string, len(slots))
		for s, oc := range slots {
			cp[s] = oc
		}
		tx.snapshotSlots = cp
		tx.slotsExisted = true
	}
	tx.store.mu.Unlock()

	seq, err := tx.store.Reserve(context.Background(), seckillID, userID, perUser, orderCode)
	if err != nil {
		return 0, err
	}
	tx.reserved = true
	return seq, nil
}

func (tx *rollbackTx) Record(_ context.Context, uid int64, bizType, idempotencyKey string, delta int64, bizID, remark string) (int64, error) {
	tx.recordN = tx.ledger.recordCount()
	tx.didRecord = true
	return tx.ledger.Record(context.Background(), uid, bizType, idempotencyKey, delta, bizID, remark)
}

func (tx *rollbackTx) RecordNote(_ context.Context, uid int64, bizType, idempotencyKey, remark, bizID string) error {
	tx.noteN = tx.ledger.noteCount()
	tx.didNote = true
	return tx.ledger.RecordNote(context.Background(), uid, bizType, idempotencyKey, remark, bizID)
}

func (tx *rollbackTx) ExtendVip(_ context.Context, uid, groupID int64, duration string) (string, string, error) {
	tx.vipN = tx.vip.callCount()
	tx.didVip = true
	return tx.vip.ExtendVip(context.Background(), uid, groupID, duration)
}

func (tx *rollbackTx) Commit() error {
	tx.finalized = true
	return nil
}

func (tx *rollbackTx) Rollback() error {
	if tx.finalized {
		return nil
	}
	tx.finalized = true

	if tx.reserved {
		tx.store.mu.Lock()
		if sk := tx.store.seckills[tx.seckillID]; sk != nil {
			sk.Sold = tx.snapshotSold
		}
		key := purchaseKey{tx.seckillID, tx.userID}
		if tx.slotsExisted {
			tx.store.purchases[key] = tx.snapshotSlots
		} else {
			delete(tx.store.purchases, key)
		}
		tx.store.mu.Unlock()
	}

	// Only undo what this transaction wrote: a concurrent loser that never
	// recorded (e.g. it failed Reserve) must not truncate another winner's
	// already-committed ledger rows.
	if tx.didRecord {
		tx.ledger.truncateRecords(tx.recordN)
	}
	if tx.didNote {
		tx.ledger.truncateNotes(tx.noteN)
	}
	if tx.didVip {
		tx.vip.truncateCalls(tx.vipN)
	}
	return nil
}

// newTxFixture wires a Service through NewWithLedger over a BeginPurchaser
// store, so the reservation, deduction, extension and note run in one
// rollback-able transaction.
func newTxFixture(t *testing.T, now time.Time, sk *Seckill) (*Service, *rollbackStore, *memLedger, *memVip) {
	t.Helper()
	mem := NewMemoryStore(sk)
	ledger := &memLedger{balanceAfter: 5000}
	vip := &memVip{vipEndAt: "2027-01-16 12:00:00", groupName: "黄金会员"}
	store := &rollbackStore{MemoryStore: mem, ledger: ledger, vip: vip}
	s := NewWithLedger(store, ledger, vip)
	s.now = func() time.Time { return now }
	return s, store, ledger, vip
}

var purchaseNow = time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

// TestPurchaseDeductsPoints verifies a price_points>0 purchase deducts exactly
// one seckill_purchase row through the wired ledger, with the seq in the
// idempotency key and the v11 delta/biz_id/remark.
func TestPurchaseDeductsPoints(t *testing.T) {
	s, store, ledger, _ := newTxFixture(t, purchaseNow, &Seckill{
		ID: 1, Status: StatusOnline, Total: 10, PerUser: 1, PricePoints: 500,
	})

	p, err := s.Purchase(context.Background(), 42, 1, "S-42")
	if err != nil {
		t.Fatalf("Purchase: %v", err)
	}
	if p.Seq != 1 || p.Key != "seckill:1:42:1" || p.PricePoints != 500 {
		t.Fatalf("Purchase = %+v, want seq=1 key=seckill:1:42:1 price=500", p)
	}
	if p.BalanceAfter == nil || *p.BalanceAfter != 5000 {
		t.Fatalf("BalanceAfter = %v, want 5000", p.BalanceAfter)
	}
	if sold, _ := store.Sold(1); sold != 1 {
		t.Fatalf("sold = %d, want 1", sold)
	}

	recs := ledger.recordsSnapshot()
	if len(recs) != 1 {
		t.Fatalf("ledger records = %d, want 1", len(recs))
	}
	r := recs[0]
	if r.uid != 42 || r.bizType != BizTypeSeckillPurchase || r.key != "seckill:1:42:1" ||
		r.delta != -500 || r.bizID != "1" || r.remark != seckillPurchaseRemark {
		t.Fatalf("record = %+v", r)
	}
}

// TestPurchasePricePointsZeroNoDeduction verifies price_points=0 reserves stock
// and seq but writes no ledger row (v11 only deducts when price_points > 0).
func TestPurchasePricePointsZeroNoDeduction(t *testing.T) {
	s, store, ledger, _ := newTxFixture(t, purchaseNow, &Seckill{
		ID: 1, Status: StatusOnline, Total: 10, PerUser: 1, PricePoints: 0,
	})

	p, err := s.Purchase(context.Background(), 42, 1, "S-42")
	if err != nil {
		t.Fatalf("Purchase: %v", err)
	}
	if p.BalanceAfter != nil {
		t.Fatalf("BalanceAfter = %v, want nil (no deduction)", p.BalanceAfter)
	}
	if len(ledger.recordsSnapshot()) != 0 || len(ledger.notesSnapshot()) != 0 {
		t.Fatalf("ledger rows written for zero price, want none")
	}
	if sold, _ := store.Sold(1); sold != 1 {
		t.Fatalf("sold = %d, want 1 (stock still reserved)", sold)
	}
}

// TestPurchasePerUserMultiDistinctKeys verifies per_user>1: each of the same
// user's legal purchases gets a distinct seq and therefore a distinct ledger
// idempotency key (they must not collide and skip the second deduction).
func TestPurchasePerUserMultiDistinctKeys(t *testing.T) {
	s, _, ledger, _ := newTxFixture(t, purchaseNow, &Seckill{
		ID: 1, Status: StatusOnline, Total: 10, PerUser: 2, PricePoints: 100,
	})

	first, err := s.Purchase(context.Background(), 7, 1, "S-1")
	if err != nil {
		t.Fatalf("first Purchase: %v", err)
	}
	second, err := s.Purchase(context.Background(), 7, 1, "S-2")
	if err != nil {
		t.Fatalf("second Purchase: %v", err)
	}
	if first.Seq != 1 || second.Seq != 2 {
		t.Fatalf("seqs = (%d, %d), want (1, 2)", first.Seq, second.Seq)
	}
	if first.Key == second.Key {
		t.Fatalf("idempotency keys collide: %q", first.Key)
	}

	recs := ledger.recordsSnapshot()
	if len(recs) != 2 {
		t.Fatalf("ledger records = %d, want 2 (both purchases deduct)", len(recs))
	}
	if recs[0].key != "seckill:1:7:1" || recs[1].key != "seckill:1:7:2" {
		t.Fatalf("record keys = (%q, %q), want (seckill:1:7:1, seckill:1:7:2)", recs[0].key, recs[1].key)
	}
}

// TestPurchaseVipGroupExtendsAndNotes verifies a vip_group target renews the
// membership and writes the 0-point seckill_reward note with the v11 remark
// (plus the usual seckill_purchase deduction).
func TestPurchaseVipGroupExtendsAndNotes(t *testing.T) {
	s, _, ledger, vip := newTxFixture(t, purchaseNow, &Seckill{
		ID:          1,
		Status:      StatusOnline,
		Total:       10,
		PerUser:     1,
		PricePoints: 100,
		TargetType:  TargetTypeVipGroup,
		TargetID:    3,
		TargetLong:  "month",
	})
	vip.groupName = "黄金会员"
	vip.vipEndAt = "2027-01-16 12:00:00"

	p, err := s.Purchase(context.Background(), 42, 1, "S-42")
	if err != nil {
		t.Fatalf("Purchase: %v", err)
	}
	if p.VipEndAt != "2027-01-16 12:00:00" {
		t.Fatalf("VipEndAt = %q, want 2027-01-16 12:00:00", p.VipEndAt)
	}

	calls := vip.callsSnapshot()
	if len(calls) != 1 || calls[0].uid != 42 || calls[0].groupID != 3 || calls[0].duration != "month" {
		t.Fatalf("vip calls = %+v, want one ExtendVip(42, 3, month)", calls)
	}

	recs := ledger.recordsSnapshot()
	if len(recs) != 1 || recs[0].bizType != BizTypeSeckillPurchase || recs[0].delta != -100 {
		t.Fatalf("deduction records = %+v, want one seckill_purchase -100", recs)
	}

	notes := ledger.notesSnapshot()
	if len(notes) != 1 {
		t.Fatalf("notes = %d, want 1", len(notes))
	}
	n := notes[0]
	if n.uid != 42 || n.bizType != BizTypeSeckillReward || n.key != "seckill:1:42:1" || n.bizID != "1" {
		t.Fatalf("note = %+v", n)
	}
	if want := "秒杀到账：黄金会员（月卡）"; n.remark != want {
		t.Fatalf("note remark = %q, want %q", n.remark, want)
	}
}

// TestPurchaseInsufficientBalanceRollsBack verifies a failed deduction rolls
// the reservation back: sold and the seckill_user seq row must be undone and no
// ledger row may remain (v11 Db::transaction).
func TestPurchaseInsufficientBalanceRollsBack(t *testing.T) {
	insufficient := errors.New("points_insufficient_balance")
	s, store, ledger, _ := newTxFixture(t, purchaseNow, &Seckill{
		ID: 1, Status: StatusOnline, Total: 10, PerUser: 1, PricePoints: 500,
	})
	ledger.recordErr = insufficient

	_, err := s.Purchase(context.Background(), 42, 1, "S-42")
	if !errors.Is(err, insufficient) {
		t.Fatalf("err = %v, want insufficient", err)
	}
	if sold, _ := store.Sold(1); sold != 0 {
		t.Fatalf("sold = %d, want 0 (rolled back)", sold)
	}
	if got := store.Seq(1, 42, 1); got != "" {
		t.Fatalf("seckill_user seq row = %q, want rolled back", got)
	}
	if len(ledger.recordsSnapshot()) != 0 {
		t.Fatalf("ledger records = %d, want 0 (rolled back)", len(ledger.recordsSnapshot()))
	}
}

// TestPurchaseVipErrorRollsBack verifies a failed vip extension rolls the whole
// purchase back, including the already-applied deduction and the reservation.
func TestPurchaseVipErrorRollsBack(t *testing.T) {
	vipErr := errors.New("group_upgrade_invalid")
	s, store, ledger, vip := newTxFixture(t, purchaseNow, &Seckill{
		ID:          1,
		Status:      StatusOnline,
		Total:       10,
		PerUser:     1,
		PricePoints: 100,
		TargetType:  TargetTypeVipGroup,
		TargetID:    3,
		TargetLong:  "month",
	})
	vip.err = vipErr

	_, err := s.Purchase(context.Background(), 42, 1, "S-42")
	if !errors.Is(err, vipErr) {
		t.Fatalf("err = %v, want group_upgrade_invalid", err)
	}
	if sold, _ := store.Sold(1); sold != 0 {
		t.Fatalf("sold = %d, want 0 (rolled back)", sold)
	}
	if got := store.Seq(1, 42, 1); got != "" {
		t.Fatalf("seckill_user seq row = %q, want rolled back", got)
	}
	if len(ledger.recordsSnapshot()) != 0 || len(ledger.notesSnapshot()) != 0 {
		t.Fatalf("ledger rows = %d/%d, want 0/0 (rolled back)", len(ledger.recordsSnapshot()), len(ledger.notesSnapshot()))
	}
	if len(vip.callsSnapshot()) != 0 {
		t.Fatalf("vip calls not rolled back")
	}
}

// TestPurchaseConcurrentDeductOnce verifies the G04 tail: total=1 with N racing
// users, exactly one wins and only that winner deducts points, while sold ends
// at exactly 1.
func TestPurchaseConcurrentDeductOnce(t *testing.T) {
	s, store, ledger, _ := newTxFixture(t, purchaseNow, &Seckill{
		ID: 1, Status: StatusOnline, Total: 1, PerUser: 1, PricePoints: 100,
	})

	const users = 8
	results := make([]error, users)
	var wg sync.WaitGroup
	for i := 0; i < users; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, results[i] = s.Purchase(context.Background(), int64(i+1), 1, "S-"+strconv.Itoa(i+1))
		}(i)
	}
	wg.Wait()

	success := 0
	for _, err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, ErrSeckillSoldOut):
		default:
			t.Fatalf("unexpected error %v", err)
		}
	}
	if success != 1 {
		t.Fatalf("success = %d, want 1 (results: %v)", success, results)
	}
	if sold, _ := store.Sold(1); sold != 1 {
		t.Fatalf("sold = %d, want 1", sold)
	}
	if recs := ledger.recordsSnapshot(); len(recs) != 1 {
		t.Fatalf("ledger records = %d, want exactly 1 deduction", len(recs))
	}
}

// TestPurchaseReservationOnlyBackwardCompatible verifies New(store) keeps its
// reservation-only behavior even when the store implements BeginPurchaser: no
// deduction, no note and no vip extension for a price>0 vip_group purchase.
func TestPurchaseReservationOnlyBackwardCompatible(t *testing.T) {
	mem := NewMemoryStore(&Seckill{
		ID:          1,
		Status:      StatusOnline,
		Total:       10,
		PerUser:     1,
		PricePoints: 500,
		TargetType:  TargetTypeVipGroup,
		TargetID:    3,
		TargetLong:  "month",
	})
	ledger := &memLedger{balanceAfter: 5000}
	vip := &memVip{vipEndAt: "2027-01-16 12:00:00", groupName: "黄金会员"}
	store := &rollbackStore{MemoryStore: mem, ledger: ledger, vip: vip}
	s := New(store)
	s.now = func() time.Time { return purchaseNow }

	p, err := s.Purchase(context.Background(), 42, 1, "S-42")
	if err != nil {
		t.Fatalf("Purchase: %v", err)
	}
	if p.Key != "seckill:1:42:1" {
		t.Fatalf("Key = %q, want seckill:1:42:1", p.Key)
	}
	if p.BalanceAfter != nil || p.VipEndAt != "" {
		t.Fatalf("BalanceAfter=%v VipEndAt=%q, want nil/empty (reservation only)", p.BalanceAfter, p.VipEndAt)
	}
	if len(ledger.recordsSnapshot()) != 0 || len(ledger.notesSnapshot()) != 0 || len(vip.callsSnapshot()) != 0 {
		t.Fatalf("cross-domain effects fired on a reservation-only Service")
	}
	if sold, _ := store.Sold(1); sold != 1 {
		t.Fatalf("sold = %d, want 1", sold)
	}
}

// TestPurchaseLegacyDeducts verifies the non-transactional fallback path: a
// Store without BeginPurchaser still deducts through the wired ledger.
func TestPurchaseLegacyDeducts(t *testing.T) {
	mem := NewMemoryStore(&Seckill{ID: 1, Status: StatusOnline, Total: 10, PerUser: 1, PricePoints: 500})
	ledger := &memLedger{balanceAfter: 4500}
	s := NewWithLedger(mem, ledger, nil)
	s.now = func() time.Time { return purchaseNow }

	p, err := s.Purchase(context.Background(), 42, 1, "S-42")
	if err != nil {
		t.Fatalf("Purchase: %v", err)
	}
	if p.BalanceAfter == nil || *p.BalanceAfter != 4500 {
		t.Fatalf("BalanceAfter = %v, want 4500", p.BalanceAfter)
	}
	recs := ledger.recordsSnapshot()
	if len(recs) != 1 || recs[0].key != "seckill:1:42:1" || recs[0].delta != -500 {
		t.Fatalf("records = %+v", recs)
	}
	if sold, _ := mem.Sold(1); sold != 1 {
		t.Fatalf("sold = %d, want 1", sold)
	}
}

// TestD18 is the D18 domain entry for the seckill purchase wiring slice. It
// aggregates the gaps[3] acceptance assertions (deduction keyed by seq, zero
// price no-op, vip_group note, rollback on insufficient balance / vip failure,
// concurrent single deduction, backward-compatible reservation) so
// `go test -run '^TestD18$'` never passes with zero tests.
func TestD18(t *testing.T) {
	t.Run("A6", func(t *testing.T) {
		t.Run("DeductsPoints", TestPurchaseDeductsPoints)
		t.Run("PricePointsZeroNoDeduction", TestPurchasePricePointsZeroNoDeduction)
		t.Run("PerUserMultiDistinctKeys", TestPurchasePerUserMultiDistinctKeys)
		t.Run("VipGroupExtendsAndNotes", TestPurchaseVipGroupExtendsAndNotes)
		t.Run("InsufficientBalanceRollsBack", TestPurchaseInsufficientBalanceRollsBack)
		t.Run("VipErrorRollsBack", TestPurchaseVipErrorRollsBack)
		t.Run("ConcurrentDeductOnce", TestPurchaseConcurrentDeductOnce)
		t.Run("ReservationOnlyBackwardCompatible", TestPurchaseReservationOnlyBackwardCompatible)
		t.Run("LegacyDeducts", TestPurchaseLegacyDeducts)
	})
}
