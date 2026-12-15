// Package t47_test contains the D09 卡密 cross-module integration tests: they
// drive cards.Service.Redeem through t47.LedgerAdapter into the real 18-domain
// points ledger and assert the two v11 rules the task names —
//
//  1. face value vs points: `money` is display-only and never credited;
//     `points` (when > 0) is what the real ledger receives;
//  2. use_status/sale_status mutual exclusion: a card is consumed exactly once,
//     and concurrent or repeated redemptions yield a single success and a
//     single ledger credit.
//
// These are integration tests, not unit tests: the cards slice's own
// cards_test.go asserts the same rules against a fake Ledger, while here the
// ledger is the real implementation (service/points/ledger + MemoryStore), so
// the credit actually lands as a persisted ledger row with the correct
// biz_type, idempotency key, delta and balance. All data is synthetic.
package t47_test

import (
	"context"
	"errors"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/integration/w6/t47"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/cards"
)

const testUserID int64 = 42

// harness wires cards.Service to the real points ledger through t47.LedgerAdapter.
type harness struct {
	svc      *cards.Service
	ledger   *ledger.Service
	ledgerDB *ledger.MemoryStore
	cards    *cards.MemoryStore
}

// newHarness seeds one synthetic user account (the redeem credit requires an
// existing points account, as in v11 where the redeemer is a logged-in member)
// and the given synthetic cards. A nil limiter and rate provider keep the
// focus on the two rules under test; rate limiting is the cards slice's own
// concern and already covered by its unit tests.
func newHarness(t *testing.T, seed ...cards.Card) *harness {
	t.Helper()
	ls := ledger.NewMemoryStore()
	ls.SeedUser(testUserID, 0, 0)
	ledgerSvc := ledger.New(ls, nil, nil)
	cardStore := cards.NewMemoryStore(seed...)
	svc := cards.New(cardStore, &t47.LedgerAdapter{Svc: ledgerSvc}, nil, nil)
	return &harness{svc: svc, ledger: ledgerSvc, ledgerDB: ls, cards: cardStore}
}

// seedCard builds a synthetic unused card with a hashed password (never a
// hand-crafted hash), mirroring the cards slice's own test fixture.
func seedCard(no, plainPassword, money string, points int64) cards.Card {
	return cards.Card{
		No:           no,
		PasswordHash: cards.HashPassword(plainPassword),
		Money:        money,
		Points:       points,
		UseStatus:    0,
		SaleStatus:   1,
	}
}

func ctx() context.Context { return context.Background() }

// TestRedeemCreditsPointsNotFaceValue redeems a card whose printed face value
// is 100.00 but whose redeemable points are 5000, and asserts the *real*
// ledger receives exactly 5000 points — never 100, never a money->points
// conversion — with the v11 biz_type/idempotency-key/remark shape.
func TestRedeemCreditsPointsNotFaceValue(t *testing.T) {
	h := newHarness(t, seedCard("CARD-A01", "secret", "100.00", 5000))

	got, err := h.svc.Redeem(ctx(), uint64(testUserID), "CARD-A01", "secret")
	if err != nil {
		t.Fatalf("Redeem: %v", err)
	}
	if got.No != "CARD-A01" || got.Points != 5000 {
		t.Fatalf("result = %+v, want {CARD-A01 5000}", got)
	}

	// Face value 100.00 never enters the ledger: balance is the 5000 points.
	balance, err := h.ledger.Balance(ctx(), testUserID)
	if err != nil {
		t.Fatalf("Balance: %v", err)
	}
	if balance != 5000 {
		t.Fatalf("balance = %d, want 5000 (money 100.00 must not be credited)", balance)
	}

	// Exactly one ledger row with the v11 card_redeem shape.
	rows := h.ledgerDB.Rows()
	if len(rows) != 1 {
		t.Fatalf("ledger rows = %d, want 1", len(rows))
	}
	r := rows[0]
	if r.Delta != 5000 || r.BalanceAfter != 5000 {
		t.Fatalf("entry delta/balance = %d/%d, want 5000/5000", r.Delta, r.BalanceAfter)
	}
	if r.BizType != ledger.BizCardRedeem || r.BizID != "CARD-A01" {
		t.Fatalf("entry biz_type/biz_id = %q/%q, want %q/%q", r.BizType, r.BizID, ledger.BizCardRedeem, "CARD-A01")
	}
	if r.Remark != t47.LedgerRemark {
		t.Fatalf("entry remark = %q, want %q", r.Remark, t47.LedgerRemark)
	}
	if r.IdempotentReplay {
		t.Fatalf("fresh redeem must not be a replay")
	}

	// The credit is indexed under the v11 full key card_redeem:<uid>:card:<no>.
	fullKey := ledger.BuildIdempotencyKey(ledger.BizCardRedeem, testUserID, "card:CARD-A01")
	if e, err := h.ledgerDB.FindByIdempotencyKey(ctx(), fullKey); err != nil || e == nil {
		t.Fatalf("FindByIdempotencyKey(%q) = %v, %v; want a row", fullKey, e, err)
	}

	// The card is consumed: use_status and sale_status both 1 (issue #1266).
	row, _ := h.cards.FindByNo(ctx(), "CARD-A01")
	if row.UseStatus != 1 || row.SaleStatus != 1 || row.UserID != uint64(testUserID) {
		t.Fatalf("card after redeem = %+v, want use_status=1 sale_status=1 user_id=%d", row, testUserID)
	}
}

// TestRedeemZeroPointsCreditsNothing redeems a card with a display face value
// but points=0: the card is still consumed (use_status=1), but the real ledger
// must stay untouched — zero rows, zero balance change.
func TestRedeemZeroPointsCreditsNothing(t *testing.T) {
	h := newHarness(t, seedCard("CARD-Z", "pw", "50.00", 0))

	got, err := h.svc.Redeem(ctx(), uint64(testUserID), "CARD-Z", "pw")
	if err != nil {
		t.Fatalf("Redeem: %v", err)
	}
	if got.Points != 0 {
		t.Fatalf("points = %d, want 0", got.Points)
	}

	if balance, _ := h.ledger.Balance(ctx(), testUserID); balance != 0 {
		t.Fatalf("balance = %d, want 0 (points=0 card must not credit)", balance)
	}
	if n := h.ledgerDB.RowCount(); n != 0 {
		t.Fatalf("ledger rows = %d, want 0", n)
	}
	row, _ := h.cards.FindByNo(ctx(), "CARD-Z")
	if row.UseStatus != 1 {
		t.Fatalf("points=0 card must still be consumed, use_status=%d", row.UseStatus)
	}
}

// TestRedeemConcurrentMutualExclusion drives one card through N concurrent
// redemptions and asserts the v11 conditional update yields exactly one
// success and exactly one ledger credit of the full points value.
func TestRedeemConcurrentMutualExclusion(t *testing.T) {
	h := newHarness(t, seedCard("CARD-X", "pw", "10.00", 3000))

	const n = 8
	results := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() {
			_, err := h.svc.Redeem(ctx(), uint64(testUserID), "CARD-X", "pw")
			results <- err
		}()
	}

	var success, alreadyUsed int
	for i := 0; i < n; i++ {
		err := <-results
		switch {
		case err == nil:
			success++
		case errors.Is(err, cards.ErrCardAlreadyUsed):
			alreadyUsed++
		default:
			t.Fatalf("unexpected redeem error: %v", err)
		}
	}
	if success != 1 || alreadyUsed != n-1 {
		t.Fatalf("success=%d alreadyUsed=%d, want 1/%d", success, alreadyUsed, n-1)
	}

	if balance, _ := h.ledger.Balance(ctx(), testUserID); balance != 3000 {
		t.Fatalf("balance = %d, want exactly 3000 (one credit)", balance)
	}
	if rows := h.ledgerDB.Rows(); len(rows) != 1 || rows[0].Delta != 3000 {
		t.Fatalf("ledger rows = %+v, want exactly one row with delta 3000", rows)
	}
	row, _ := h.cards.FindByNo(ctx(), "CARD-X")
	if row.UseStatus != 1 || row.SaleStatus != 1 {
		t.Fatalf("card = %+v, want use_status=1 sale_status=1", row)
	}
}

// TestRedeemAlreadyUsedNoSecondCredit redeems a card, then redeems the same
// card again: the second attempt is rejected with card_already_used and the
// real ledger still holds exactly one credit.
func TestRedeemAlreadyUsedNoSecondCredit(t *testing.T) {
	h := newHarness(t, seedCard("CARD-U", "pw", "5.00", 700))

	if _, err := h.svc.Redeem(ctx(), uint64(testUserID), "CARD-U", "pw"); err != nil {
		t.Fatalf("first Redeem: %v", err)
	}
	_, err := h.svc.Redeem(ctx(), uint64(testUserID), "CARD-U", "pw")
	if !errors.Is(err, cards.ErrCardAlreadyUsed) {
		t.Fatalf("second Redeem err = %v, want ErrCardAlreadyUsed", err)
	}
	if cards.Code(err) != cards.CodeCardAlreadyUsed {
		t.Fatalf("code = %q, want %q", cards.Code(err), cards.CodeCardAlreadyUsed)
	}
	if balance, _ := h.ledger.Balance(ctx(), testUserID); balance != 700 {
		t.Fatalf("balance = %d, want 700 (no second credit)", balance)
	}
	if n := h.ledgerDB.RowCount(); n != 1 {
		t.Fatalf("ledger rows = %d, want 1", n)
	}
}

// TestContractAlignment pins the cross-module machine codes: the cards slice's
// biz_type and rate-limit domain must equal the ledger's registered
// card_redeem biz type, so the adapter's pass-through cannot silently diverge.
func TestContractAlignment(t *testing.T) {
	if cards.BizTypeCardRedeem != ledger.BizCardRedeem {
		t.Fatalf("cards.BizTypeCardRedeem %q != ledger.BizCardRedeem %q", cards.BizTypeCardRedeem, ledger.BizCardRedeem)
	}
	if cards.DomainCardRedeem != ledger.BizCardRedeem {
		t.Fatalf("cards.DomainCardRedeem %q != ledger.BizCardRedeem %q", cards.DomainCardRedeem, ledger.BizCardRedeem)
	}
	if !ledger.IsKnown(cards.BizTypeCardRedeem) {
		t.Fatalf("cards.BizTypeCardRedeem %q is not a known ledger biz type", cards.BizTypeCardRedeem)
	}
}

// TestRedeemLedgerMissingAccountRollsBackCard redeems for a user with no
// points account: the real ledger returns ErrNotFound, which must propagate
// and roll the card update back (v11 Db::transaction) — the card stays unused.
// Seeding the account and retrying then succeeds, proving the boundary is a
// genuine transaction, not a best-effort credit.
func TestRedeemLedgerMissingAccountRollsBackCard(t *testing.T) {
	card := seedCard("CARD-R", "pw", "100.00", 5000)
	cardStore := cards.NewMemoryStore(card)
	ls := ledger.NewMemoryStore() // user 9 has no account
	ledgerSvc := ledger.New(ls, nil, nil)
	svc := cards.New(cardStore, &t47.LedgerAdapter{Svc: ledgerSvc}, nil, nil)

	_, err := svc.Redeem(ctx(), 9, "CARD-R", "pw")
	if !errors.Is(err, ledger.ErrNotFound) {
		t.Fatalf("Redeem err = %v, want ledger.ErrNotFound", err)
	}
	row, _ := cardStore.FindByNo(ctx(), "CARD-R")
	if row.UseStatus != 0 || row.SaleStatus != 1 || row.UserID != 0 {
		t.Fatalf("card after failed credit = %+v, want unused (use_status=0)", row)
	}
	if n := ls.RowCount(); n != 0 {
		t.Fatalf("ledger rows = %d, want 0 after rollback", n)
	}

	// Seed the account and retry the same card: now it succeeds end-to-end.
	ls.SeedUser(9, 0, 0)
	if _, err := svc.Redeem(ctx(), 9, "CARD-R", "pw"); err != nil {
		t.Fatalf("retry Redeem: %v", err)
	}
	if balance, _ := ledgerSvc.Balance(ctx(), 9); balance != 5000 {
		t.Fatalf("balance after retry = %d, want 5000", balance)
	}
}
