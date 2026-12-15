package cards

import (
	"context"
	"errors"
	"sync"
	"testing"
)

// seedCard builds a synthetic card with a hashed password, so tests never
// fabricate stored hashes by hand.
func seedCard(no, plainPassword, money string, points int64, used bool) Card {
	c := Card{No: no, PasswordHash: HashPassword(plainPassword), Money: money, Points: points}
	if used {
		c.UseStatus = 1
		c.SaleStatus = 1
	}
	return c
}

// creditEntry records one ledger credit for assertions.
type creditEntry struct {
	UserID         uint64
	BizType        string
	IdempotencyKey string
	BizID          string
	Points         int64
}

// fakeLedger is an in-memory Ledger recording every credit.
type fakeLedger struct {
	mu      sync.Mutex
	credits []creditEntry
}

func (f *fakeLedger) Credit(_ context.Context, userID uint64, bizType, idempotencyKey, bizID string, points int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.credits = append(f.credits, creditEntry{UserID: userID, BizType: bizType, IdempotencyKey: idempotencyKey, BizID: bizID, Points: points})
	return nil
}

func (f *fakeLedger) snapshot() []creditEntry {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]creditEntry, len(f.credits))
	copy(out, f.credits)
	return out
}

// failingLedger rejects the credit so tests can assert the card update rolls
// back with the transaction instead of leaving a consumed-but-uncredited card.
type failingLedger struct {
	err   error
	calls int
}

func (f *failingLedger) Credit(_ context.Context, _ uint64, _, _, _ string, _ int64) error {
	f.calls++
	return f.err
}

// errorStore is a Store whose FindByNo always fails, modelling a persistence
// failure (v11 Db::name('card')->where('no', $no)->find() throwing on a broken
// connection). It lets the test assert the service propagates a lookup error
// verbatim instead of folding it into card_invalid / card_already_used.
type errorStore struct {
	err error
}

func (e *errorStore) FindByNo(context.Context, string) (*Card, error) { return nil, e.err }
func (e *errorStore) Consume(context.Context, string, uint64, string, func(context.Context) error) (bool, error) {
	return false, nil
}

func ctx() context.Context { return context.Background() }

func TestRedeemCreditsPointsNotFaceValue(t *testing.T) {
	// Face value 100.00 is only a display reference; the card actually credits
	// 5000 points (v11: `money` 面值参考, `points` 才是入账积分).
	store := NewMemoryStore(seedCard("CARD-001", "secret", "100.00", 5000, false))
	ledger := &fakeLedger{}
	svc := New(store, ledger, nil, nil)

	got, err := svc.Redeem(ctx(), 42, "CARD-001", "secret")
	if err != nil {
		t.Fatalf("Redeem: %v", err)
	}
	if got.No != "CARD-001" || got.Points != 5000 {
		t.Fatalf("result = %+v, want {CARD-001 5000}", got)
	}

	// Exactly one credit of 5000 points — never a conversion of money=100.00.
	credits := ledger.snapshot()
	if len(credits) != 1 {
		t.Fatalf("credits = %d, want 1", len(credits))
	}
	c := credits[0]
	if c.UserID != 42 || c.BizType != BizTypeCardRedeem || c.IdempotencyKey != "card:CARD-001" || c.BizID != "CARD-001" || c.Points != 5000 {
		t.Fatalf("credit = %+v, want {42 card_redeem card:CARD-001 CARD-001 5000}", c)
	}

	// The card is consumed: use_status and sale_status both become 1 (issue
	// #1266 — no "未售出但已使用" state).
	row, _ := store.FindByNo(ctx(), "CARD-001")
	if row.UseStatus != 1 || row.SaleStatus != 1 {
		t.Fatalf("use_status/sale_status = %d/%d, want 1/1", row.UseStatus, row.SaleStatus)
	}
	if row.UserID != 42 {
		t.Fatalf("user_id = %d, want 42", row.UserID)
	}
	if row.UsedAt == "" {
		t.Fatalf("used_at must be set")
	}
}

func TestRedeemPointsZeroCreditsNothing(t *testing.T) {
	store := NewMemoryStore(seedCard("CARD-Z", "pw", "0.00", 0, false))
	ledger := &fakeLedger{}
	svc := New(store, ledger, nil, nil)

	got, err := svc.Redeem(ctx(), 7, "CARD-Z", "pw")
	if err != nil {
		t.Fatalf("Redeem: %v", err)
	}
	if got.Points != 0 {
		t.Fatalf("points = %d, want 0", got.Points)
	}
	if len(ledger.snapshot()) != 0 {
		t.Fatalf("points=0 card must not credit the ledger")
	}
	row, _ := store.FindByNo(ctx(), "CARD-Z")
	if row.UseStatus != 1 {
		t.Fatalf("points=0 card must still be consumed, use_status=%d", row.UseStatus)
	}
}

func TestRedeemAlreadyUsed(t *testing.T) {
	store := NewMemoryStore(seedCard("CARD-U", "pw", "1.00", 100, true))
	ledger := &fakeLedger{}
	svc := New(store, ledger, nil, nil)

	_, err := svc.Redeem(ctx(), 1, "CARD-U", "pw")
	if !errors.Is(err, ErrCardAlreadyUsed) {
		t.Fatalf("err = %v, want ErrCardAlreadyUsed", err)
	}
	if Code(err) != CodeCardAlreadyUsed {
		t.Fatalf("code = %q, want %q", Code(err), CodeCardAlreadyUsed)
	}
	if len(ledger.snapshot()) != 0 {
		t.Fatalf("used card must not credit the ledger")
	}
}

func TestRedeemWrongPasswordIsCardInvalid(t *testing.T) {
	store := NewMemoryStore(seedCard("CARD-W", "right", "1.00", 100, false))
	ledger := &fakeLedger{}
	svc := New(store, ledger, nil, nil)

	_, err := svc.Redeem(ctx(), 1, "CARD-W", "wrong")
	if !errors.Is(err, ErrCardInvalid) {
		t.Fatalf("err = %v, want ErrCardInvalid", err)
	}
	if Code(err) != CodeCardInvalid {
		t.Fatalf("code = %q, want %q", Code(err), CodeCardInvalid)
	}
	row, _ := store.FindByNo(ctx(), "CARD-W")
	if row.UseStatus != 0 {
		t.Fatalf("wrong password must not consume the card")
	}
}

func TestRedeemUsedCardWrongPasswordIsCardInvalid(t *testing.T) {
	// v11 checks the password before the use_status fast path
	// (CardService.php:179-185), so an already-used card probed with a wrong
	// password still yields card_invalid — not card_already_used — keeping the
	// anti-probe merge intact: an attacker cannot distinguish a used card
	// number from an unknown one by the error code.
	store := NewMemoryStore(seedCard("CARD-UA", "right", "1.00", 100, true))
	ledger := &fakeLedger{}
	svc := New(store, ledger, nil, nil)

	_, err := svc.Redeem(ctx(), 1, "CARD-UA", "wrong")
	if !errors.Is(err, ErrCardInvalid) {
		t.Fatalf("err = %v, want ErrCardInvalid (password check precedes use_status)", err)
	}
	if Code(err) != CodeCardInvalid {
		t.Fatalf("code = %q, want %q", Code(err), CodeCardInvalid)
	}
	row, _ := store.FindByNo(ctx(), "CARD-UA")
	if row.UseStatus != 1 {
		t.Fatalf("use_status = %d, want unchanged 1", row.UseStatus)
	}
	if len(ledger.snapshot()) != 0 {
		t.Fatalf("wrong password must not credit the ledger")
	}
}

func TestRedeemUnknownCardIsCardInvalid(t *testing.T) {
	store := NewMemoryStore(seedCard("CARD-N", "pw", "1.00", 100, false))
	ledger := &fakeLedger{}
	svc := New(store, ledger, nil, nil)

	_, err := svc.Redeem(ctx(), 1, "NOPE", "pw")
	if !errors.Is(err, ErrCardInvalid) {
		t.Fatalf("err = %v, want ErrCardInvalid (merged with wrong-password)", err)
	}
	// Anti-probe: unknown card and wrong password share the same code.
	if Code(err) != CodeCardInvalid {
		t.Fatalf("code = %q, want %q", Code(err), CodeCardInvalid)
	}
}

func TestRedeemUppercasePasswordMatchesLowercaseInput(t *testing.T) {
	// v10 cards store uppercase passwords; redeem compares sha256(input) and
	// sha256(uppercase(input)) — a lowercase input must still match.
	store := NewMemoryStore(seedCard("CARD-C", "SECRET123", "1.00", 100, false))
	ledger := &fakeLedger{}
	svc := New(store, ledger, nil, nil)

	if _, err := svc.Redeem(ctx(), 1, "card-c", "secret123"); err != nil {
		t.Fatalf("lowercase input must redeem an uppercase-stored card: %v", err)
	}
}

func TestRedeemReturnsCanonicalNo(t *testing.T) {
	store := NewMemoryStore(seedCard("CARD-ABC", "pw", "1.00", 100, false))
	ledger := &fakeLedger{}
	svc := New(store, ledger, nil, nil)

	got, err := svc.Redeem(ctx(), 1, "card-abc", "pw")
	if err != nil {
		t.Fatalf("Redeem: %v", err)
	}
	if got.No != "CARD-ABC" {
		t.Fatalf("No = %q, want canonical %q", got.No, "CARD-ABC")
	}
	if len(ledger.snapshot()) != 1 || ledger.snapshot()[0].IdempotencyKey != "card:CARD-ABC" || ledger.snapshot()[0].BizID != "CARD-ABC" {
		t.Fatalf("idempotency key must use the canonical no, got %+v", ledger.snapshot())
	}
}

func TestRedeemTrimsNoAndPassword(t *testing.T) {
	// v11 redeem trims both inputs with PHP trim()'s default character list
	// (space, tab, LF, CR, NUL, VT) before lookup/hash, so a card number or
	// password carrying surrounding whitespace redeems like the bare value.
	store := NewMemoryStore(seedCard("CARD-T", "pw", "1.00", 100, false))
	ledger := &fakeLedger{}
	svc := New(store, ledger, nil, nil)

	got, err := svc.Redeem(ctx(), 1, " \tCARD-T\r\n", "\n\tpw ")
	if err != nil {
		t.Fatalf("Redeem: %v", err)
	}
	if got.No != "CARD-T" {
		t.Fatalf("No = %q, want trimmed canonical %q", got.No, "CARD-T")
	}
	credits := ledger.snapshot()
	if len(credits) != 1 || credits[0].BizID != "CARD-T" || credits[0].IdempotencyKey != "card:CARD-T" {
		t.Fatalf("trimmed redeem must credit once for the canonical no, got %+v", credits)
	}
}

func TestRedeemConcurrentMutualExclusion(t *testing.T) {
	store := NewMemoryStore(seedCard("CARD-X", "pw", "1.00", 5000, false))
	ledger := &fakeLedger{}
	svc := New(store, ledger, nil, nil)

	const n = 8
	results := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() {
			_, err := svc.Redeem(ctx(), 1, "CARD-X", "pw")
			results <- err
		}()
	}

	var success, alreadyUsed int
	for i := 0; i < n; i++ {
		err := <-results
		switch {
		case err == nil:
			success++
		case errors.Is(err, ErrCardAlreadyUsed):
			alreadyUsed++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if success != 1 || alreadyUsed != n-1 {
		t.Fatalf("success=%d alreadyUsed=%d, want 1/%d", success, alreadyUsed, n-1)
	}
	credits := ledger.snapshot()
	if len(credits) != 1 {
		t.Fatalf("concurrent redeem must credit exactly once, got %d", len(credits))
	}
	if credits[0].Points != 5000 {
		t.Fatalf("credited points = %d, want 5000", credits[0].Points)
	}
}

func TestRedeemRateLimitPerUserBeforeLookup(t *testing.T) {
	store := NewMemoryStore(
		seedCard("CARD-1", "pw", "10.00", 100, false),
		seedCard("CARD-2", "pw", "10.00", 100, false),
	)
	ledger := &fakeLedger{}
	svc := New(store, ledger, newCountingLimiter(), func() RateConfig {
		return RateConfig{Max: 1, Window: 60}
	})

	// First attempt (user 1) succeeds.
	if _, err := svc.Redeem(ctx(), 1, "CARD-1", "pw"); err != nil {
		t.Fatalf("first redeem: %v", err)
	}
	// Second attempt by the same user is rate-limited before touching CARD-2.
	_, err := svc.Redeem(ctx(), 1, "CARD-2", "pw")
	if !errors.Is(err, ErrTooManyRequests) {
		t.Fatalf("err = %v, want ErrTooManyRequests", err)
	}
	if Code(err) != CodeTooManyRequests {
		t.Fatalf("code = %q, want %q", Code(err), CodeTooManyRequests)
	}
	row, _ := store.FindByNo(ctx(), "CARD-2")
	if row.UseStatus != 0 {
		t.Fatalf("rate limit must short-circuit before card lookup, CARD-2 consumed")
	}
	// A different user has a separate bucket and is not blocked.
	if _, err := svc.Redeem(ctx(), 2, "CARD-2", "pw"); err != nil {
		t.Fatalf("other user must not be rate limited: %v", err)
	}
}

func TestRateConfigZeroMeansUnlimited(t *testing.T) {
	store := NewMemoryStore(
		seedCard("CARD-1", "pw", "1.00", 1, false),
		seedCard("CARD-2", "pw", "1.00", 1, false),
	)
	ledger := &fakeLedger{}
	// Max=0 disables the limit (v11 assert returns early), so the same user can
	// redeem both cards.
	svc := New(store, ledger, newCountingLimiter(), func() RateConfig {
		return RateConfig{Max: 0, Window: 60}
	})

	if _, err := svc.Redeem(ctx(), 1, "CARD-1", "pw"); err != nil {
		t.Fatalf("first redeem: %v", err)
	}
	if _, err := svc.Redeem(ctx(), 1, "CARD-2", "pw"); err != nil {
		t.Fatalf("max=0 must not rate limit: %v", err)
	}
}

func TestCodeMapping(t *testing.T) {
	cases := []struct {
		err  error
		code string
	}{
		{ErrCardInvalid, CodeCardInvalid},
		{ErrCardAlreadyUsed, CodeCardAlreadyUsed},
		{ErrTooManyRequests, CodeTooManyRequests},
		{errors.New("other"), ""},
		{nil, ""},
	}
	for _, c := range cases {
		if got := Code(c.err); got != c.code {
			t.Fatalf("Code(%v) = %q, want %q", c.err, got, c.code)
		}
	}
}

func TestRedeemLedgerFailureRollsBackCardUpdate(t *testing.T) {
	store := NewMemoryStore(seedCard("CARD-R", "pw", "100.00", 5000, false))
	ledger := &failingLedger{err: errors.New("ledger unavailable")}
	svc := New(store, ledger, nil, nil)

	_, err := svc.Redeem(ctx(), 9, "CARD-R", "pw")
	if err == nil || err.Error() != "ledger unavailable" {
		t.Fatalf("Redeem error = %v, want ledger error verbatim", err)
	}
	if ledger.calls != 1 {
		t.Fatalf("Credit calls = %d, want 1", ledger.calls)
	}
	// v11 wraps the conditional card update and ledger.record in one
	// Db::transaction: a credit failure must roll the card state back.
	row, _ := store.FindByNo(ctx(), "CARD-R")
	if row.UseStatus != 0 || row.SaleStatus != 0 || row.UserID != 0 || row.UsedAt != "" {
		t.Fatalf("card state after failed credit = %+v, want untouched unused card", row)
	}

	// A subsequent redeem after the transient ledger failure still succeeds.
	good := &fakeLedger{}
	svc2 := New(store, good, nil, nil)
	got, err := svc2.Redeem(ctx(), 9, "CARD-R", "pw")
	if err != nil {
		t.Fatalf("retry Redeem: %v", err)
	}
	if got.Points != 5000 || len(good.snapshot()) != 1 {
		t.Fatalf("retry result = %+v, credits = %d, want points 5000 / 1 credit", got, len(good.snapshot()))
	}
}

func TestRedeemNonZeroUseStatusRejected(t *testing.T) {
	// v11's conditional update is WHERE use_status=0; any non-zero state
	// (not only the documented 1) must be treated as already used and must
	// not be overwritten or credited.
	store := NewMemoryStore(Card{No: "CARD-ODD", PasswordHash: HashPassword("pw"), Money: "1.00", Points: 100, UseStatus: 2})
	ledger := &fakeLedger{}
	svc := New(store, ledger, nil, nil)

	_, err := svc.Redeem(ctx(), 1, "CARD-ODD", "pw")
	if !errors.Is(err, ErrCardAlreadyUsed) {
		t.Fatalf("err = %v, want ErrCardAlreadyUsed", err)
	}
	if len(ledger.snapshot()) != 0 {
		t.Fatalf("use_status=2 card must not credit ledger")
	}
	row, _ := store.FindByNo(ctx(), "CARD-ODD")
	if row.UseStatus != 2 {
		t.Fatalf("use_status = %d, want unchanged 2", row.UseStatus)
	}
}

func TestRedeemStoreLookupErrorPropagates(t *testing.T) {
	// A persistence failure during card lookup must propagate verbatim (the
	// HTTP adapter maps non-domain errors to 500), never fold into the
	// anti-probe card_invalid nor card_already_used — mirroring v11, where
	// Db::name('card')->find() throws instead of being swallowed.
	lookupErr := errors.New("db lookup failed")
	ledger := &fakeLedger{}
	svc := New(&errorStore{err: lookupErr}, ledger, nil, nil)

	_, err := svc.Redeem(ctx(), 1, "CARD-ANY", "pw")
	if !errors.Is(err, lookupErr) {
		t.Fatalf("Redeem err = %v, want lookup error verbatim", err)
	}
	if errors.Is(err, ErrCardInvalid) || errors.Is(err, ErrCardAlreadyUsed) {
		t.Fatalf("lookup error must not be folded into a domain code, got %v", err)
	}
	if Code(err) != "" {
		t.Fatalf("Code(%v) = %q, want empty (not a domain code)", err, Code(err))
	}
	if len(ledger.snapshot()) != 0 {
		t.Fatalf("lookup failure must not credit the ledger")
	}
}

func TestRedeemUppercaseFoldIsASCIIOnly(t *testing.T) {
	// PHP strtoupper() folds ASCII a-z only. A card whose stored password is
	// the non-ASCII uppercase rune must not match the lowercase input (Go's
	// Unicode-aware strings.ToUpper would incorrectly fold it).
	store := NewMemoryStore(seedCard("CARD-UNI", "PASSÄ", "1.00", 100, false))
	ledger := &fakeLedger{}
	svc := New(store, ledger, nil, nil)

	if _, err := svc.Redeem(ctx(), 1, "CARD-UNI", "passä"); !errors.Is(err, ErrCardInvalid) {
		t.Fatalf("err = %v, want ErrCardInvalid (PHP strtoupper is ASCII-only)", err)
	}
	row, _ := store.FindByNo(ctx(), "CARD-UNI")
	if row.UseStatus != 0 {
		t.Fatalf("card must remain unused after rejected password")
	}
}
