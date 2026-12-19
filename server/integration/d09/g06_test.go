package d09

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/upgrade"
)

// d09now is the fixed wall-clock anchor for every G06 scenario (synthetic).
var d09now = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

// groupLoader is the in-memory GroupLoader double for the upgrade quotation
// path. It mirrors the "missing row → nil" contract the real adapter must
// provide (user_group WHERE id=? AND status=1); the production GORM adapter
// stays the integrator's job (待联调) and is not re-modelled here.
type groupLoader struct {
	groups map[int]*upgrade.Group
}

func newGroupLoader(gs ...upgrade.Group) *groupLoader {
	l := &groupLoader{groups: make(map[int]*upgrade.Group)}
	for i := range gs {
		g := gs[i]
		l.groups[g.ID] = &g
	}
	return l
}

func (l *groupLoader) FindPurchasable(_ context.Context, groupID int) (*upgrade.Group, error) {
	g, ok := l.groups[groupID]
	if !ok {
		return nil, nil
	}
	cp := *g
	return &cp, nil
}

// monthGroup returns a purchasable (id=3, enabled, not free) group whose month
// tier costs exactly pointsMonth points, with no activity window — so QuotePrice
// resolves month → pointsMonth deterministically.
func monthGroup(pointsMonth int64) upgrade.Group {
	return upgrade.Group{
		ID: 3, Name: "VIP", Status: upgrade.StatusEnabled, PointsFree: upgrade.PointsFreeNo,
		PointsDay: 10, PointsWeek: 60, PointsMonth: pointsMonth, PointsYear: 20000,
		ActivityPoints:  map[string]int64{},
		ActivityStartAt: map[string]string{},
		ActivityEndAt:   map[string]string{},
	}
}

// upgradeLedger adapts the REAL 18-domain ledger.Service to the upgrade.Ledger
// interface (upgrade.Ledger.Record returns upgrade.LedgerRecord{ID, Replayed};
// ledger.Service.Record returns *ledger.Entry with IdempotentReplay). It is the
// exact shape production wiring supplies when the group-upgrade transaction
// deducts through PointsLedgerService.
type upgradeLedger struct{ svc *ledger.Service }

func (b upgradeLedger) Record(ctx context.Context, uid int64, bizType, idempotencyKey string, delta int64, bizID, remark string) (upgrade.LedgerRecord, error) {
	e, err := b.svc.Record(ctx, uid, bizType, idempotencyKey, delta, bizID, remark)
	if err != nil {
		return upgrade.LedgerRecord{}, err
	}
	return upgrade.LedgerRecord{ID: e.ID, Replayed: e.IdempotentReplay}, nil
}

// g06Wiring returns the real upgrade Service (transaction wired) plus the real
// ledger Service, over one shared *gorm.DB-backed ledger store and a seeded
// upgrade MemoryStore.
func g06Wiring(store *ledger.GormStore, loader *groupLoader, userID int64, vipEndAt *time.Time) (*upgrade.Service, *ledger.Service, *upgrade.MemoryStore) {
	ledgerSvc := ledger.New(store, nil, nil)
	mem := upgrade.NewMemoryStore()
	mem.SeedUser(userID, vipEndAt)
	svc := upgrade.NewUpgrade(loader, mem, upgradeLedger{svc: ledgerSvc}, nil)
	return svc, ledgerSvc, mem
}

// readGroupUpgradeRow returns the single group_upgrade points_log row for uid,
// asserting there is exactly one.
func readGroupUpgradeRow(t *testing.T, ledgerSvc *ledger.Service, uid int64) ledger.Entry {
	t.Helper()
	res, err := ledgerSvc.List(context.Background(), uid, "", "", "", 1, 20)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if res.Total != 1 || len(res.Items) != 1 {
		t.Fatalf("ledger rows = %d, want exactly 1 group_upgrade row", res.Total)
	}
	return res.Items[0]
}

// testG06UpgradeDeduction is the G06 positive composition: one group-upgrade
// transaction through the real upgrade Service deducts -100 through the real
// ledger GormStore, writes exactly one group_upgrade row with the v11 shape,
// leaves the balance at 0 and extends vip_end_at by 30 days.
func testG06UpgradeDeduction(t *testing.T) {
	db := openDB(t)
	seedUser(t, db, 42, 100, 0)
	svc, ledgerSvc, mem := g06Wiring(ledger.NewGormStore(db), newGroupLoader(monthGroup(100)), 42, nil)

	res, err := svc.Upgrade(context.Background(), 42, 3, upgrade.DurationMonth, "upgrade:42:2026-12", d09now)
	if err != nil {
		t.Fatalf("Upgrade = %v, want nil", err)
	}
	if res.Points != 100 {
		t.Fatalf("Upgrade points = %d, want 100", res.Points)
	}
	wantVip := time.Date(2027, 1, 14, 12, 0, 0, 0, time.UTC)
	if !res.VipEndAt.Equal(wantVip) {
		t.Fatalf("VipEndAt = %v, want %v", res.VipEndAt, wantVip)
	}

	if got := userPoints(t, db, 42); got != 0 {
		t.Fatalf("balance = %d, want 0 (100 - 100)", got)
	}
	if n := countPointsLog(t, db); n != 1 {
		t.Fatalf("points_log rows = %d, want 1", n)
	}

	row := readGroupUpgradeRow(t, ledgerSvc, 42)
	if row.Delta != -100 || row.BalanceAfter != 0 {
		t.Fatalf("row = %+v, want delta=-100 balance_after=0", row)
	}
	if row.BizType != ledger.BizGroupUpgrade {
		t.Fatalf("biz_type = %q, want %q", row.BizType, ledger.BizGroupUpgrade)
	}
	if row.BizID != "3" {
		t.Fatalf("biz_id = %q, want %q (target group id)", row.BizID, "3")
	}
	if row.Remark != "会员组升级：月卡" {
		t.Fatalf("remark = %q, want %q", row.Remark, "会员组升级：月卡")
	}
	if row.IdempotentReplay {
		t.Fatal("fresh deduction must not be reported as a replay")
	}

	// The grant reached the store exactly once.
	if vip, ok := mem.VipEndAt(42); !ok || vip == nil || !vip.Equal(wantVip) {
		t.Fatalf("store vip_end_at = %v/%v, want %v", vip, ok, wantVip)
	}
}

// testG06ConcurrentSameKey is the G06 concurrency + idempotency core: two
// concurrent same-key upgrades run as real goroutines. The upgrade MemoryStore
// serializes its transaction (the in-memory analogue of a single DB
// transaction), so exactly one deduction commits, the second resolves to a
// replay of the first-comer's row, the balance never goes negative, exactly one
// points_log row exists, and vip_end_at is extended once — not twice.
func testG06ConcurrentSameKey(t *testing.T) {
	db := openDB(t)
	seedUser(t, db, 42, 100, 0)
	svc, ledgerSvc, mem := g06Wiring(ledger.NewGormStore(db), newGroupLoader(monthGroup(100)), 42, nil)

	const n = 2
	results := make([]upgrade.UpgradeResult, n)
	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i], errs[i] = svc.Upgrade(context.Background(), 42, 3, upgrade.DurationMonth, "upgrade:42:2026-12", d09now)
		}(i)
	}
	close(start)
	wg.Wait()

	// Both calls succeed: a replay is not an error, and both report the
	// first-comer's outcome (same price, same vip_end_at).
	wantVip := time.Date(2027, 1, 14, 12, 0, 0, 0, time.UTC)
	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("Upgrade[%d] = %v, want nil (replay returns first-comer, not an error)", i, errs[i])
		}
		if results[i].Points != 100 {
			t.Fatalf("Upgrade[%d] points = %d, want 100", i, results[i].Points)
		}
		if !results[i].VipEndAt.Equal(wantVip) {
			t.Fatalf("Upgrade[%d] VipEndAt = %v, want %v (replay must return the first-comer's result)", i, results[i].VipEndAt, wantVip)
		}
	}

	// Balance never negative, exactly one row.
	if got := userPoints(t, db, 42); got != 0 {
		t.Fatalf("balance = %d, want 0 (never negative)", got)
	}
	if n := countPointsLog(t, db); n != 1 {
		t.Fatalf("points_log rows = %d, want 1 (deducted once)", n)
	}
	if row := readGroupUpgradeRow(t, ledgerSvc, 42); row.Delta != -100 || row.BalanceAfter != 0 {
		t.Fatalf("row = %+v, want delta=-100 balance_after=0", row)
	}

	// Grant extended once (顺延 once), never twice.
	if vip, ok := mem.VipEndAt(42); !ok || vip == nil || !vip.Equal(wantVip) {
		t.Fatalf("store vip_end_at = %v/%v, want %v (extended once)", vip, ok, wantVip)
	}
}

// testG06InsufficientBalance is the G06 failure negative: a group upgrade whose
// quoted price exceeds the available balance surfaces the 18-domain
// points_insufficient_balance verbatim, writes no ledger row, leaves the
// balance unchanged and does not grant vip_end_at.
func testG06InsufficientBalance(t *testing.T) {
	db := openDB(t)
	seedUser(t, db, 43, 50, 0)
	svc, _, mem := g06Wiring(ledger.NewGormStore(db), newGroupLoader(monthGroup(100)), 43, nil)

	_, err := svc.Upgrade(context.Background(), 43, 3, upgrade.DurationMonth, "upgrade:43:2026-12", d09now)
	if !errors.Is(err, ledger.ErrInsufficientBalance) {
		t.Fatalf("Upgrade err = %v, want ledger.ErrInsufficientBalance", err)
	}
	if code := ledger.Code(err); code != "points_insufficient_balance" {
		t.Fatalf("Code = %q, want points_insufficient_balance", code)
	}

	if got := userPoints(t, db, 43); got != 50 {
		t.Fatalf("balance = %d, want unchanged 50", got)
	}
	if n := countPointsLog(t, db); n != 0 {
		t.Fatalf("points_log rows = %d, want 0 (no deduction)", n)
	}
	if vip, ok := mem.VipEndAt(43); !ok || vip != nil {
		t.Fatalf("store vip_end_at = %v/%v, want nil/true (no grant on failure)", vip, ok)
	}
}
