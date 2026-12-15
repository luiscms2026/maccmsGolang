// Package t36 is the D07 cross-package integration slice for the mpt
// (会员付费点播) rule-dimension unlock pricing. It verifies the read-only
// module service/cmsplugin/mpt against the real points ledger
// (service/points/ledger) with real calls: the scope-anchored idempotency key
// mpt emits must be a valid caller key for the ledger's mpt_rule_unlock biz
// type, so the two packages' public contracts compose without drift.
//
// The mpt package owns two business rules — the unlock pricing conflict
// priority (lowest points, smallest-id tie-break) and scope-anchored unlock
// (P1-1: no double charge when a rule is deleted and recreated for the same
// scope). Its Repository persistence boundary and the GORM adapter are still
// 待联调; the only shipped Repository implementation is mpt.MemoryRepo, whose
// Unlock() emulates the ledger's idempotency locally instead of calling the
// real ledger.Service. This slice therefore verifies the contract the future
// adapter will rely on, by composing the real mpt rule resolution with the real
// ledger.Service over ledger.MemoryStore — no rule is re-modeled and no GORM
// adapter is fabricated.
//
// All data is synthetic; no database, cache, network or external service is
// touched.
package t36

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/mpt"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
)

// TestD07 is the domain-07 integration entry for the mpt unlock pricing slice,
// wired at the service level against the real points ledger.
func TestD07(t *testing.T) {
	t.Run("mpt_scope_key_is_valid_ledger_caller_key", testMPTScopeKeyIsValidLedgerCallerKey)
	t.Run("conflict_priority_resolves_debit_amount", testConflictPriorityResolvesDebitAmount)
	t.Run("scope_anchoring_no_double_charge_across_rule_recreate", testScopeAnchoringNoDoubleCharge)
	t.Run("different_users_and_scopes_charge_independently", testIndependentCharges)
	t.Run("insufficient_balance_propagates", testInsufficientBalancePropagates)
}

// unlockDebit performs exactly the ledger call the mpt GORM adapter will make
// after mpt.Service.Unlock resolves a rule (v11 MptRuleService::unlock): one
// negative Record with the scope-anchored caller key and the mpt_rule_unlock
// biz type. biz_id is the scope identity "scope_type:scope_id" and the remark
// is v11's fixed "分类/专题批量解锁".
func unlockDebit(ctx context.Context, svc *ledger.Service, uid, points int64, scopeType string, scopeID int64) (*ledger.Entry, error) {
	return svc.Record(ctx, uid, ledger.BizMptRuleUnlock,
		mpt.IdempotencyKey(scopeType, scopeID), -points,
		scopeType+":"+strconv.FormatInt(scopeID, 10), "分类/专题批量解锁")
}

// testMPTScopeKeyIsValidLedgerCallerKey verifies the cross-package key
// composition: the mpt scope key is a valid caller key for the ledger's
// mpt_rule_unlock biz type, and the ledger's BuildIdempotencyKey prefixes it
// with {bizType}:{uid} exactly as v11 does — so distinct users or scopes can
// never collide on the stored idempotency key.
func testMPTScopeKeyIsValidLedgerCallerKey(t *testing.T) {
	ctx := context.Background()

	if !ledger.IsKnown(ledger.BizMptRuleUnlock) {
		t.Fatal("ledger.BizMptRuleUnlock is not in the points biz-type registry")
	}

	const uid int64 = 7
	scopeKey := mpt.IdempotencyKey(mpt.ScopeType, 42)
	if scopeKey != "mpt_scope:type:42" {
		t.Fatalf("mpt.IdempotencyKey(type,42) = %q, want mpt_scope:type:42", scopeKey)
	}

	fullKey := ledger.BuildIdempotencyKey(ledger.BizMptRuleUnlock, uid, scopeKey)
	if fullKey != "mpt_rule_unlock:7:mpt_scope:type:42" {
		t.Fatalf("composed full key = %q, want mpt_rule_unlock:7:mpt_scope:type:42", fullKey)
	}

	// The composed key is exactly what a real debit stores, so a ledger replay
	// lookup keyed on the scope is addressable via IsReplay.
	store := ledger.NewMemoryStore()
	store.SeedUser(uid, 100, 0)
	ls := ledger.New(store, nil, nil)

	if _, err := ls.Record(ctx, uid, ledger.BizMptRuleUnlock, scopeKey, -40, "type:42", "分类/专题批量解锁"); err != nil {
		t.Fatalf("Record with mpt scope key: %v", err)
	}
	replay, err := ls.IsReplay(ctx, ledger.BizMptRuleUnlock, uid, scopeKey)
	if err != nil || !replay {
		t.Fatalf("IsReplay(mpt scope key) = (%v, %v), want (true, nil)", replay, err)
	}
}

// testConflictPriorityResolvesDebitAmount verifies the composition that the
// 定价冲突优先级 contract implies: mpt resolves the winning rule (lowest
// points; smallest id on tie) and the winning rule's points are exactly the
// amount the real ledger debits for the winning scope.
func testConflictPriorityResolvesDebitAmount(t *testing.T) {
	ctx := context.Background()

	// A vod of type 10 belonging to topic 55 matches a 80-point type rule and a
	// 30-point topic rule → the topic rule wins (lowest points).
	repo := mpt.NewMemoryRepo()
	repo.SetEnabled(true)
	repo.AddRule(mpt.Rule{ID: 1, ScopeType: mpt.ScopeType, ScopeID: 10, Points: 80, Status: mpt.RuleEnabled})
	repo.AddTopicRelation(100, 55)
	repo.AddRule(mpt.Rule{ID: 2, ScopeType: mpt.ScopeTopic, ScopeID: 55, Points: 30, Status: mpt.RuleEnabled})

	rule, err := mpt.New(repo).FindApplicableRule(ctx, 10, 100)
	if err != nil || rule == nil {
		t.Fatalf("FindApplicableRule = (%v, %v), want the topic rule", rule, err)
	}
	if rule.ID != 2 || rule.ScopeType != mpt.ScopeTopic || rule.ScopeID != 55 || rule.Points != 30 {
		t.Fatalf("resolved rule = %+v, want id=2 topic/55 points=30", *rule)
	}

	// The winning rule's points drive the real debit, keyed on the winning scope.
	const uid int64 = 9
	store := ledger.NewMemoryStore()
	store.SeedUser(uid, 100, 0)
	ls := ledger.New(store, nil, nil)

	entry, err := unlockDebit(ctx, ls, uid, rule.Points, rule.ScopeType, rule.ScopeID)
	if err != nil {
		t.Fatalf("unlockDebit: %v", err)
	}
	if entry.Delta != -30 || entry.BalanceAfter != 70 {
		t.Fatalf("entry = %+v, want delta=-30 balance_after=70", *entry)
	}
	if entry.BizType != ledger.BizMptRuleUnlock {
		t.Fatalf("BizType = %q, want %q", entry.BizType, ledger.BizMptRuleUnlock)
	}

	points, frozen, ok := store.Account(uid)
	if !ok || points != 70 || frozen != 0 {
		t.Fatalf("account = (%d, %d, %v), want (70, 0, true)", points, frozen, ok)
	}
}

// testScopeAnchoringNoDoubleCharge verifies the P1-1 scope anchoring across the
// ledger boundary: a deleted rule and a recreated rule for the same scope share
// one scope key, so the real ledger sees the second unlock as a replay and does
// not debit again.
func testScopeAnchoringNoDoubleCharge(t *testing.T) {
	ctx := context.Background()

	const uid int64 = 9
	// Rule A (deleted later) and rule B (recreated) both target scope type/10.
	ruleA := mpt.Rule{ID: 1, ScopeType: mpt.ScopeType, ScopeID: 10, Points: 50, Status: mpt.RuleEnabled}
	ruleB := mpt.Rule{ID: 2, ScopeType: mpt.ScopeType, ScopeID: 10, Points: 50, Status: mpt.RuleEnabled}

	keyA := mpt.IdempotencyKey(ruleA.ScopeType, ruleA.ScopeID)
	keyB := mpt.IdempotencyKey(ruleB.ScopeType, ruleB.ScopeID)
	if keyA != keyB {
		t.Fatalf("scope keys drifted across rule recreate: %q vs %q", keyA, keyB)
	}

	store := ledger.NewMemoryStore()
	store.SeedUser(uid, 100, 0)
	ls := ledger.New(store, nil, nil)

	first, err := unlockDebit(ctx, ls, uid, ruleA.Points, ruleA.ScopeType, ruleA.ScopeID)
	if err != nil {
		t.Fatalf("first unlockDebit: %v", err)
	}
	if first.IdempotentReplay {
		t.Fatalf("first debit reported IdempotentReplay")
	}

	// Rule A is deleted and rule B recreated for the same scope: the same scope
	// key reaches the ledger, which returns the committed row with no new debit.
	second, err := unlockDebit(ctx, ls, uid, ruleB.Points, ruleB.ScopeType, ruleB.ScopeID)
	if err != nil {
		t.Fatalf("second unlockDebit: %v", err)
	}
	if !second.IdempotentReplay || second.ID != first.ID {
		t.Fatalf("second debit = %+v, want IdempotentReplay with the first row id %d", *second, first.ID)
	}

	points, _, ok := store.Account(uid)
	if !ok || points != 50 {
		t.Fatalf("balance after replay = %d, want 50 (no double charge)", points)
	}
	if store.RowCount() != 1 {
		t.Fatalf("ledger rows = %d, want 1", store.RowCount())
	}
}

// testIndependentCharges verifies the ledger key shape keeps the two axes
// independent: the same scope debits once per user, and the same user debits
// once per scope — neither crosses the other's idempotency key.
func testIndependentCharges(t *testing.T) {
	ctx := context.Background()

	store := ledger.NewMemoryStore()
	store.SeedUser(1, 100, 0)
	store.SeedUser(2, 100, 0)
	ls := ledger.New(store, nil, nil)

	// User 1 unlocks scope type/10, then user 2 unlocks the same scope: two
	// distinct debits (uid is part of the ledger key).
	for _, uid := range []int64{1, 2} {
		if _, err := unlockDebit(ctx, ls, uid, 50, mpt.ScopeType, 10); err != nil {
			t.Fatalf("unlockDebit(uid=%d, type/10): %v", uid, err)
		}
	}

	// User 1 then unlocks a different scope (topic/55): a third distinct debit.
	if _, err := unlockDebit(ctx, ls, 1, 30, mpt.ScopeTopic, 55); err != nil {
		t.Fatalf("unlockDebit(uid=1, topic/55): %v", err)
	}

	if store.RowCount() != 3 {
		t.Fatalf("ledger rows = %d, want 3 (two users one scope + one user second scope)", store.RowCount())
	}

	p1, _, ok1 := store.Account(1)
	p2, _, ok2 := store.Account(2)
	if !ok1 || p1 != 20 {
		t.Fatalf("user 1 balance = %d, want 20 (100-50-30)", p1)
	}
	if !ok2 || p2 != 50 {
		t.Fatalf("user 2 balance = %d, want 50 (100-50)", p2)
	}
}

// testInsufficientBalancePropagates verifies the mpt-documented failure
// contract at the real ledger boundary: when the user's balance cannot cover
// the resolved price, the ledger reports points_insufficient_balance and
// nothing is written, so mpt.Service.Unlock would surface it unchanged.
func testInsufficientBalancePropagates(t *testing.T) {
	ctx := context.Background()

	const uid int64 = 9
	store := ledger.NewMemoryStore()
	store.SeedUser(uid, 20, 0) // rule price is 50
	ls := ledger.New(store, nil, nil)

	_, err := unlockDebit(ctx, ls, uid, 50, mpt.ScopeType, 10)
	if !errors.Is(err, ledger.ErrInsufficientBalance) {
		t.Fatalf("err = %v, want ErrInsufficientBalance", err)
	}
	if code := ledger.Code(err); code != "points_insufficient_balance" {
		t.Fatalf("machine code = %q, want points_insufficient_balance", code)
	}

	points, _, ok := store.Account(uid)
	if !ok || points != 20 {
		t.Fatalf("balance after rejected debit = %d, want 20 (unchanged)", points)
	}
	if store.RowCount() != 0 {
		t.Fatalf("ledger rows = %d, want 0 (nothing written on insufficient balance)", store.RowCount())
	}
}
