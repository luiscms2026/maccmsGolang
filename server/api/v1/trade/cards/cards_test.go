package cards

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	cardsvc "github.com/flipped-aurora/gin-vue-admin/server/service/trade/cards"
	"github.com/gin-gonic/gin"
)

// hexTraceID matches a valid trace id: exactly 32 lowercase hex chars.
var hexTraceID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// seedCard builds a synthetic card with a hashed password, so tests never
// fabricate stored hashes by hand (the plaintext is hashed via
// cardsvc.HashPassword, mirroring v11 hash('sha256', $password)).
func seedCard(no, plainPassword string, points int64, used bool) cardsvc.Card {
	c := cardsvc.Card{No: no, PasswordHash: cardsvc.HashPassword(plainPassword), Money: "100.00", Points: points}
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

// fakeLedger is an in-memory cards.Ledger recording every credit.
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

// countingLimiter implements cards.Limiter with v11 assert's fixed window:
// max<=0 or window<=0 means unlimited; otherwise the Nth call for the same
// (domain, identity) succeeds while N <= max and fails afterwards. It is not
// shared across processes and models the per-user_id rate bucket.
type countingLimiter struct {
	mu     sync.Mutex
	counts map[string]int
}

func newCountingLimiter() *countingLimiter {
	return &countingLimiter{counts: make(map[string]int)}
}

func (l *countingLimiter) Assert(domain, identity string, max, window int) error {
	if max <= 0 || window <= 0 {
		return nil
	}
	key := domain + ":" + identity
	l.mu.Lock()
	defer l.mu.Unlock()
	l.counts[key]++
	if l.counts[key] > max {
		return cardsvc.ErrTooManyRequests
	}
	return nil
}

// stubResolver is a UserResolver double returning a fixed member identity.
type stubResolver struct {
	userID uint64
	ok     bool
}

func (r stubResolver) ResolveUser(*gin.Context) (uint64, bool) { return r.userID, r.ok }

// spyService records Redeem invocations for the adapter wiring assertions.
type spyService struct {
	result cardsvc.RedeemResult
	err    error
	calls  int
}

func (s *spyService) Redeem(context.Context, uint64, string, string) (*cardsvc.RedeemResult, error) {
	s.calls++
	return &s.result, s.err
}

// seeded builds a handler over a real cards.Service (MemoryStore + fake
// ledger + optional limiter/rate) with the given cards and one member identity.
func seeded(rate cardsvc.RateConfig, limiter cardsvc.Limiter, uid uint64, seeds ...cardsvc.Card) (*RedeemApi, *cardsvc.MemoryStore, *fakeLedger) {
	store := cardsvc.NewMemoryStore(seeds...)
	ledger := &fakeLedger{}
	svc := cardsvc.New(store, ledger, limiter, func() cardsvc.RateConfig { return rate })
	api := NewRedeemApi(svc, stubResolver{userID: uid, ok: true})
	return api, store, ledger
}

func newRouter(api *RedeemApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRedeemRouter(r.Group("/api"), api)
	return r
}

// envelope is the frontend v11-native body for decoding.
type envelope struct {
	Status  string          `json:"status"`
	Data    json.RawMessage `json:"data"`
	Error   string          `json:"error"`
	Message string          `json:"message"`
	TraceID string          `json:"trace_id"`
}

// redeemData is the success data payload {no,points}.
type redeemData struct {
	No     string `json:"no"`
	Points int64  `json:"points"`
}

// do drives the real handler through a gin engine with a JSON POST body.
func do(t *testing.T, r *gin.Engine, body string, header map[string]string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, RedeemPath, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

// TestD09 is the D09 domain entry owned by this package: the frontend
// card-redeem endpoint (POST /api/trade/cards/redeem). It runs the acceptance
// V36955 from reference/raw/trace.tsv.
func TestD09(t *testing.T) {
	t.Run("V36955", testD09V36955CardRedeem)
}

func testD09V36955CardRedeem(t *testing.T) {
	t.Run("success_redeems_and_credits", testRedeemSuccess)
	t.Run("duplicate_submit_already_used", testRedeemDuplicateSubmit)
	t.Run("wrong_password_card_invalid", testRedeemWrongPassword)
	t.Run("unknown_card_card_invalid", testRedeemUnknownCard)
	t.Run("rejects_extra_key", testRedeemRejectsExtraKey)
	t.Run("missing_no_or_password", testRedeemMissingFields)
	t.Run("rejects_wrong_type", testRedeemRejectsWrongType)
	t.Run("rejects_over_length", testRedeemRejectsOverLength)
	t.Run("rate_limit_429", testRedeemRateLimit)
	t.Run("unauthenticated_401", testRedeemUnauthenticated)
	t.Run("service_error_maps_internal_error", testRedeemServiceErrorInternal)
	t.Run("trace_id_reuse_and_generate", testRedeemTraceID)
}

func testRedeemSuccess(t *testing.T) {
	api, store, ledger := seeded(cardsvc.RateConfig{}, nil, 42, seedCard("CARD-001", "secret", 5000, false))
	r := newRouter(api)

	w, env := do(t, r, `{"no":"CARD-001","password":"secret"}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "ok" {
		t.Fatalf("status = %q, want ok", env.Status)
	}
	if !hexTraceID.MatchString(env.TraceID) {
		t.Fatalf("trace_id = %q, want 32 lowercase hex", env.TraceID)
	}
	if w.Header().Get("X-Trace-Id") != env.TraceID {
		t.Fatalf("X-Trace-Id = %q, want %q", w.Header().Get("X-Trace-Id"), env.TraceID)
	}

	var data redeemData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if data.No != "CARD-001" || data.Points != 5000 {
		t.Fatalf("data = %+v, want {CARD-001 5000}", data)
	}

	// Side effects: card consumed (use_status/sale_status both 1, user 42) and
	// exactly one card_redeem credit of 5000 points with the v11 idempotency
	// key 'card:CARD-001'.
	row, err := store.FindByNo(context.Background(), "CARD-001")
	if err != nil {
		t.Fatalf("FindByNo: %v", err)
	}
	if row == nil || row.UseStatus != 1 || row.SaleStatus != 1 || row.UserID != 42 {
		t.Fatalf("card state = %+v, want consumed (use_status=1 sale_status=1 user_id=42)", row)
	}
	credits := ledger.snapshot()
	if len(credits) != 1 {
		t.Fatalf("credits = %d, want 1", len(credits))
	}
	c := credits[0]
	if c.UserID != 42 || c.BizType != cardsvc.BizTypeCardRedeem || c.IdempotencyKey != "card:CARD-001" || c.BizID != "CARD-001" || c.Points != 5000 {
		t.Fatalf("credit = %+v, want {42 card_redeem card:CARD-001 CARD-001 5000}", c)
	}
}

func testRedeemDuplicateSubmit(t *testing.T) {
	api, store, ledger := seeded(cardsvc.RateConfig{}, nil, 42, seedCard("CARD-001", "secret", 5000, false))
	r := newRouter(api)

	body := `{"no":"CARD-001","password":"secret"}`
	w1, env1 := do(t, r, body, nil)
	if w1.Code != http.StatusOK {
		t.Fatalf("first status = %d, want 200 (body %s)", w1.Code, w1.Body.String())
	}
	if env1.Status != "ok" {
		t.Fatalf("first status = %q, want ok", env1.Status)
	}

	// Second redeem of the same card → 422 card_already_used, no second credit.
	w2, env2 := do(t, r, body, nil)
	if w2.Code != http.StatusUnprocessableEntity {
		t.Fatalf("second status = %d, want 422 (body %s)", w2.Code, w2.Body.String())
	}
	if env2.Status != "error" || env2.Error != "card_already_used" {
		t.Fatalf("envelope = %#v, want error/card_already_used", env2)
	}
	if len(ledger.snapshot()) != 1 {
		t.Fatalf("credits = %d after duplicate submit, want 1", len(ledger.snapshot()))
	}
	row, _ := store.FindByNo(context.Background(), "CARD-001")
	if row == nil || row.UseStatus != 1 {
		t.Fatalf("card state = %+v, want still consumed once", row)
	}
}

func testRedeemWrongPassword(t *testing.T) {
	api, store, ledger := seeded(cardsvc.RateConfig{}, nil, 42, seedCard("CARD-W", "right", 100, false))
	r := newRouter(api)

	w, env := do(t, r, `{"no":"CARD-W","password":"wrong"}`, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "card_invalid" {
		t.Fatalf("envelope = %#v, want error/card_invalid", env)
	}
	// Anti-probe: the card is not consumed and nothing is credited.
	row, _ := store.FindByNo(context.Background(), "CARD-W")
	if row == nil || row.UseStatus != 0 {
		t.Fatalf("card state = %+v, want unused", row)
	}
	if len(ledger.snapshot()) != 0 {
		t.Fatalf("credits = %d after wrong password, want 0", len(ledger.snapshot()))
	}
}

func testRedeemUnknownCard(t *testing.T) {
	api, _, ledger := seeded(cardsvc.RateConfig{}, nil, 42, seedCard("CARD-N", "pw", 100, false))
	r := newRouter(api)

	// Unknown card number shares the card_invalid code with wrong-password
	// (v11 anti-probe: an attacker cannot distinguish an unknown number from
	// a wrong password by the error code).
	w, env := do(t, r, `{"no":"NOPE","password":"pw"}`, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "card_invalid" {
		t.Fatalf("envelope = %#v, want error/card_invalid", env)
	}
	if len(ledger.snapshot()) != 0 {
		t.Fatalf("credits = %d after unknown card, want 0", len(ledger.snapshot()))
	}
}

func testRedeemRejectsExtraKey(t *testing.T) {
	api, _, ledger := seeded(cardsvc.RateConfig{}, nil, 42, seedCard("CARD-001", "secret", 5000, false))
	r := newRouter(api)

	w, env := do(t, r, `{"no":"CARD-001","password":"secret","extra":1}`, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "validation_failed" {
		t.Fatalf("envelope = %#v, want error/validation_failed", env)
	}
	if len(ledger.snapshot()) != 0 {
		t.Fatalf("credits = %d after extra key, want 0", len(ledger.snapshot()))
	}
}

func testRedeemMissingFields(t *testing.T) {
	api, _, ledger := seeded(cardsvc.RateConfig{}, nil, 42, seedCard("CARD-001", "secret", 5000, false))
	r := newRouter(api)

	for _, body := range []string{
		`{}`,                                // both missing
		`{"no":"CARD-001"}`,                 // password missing
		`{"password":"secret"}`,             // no missing
		`{"no":"","password":"secret"}`,     // no empty
		`{"no":"CARD-001","password":""}`,   // password empty
		`{"no":null,"password":"secret"}`,   // no null
		`{"no":"CARD-001","password":null}`, // password null
	} {
		w, env := do(t, r, body, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %s status = %d, want 422 (body %s)", body, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("body %s envelope = %#v, want error/validation_failed", body, env)
		}
	}
	if len(ledger.snapshot()) != 0 {
		t.Fatalf("credits = %d after missing fields, want 0", len(ledger.snapshot()))
	}
}

func testRedeemRejectsWrongType(t *testing.T) {
	api, _, ledger := seeded(cardsvc.RateConfig{}, nil, 42, seedCard("CARD-001", "secret", 5000, false))
	r := newRouter(api)

	for _, body := range []string{
		`{"no":123,"password":"secret"}`,          // no as number
		`{"no":"CARD-001","password":42}`,         // password as number
		`{"no":true,"password":"secret"}`,         // no as bool
		`{"no":["CARD-001"],"password":"secret"}`, // no as array
	} {
		w, env := do(t, r, body, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %s status = %d, want 422 (body %s)", body, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("body %s envelope = %#v, want error/validation_failed", body, env)
		}
	}
	if len(ledger.snapshot()) != 0 {
		t.Fatalf("credits = %d after wrong type, want 0", len(ledger.snapshot()))
	}
}

func testRedeemRejectsOverLength(t *testing.T) {
	api, _, ledger := seeded(cardsvc.RateConfig{}, nil, 42, seedCard("CARD-001", "secret", 5000, false))
	r := newRouter(api)

	longNo := strings.Repeat("n", maxNoLen+1)
	longPwd := strings.Repeat("p", maxPasswordLen+1)

	// Exactly at the bound is accepted by validation (the lookup then fails
	// with card_invalid since no such card exists — proving the shape passed).
	no32 := strings.Repeat("n", maxNoLen)
	w0, env0 := do(t, r, `{"no":"`+no32+`","password":"secret"}`, nil)
	if w0.Code != http.StatusUnprocessableEntity || env0.Error != "card_invalid" {
		t.Fatalf("32-char no status = %d error = %q, want 422/card_invalid (shape accepted, card unknown)", w0.Code, env0.Error)
	}

	pwd64 := strings.Repeat("p", maxPasswordLen)
	w1, env1 := do(t, r, `{"no":"CARD-001","password":"`+pwd64+`"}`, nil)
	if w1.Code != http.StatusUnprocessableEntity || env1.Error != "card_invalid" {
		t.Fatalf("64-char password status = %d error = %q, want 422/card_invalid (shape accepted, password wrong)", w1.Code, env1.Error)
	}

	// Over the bound → 422 validation_failed, zero writes.
	for _, body := range []string{
		`{"no":"` + longNo + `","password":"secret"}`,
		`{"no":"CARD-001","password":"` + longPwd + `"}`,
	} {
		w, env := do(t, r, body, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %s status = %d, want 422 (body %s)", body, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("body %s envelope = %#v, want error/validation_failed", body, env)
		}
	}
	if len(ledger.snapshot()) != 0 {
		t.Fatalf("credits = %d after over-length, want 0", len(ledger.snapshot()))
	}
}

func testRedeemRateLimit(t *testing.T) {
	// max=1, window=60: the same user's second redeem is rejected before any
	// card lookup, with no side effect (CARD-2 stays unused).
	api, store, ledger := seeded(
		cardsvc.RateConfig{Max: 1, Window: 60},
		newCountingLimiter(),
		42,
		seedCard("CARD-1", "pw", 100, false),
		seedCard("CARD-2", "pw", 100, false),
	)
	r := newRouter(api)

	w1, env1 := do(t, r, `{"no":"CARD-1","password":"pw"}`, nil)
	if w1.Code != http.StatusOK {
		t.Fatalf("first status = %d, want 200 (body %s)", w1.Code, w1.Body.String())
	}
	if env1.Status != "ok" {
		t.Fatalf("first status = %q, want ok", env1.Status)
	}

	w2, env2 := do(t, r, `{"no":"CARD-2","password":"pw"}`, nil)
	if w2.Code != http.StatusTooManyRequests {
		t.Fatalf("second status = %d, want 429 (body %s)", w2.Code, w2.Body.String())
	}
	if env2.Status != "error" || env2.Error != "too_many_requests" {
		t.Fatalf("envelope = %#v, want error/too_many_requests", env2)
	}
	// Rate limit short-circuits before the card lookup: CARD-2 is not consumed.
	row, _ := store.FindByNo(context.Background(), "CARD-2")
	if row == nil || row.UseStatus != 0 {
		t.Fatalf("CARD-2 state = %+v, want unused (rate limit short-circuits)", row)
	}
	if len(ledger.snapshot()) != 1 {
		t.Fatalf("credits = %d after rate limit, want 1 (only the first redeem)", len(ledger.snapshot()))
	}
}

func testRedeemUnauthenticated(t *testing.T) {
	// nil resolver → default deny → 401 unauthenticated, no service call, no
	// side effect.
	store := cardsvc.NewMemoryStore(seedCard("CARD-001", "secret", 5000, false))
	ledger := &fakeLedger{}
	svc := cardsvc.New(store, ledger, nil, nil)
	api := NewRedeemApi(svc, nil)
	r := newRouter(api)

	w, env := do(t, r, `{"no":"CARD-001","password":"secret"}`, nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "unauthenticated" {
		t.Fatalf("envelope = %#v, want error/unauthenticated", env)
	}
	if len(ledger.snapshot()) != 0 {
		t.Fatalf("credits = %d after unauthenticated, want 0", len(ledger.snapshot()))
	}
	row, _ := store.FindByNo(context.Background(), "CARD-001")
	if row == nil || row.UseStatus != 0 {
		t.Fatalf("card state = %+v, want unused after unauthenticated", row)
	}
}

func testRedeemServiceErrorInternal(t *testing.T) {
	spy := &spyService{err: errors.New("boom: secret detail")}
	api := NewRedeemApi(spy, stubResolver{userID: 42, ok: true})
	r := newRouter(api)

	w, env := do(t, r, `{"no":"CARD-001","password":"secret"}`, nil)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "internal_error" {
		t.Fatalf("envelope = %#v, want error/internal_error", env)
	}
	if spy.calls != 1 {
		t.Fatalf("service called %d times, want 1", spy.calls)
	}
	if strings.Contains(w.Body.String(), "boom") || strings.Contains(w.Body.String(), "secret detail") {
		t.Fatalf("internal detail leaked into response: %s", w.Body.String())
	}
}

func testRedeemTraceID(t *testing.T) {
	api, _, _ := seeded(cardsvc.RateConfig{}, nil, 42, seedCard("CARD-1", "pw", 1, false), seedCard("CARD-2", "pw", 1, false))
	r := newRouter(api)

	valid := strings.Repeat("a", 32)
	w, env := do(t, r, `{"no":"CARD-1","password":"pw"}`, map[string]string{"X-Trace-Id": valid})
	if env.TraceID != valid {
		t.Fatalf("trace_id = %q, want reused %q", env.TraceID, valid)
	}
	if w.Header().Get("X-Trace-Id") != valid {
		t.Fatalf("X-Trace-Id = %q, want %q", w.Header().Get("X-Trace-Id"), valid)
	}

	// Invalid (uppercase) request trace id is replaced with a fresh lowercase one.
	w2, env2 := do(t, r, `{"no":"CARD-2","password":"pw"}`, map[string]string{"X-Trace-Id": strings.Repeat("A", 32)})
	if env2.TraceID == strings.Repeat("A", 32) {
		t.Fatalf("uppercase trace id must not be reused: %q", env2.TraceID)
	}
	if !hexTraceID.MatchString(env2.TraceID) {
		t.Fatalf("generated trace_id = %q, want 32 lowercase hex", env2.TraceID)
	}
	if w2.Header().Get("X-Trace-Id") != env2.TraceID {
		t.Fatalf("X-Trace-Id = %q, want %q", w2.Header().Get("X-Trace-Id"), env2.TraceID)
	}
}

// TestRedeemCallsOnlyRedeem proves the adapter's only reachable service
// surface is the transactional Redeem method (the Service interface exposes
// nothing else, so the adapter can never reach the batch-create or admin
// surfaces).
func TestRedeemCallsOnlyRedeem(t *testing.T) {
	spy := &spyService{result: cardsvc.RedeemResult{No: "CARD-001", Points: 5000}}
	api := NewRedeemApi(spy, stubResolver{userID: 42, ok: true})
	r := newRouter(api)

	w, env := do(t, r, `{"no":"CARD-001","password":"secret"}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "ok" {
		t.Fatalf("status = %q, want ok", env.Status)
	}
	if spy.calls != 1 {
		t.Fatalf("Redeem called %d times, want exactly 1", spy.calls)
	}
}
