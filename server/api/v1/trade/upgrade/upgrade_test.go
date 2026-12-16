package upgrade

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	ledger "github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	upgradesvc "github.com/flipped-aurora/gin-vue-admin/server/service/trade/upgrade"
	"github.com/gin-gonic/gin"
)

// fixedNow is the deterministic clock for every handler test. The upgrade
// transaction prices the activity window and extends vip_end_at relative to
// this instant, so all expected vip_end_at strings are derived from it.
var fixedNow = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

// hexTraceID matches a valid trace id: exactly 32 lowercase hex chars.
var hexTraceID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// testGroup is a purchasable, non-free group: month costs 2000 points, day 100.
func testGroup() upgradesvc.Group {
	return upgradesvc.Group{
		ID: 3, Name: "VIP", Status: upgradesvc.StatusEnabled, PointsFree: upgradesvc.PointsFreeNo,
		PointsDay: 100, PointsWeek: 600, PointsMonth: 2000, PointsYear: 20000,
		ActivityPoints:  map[string]int64{},
		ActivityStartAt: map[string]string{},
		ActivityEndAt:   map[string]string{},
	}
}

// stubLoader is a GroupLoader double returning a fixed purchasable group.
type stubLoader struct{ group *upgradesvc.Group }

func (l *stubLoader) FindPurchasable(_ context.Context, groupID int) (*upgradesvc.Group, error) {
	if l.group == nil || l.group.ID != groupID {
		return nil, nil
	}
	g := *l.group
	return &g, nil
}

// ledgerAdapter adapts the real 18-domain ledger.Service to this package's
// Ledger contract, so the HTTP tests exercise real idempotency and
// insufficient-balance semantics rather than a fake.
type ledgerAdapter struct{ svc *ledger.Service }

func (l ledgerAdapter) Record(ctx context.Context, uid int64, bizType, idempotencyKey string, delta int64, bizID, remark string) (upgradesvc.LedgerRecord, error) {
	e, err := l.svc.Record(ctx, uid, bizType, idempotencyKey, delta, bizID, remark)
	if err != nil {
		return upgradesvc.LedgerRecord{}, err
	}
	return upgradesvc.LedgerRecord{ID: e.ID, Replayed: e.IdempotentReplay}, nil
}

// stubResolver is a UserResolver double returning a fixed member identity.
type stubResolver struct {
	userID int64
	ok     bool
}

func (r stubResolver) ResolveUser(*gin.Context) (int64, bool) { return r.userID, r.ok }

// spyService records Upgrade invocations for the adapter wiring assertions.
type spyService struct {
	result upgradesvc.UpgradeResult
	err    error
	calls  int
}

func (s *spyService) Upgrade(context.Context, int64, int, string, string, time.Time) (upgradesvc.UpgradeResult, error) {
	s.calls++
	return s.result, s.err
}

// seededGroup builds a handler over a real upgrade.Service (MemoryStore + real
// ledger memory store + stub GroupLoader) with one member pre-seeded.
func seededGroup(t *testing.T, group upgradesvc.Group, uid int64, points int64, vipEndAt *time.Time) (*UpgradeApi, *ledger.MemoryStore, *upgradesvc.MemoryStore) {
	t.Helper()
	lst := ledger.NewMemoryStore()
	lst.SeedUser(uid, points, 0)
	store := upgradesvc.NewMemoryStore()
	store.SeedUser(uid, vipEndAt)

	svc := upgradesvc.NewUpgrade(&stubLoader{group: &group}, store, ledgerAdapter{svc: ledger.New(lst, nil, nil)}, nil)
	api := NewUpgradeApi(svc, stubResolver{userID: uid, ok: true})
	api.now = func() time.Time { return fixedNow }
	return api, lst, store
}

// seeded builds a handler for the standard purchasable testGroup.
func seeded(t *testing.T, uid int64, points int64, vipEndAt *time.Time) (*UpgradeApi, *ledger.MemoryStore, *upgradesvc.MemoryStore) {
	t.Helper()
	return seededGroup(t, testGroup(), uid, points, vipEndAt)
}

func newRouter(api *UpgradeApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitUpgradeRouter(r.Group("/api"), api)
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

// upgradeData is the success data payload {group_id,duration,points,vip_end_at}.
type upgradeData struct {
	GroupID  int    `json:"group_id"`
	Duration string `json:"duration"`
	Points   int64  `json:"points"`
	VipEndAt string `json:"vip_end_at"`
}

// do drives the real handler through a gin engine with a JSON POST body.
func do(t *testing.T, r *gin.Engine, body string, header map[string]string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, UpgradePath, strings.NewReader(body))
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
// member-group upgrade endpoint (POST /api/trade/groups/upgrade). It runs the
// acceptance V37061 from reference/raw/trace.tsv.
func TestD09(t *testing.T) {
	t.Run("V37061", testD09V37061GroupUpgrade)
}

func testD09V37061GroupUpgrade(t *testing.T) {
	t.Run("success_charges_and_grants", testUpgradeSuccess)
	t.Run("idempotency_key_required", testUpgradeIdempotencyKeyRequired)
	t.Run("idempotency_key_max_length", testUpgradeIdempotencyKeyMaxLength)
	t.Run("rejects_extra_key", testUpgradeRejectsExtraKey)
	t.Run("rejects_wrong_type", testUpgradeRejectsWrongType)
	t.Run("rejects_coupon_below_one", testUpgradeRejectsCouponBelowOne)
	t.Run("invalid_group_or_duration", testUpgradeInvalidGroupOrDuration)
	t.Run("insufficient_balance_no_write", testUpgradeInsufficientBalance)
	t.Run("replay_does_not_recharge", testUpgradeReplayNoRecharge)
	t.Run("coupon_id_accepted_not_consumed", testUpgradeCouponAccepted)
	t.Run("unauthenticated_401", testUpgradeUnauthenticated)
	t.Run("user_not_found_404", testUpgradeUserNotFound)
	t.Run("service_error_maps_internal_error", testUpgradeServiceErrorInternal)
	t.Run("trace_id_reuse_and_generate", testUpgradeTraceID)
}

func testUpgradeSuccess(t *testing.T) {
	api, lst, store := seeded(t, 42, 4000, nil)
	r := newRouter(api)

	w, env := do(t, r, `{"group_id":3,"duration":"month","idempotency_key":"client-key-1"}`, nil)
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

	var data upgradeData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	wantEnd := "2027-01-14 12:00:00" // fixedNow + 30 days (month)
	if data.GroupID != 3 || data.Duration != "month" || data.Points != 2000 {
		t.Fatalf("data = %+v, want group_id=3 duration=month points=2000", data)
	}
	if data.VipEndAt != wantEnd {
		t.Fatalf("vip_end_at = %q, want %q", data.VipEndAt, wantEnd)
	}

	// Side effects: one -2000 group_upgrade ledger row, balance 2000, vip_end_at
	// extended once (顺延 from now since the member had no prior expiry).
	if p, _, _ := lst.Account(42); p != 2000 {
		t.Fatalf("balance = %d, want 2000", p)
	}
	rows := lst.Rows()
	if len(rows) != 1 || rows[0].Delta != -2000 || rows[0].BizType != upgradesvc.BizTypeGroupUpgrade || rows[0].BizID != "3" {
		t.Fatalf("ledger rows = %+v, want one -2000 group_upgrade bizID=3 row", rows)
	}
	if v, ok := store.VipEndAt(42); !ok || v == nil || v.Format(upgradesvc.DateTimeLayout) != wantEnd {
		t.Fatalf("stored vip_end_at = %v (ok=%v), want %s", v, ok, wantEnd)
	}
	if got := store.GroupIDs(42); len(got) != 1 || got[0] != 3 {
		t.Fatalf("group map = %v, want [3]", got)
	}
}

func testUpgradeIdempotencyKeyRequired(t *testing.T) {
	api, lst, store := seeded(t, 42, 4000, nil)
	r := newRouter(api)

	w, env := do(t, r, `{"group_id":3,"duration":"month"}`, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "validation_failed" {
		t.Fatalf("envelope = %#v, want error/validation_failed", env)
	}
	if lst.RowCount() != 0 {
		t.Fatalf("ledger rows = %d after missing key, want 0", lst.RowCount())
	}
	if got := store.GroupIDs(42); len(got) != 0 {
		t.Fatalf("group map = %v after missing key, want empty", got)
	}
}

// testUpgradeIdempotencyKeyMaxLength locks the v11 max:120 rule: a 121-byte
// key is 422 validation_failed with no deduction and no grant. This is the
// contract gap found by the r17-390 review (a 121-char key previously charged
// and returned 200).
func testUpgradeIdempotencyKeyMaxLength(t *testing.T) {
	api, lst, store := seeded(t, 42, 4000, nil)
	r := newRouter(api)

	// Exactly 120 bytes is accepted (length == max, not > max).
	key120 := strings.Repeat("k", 120)
	w, env := do(t, r, `{"group_id":3,"duration":"day","idempotency_key":"`+key120+`"}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("120-byte key status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "ok" {
		t.Fatalf("120-byte key status = %q, want ok", env.Status)
	}

	// 121 bytes exceeds the cap → 422 validation_failed, zero writes.
	key121 := strings.Repeat("k", 121)
	w2, env2 := do(t, r, `{"group_id":3,"duration":"day","idempotency_key":"`+key121+`"}`, nil)
	if w2.Code != http.StatusUnprocessableEntity {
		t.Fatalf("121-byte key status = %d, want 422 (body %s)", w2.Code, w2.Body.String())
	}
	if env2.Status != "error" || env2.Error != "validation_failed" {
		t.Fatalf("121-byte key envelope = %#v, want error/validation_failed", env2)
	}
	// Only the successful 120-byte upgrade committed; the over-long key wrote
	// nothing.
	if lst.RowCount() != 1 {
		t.Fatalf("ledger rows = %d, want 1 (only the 120-byte success)", lst.RowCount())
	}
	if got := store.GroupIDs(42); len(got) != 1 || got[0] != 3 {
		t.Fatalf("group map = %v, want [3] (no second grant)", got)
	}
}

func testUpgradeRejectsExtraKey(t *testing.T) {
	api, lst, _ := seeded(t, 42, 4000, nil)
	r := newRouter(api)

	w, env := do(t, r, `{"group_id":3,"duration":"month","idempotency_key":"k","extra":1}`, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "validation_failed" {
		t.Fatalf("envelope = %#v, want error/validation_failed", env)
	}
	if lst.RowCount() != 0 {
		t.Fatalf("ledger rows = %d after extra key, want 0", lst.RowCount())
	}
}

func testUpgradeRejectsWrongType(t *testing.T) {
	api, lst, _ := seeded(t, 42, 4000, nil)
	r := newRouter(api)

	// group_id as a string is a JSON type error → validation_failed.
	w, env := do(t, r, `{"group_id":"3","duration":"month","idempotency_key":"k"}`, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "validation_failed" {
		t.Fatalf("envelope = %#v, want error/validation_failed", env)
	}
	if lst.RowCount() != 0 {
		t.Fatalf("ledger rows = %d after wrong type, want 0", lst.RowCount())
	}
}

// testUpgradeRejectsCouponBelowOne locks the v11 coupon_id egt:1 rule: a
// present coupon_id below 1 is 422 validation_failed (the r17-390 review found
// coupon_id=0 previously charged at full price and returned 200).
func testUpgradeRejectsCouponBelowOne(t *testing.T) {
	api, lst, _ := seeded(t, 42, 4000, nil)
	r := newRouter(api)

	for _, body := range []string{
		`{"group_id":3,"duration":"month","idempotency_key":"k","coupon_id":0}`,
		`{"group_id":3,"duration":"month","idempotency_key":"k","coupon_id":-1}`,
	} {
		w, env := do(t, r, body, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("coupon_id below 1 status = %d, want 422 (body %s)", w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("coupon_id below 1 envelope = %#v, want error/validation_failed", env)
		}
	}
	if lst.RowCount() != 0 {
		t.Fatalf("ledger rows = %d after invalid coupon_id, want 0", lst.RowCount())
	}
}

func testUpgradeInvalidGroupOrDuration(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"unknown_duration", `{"group_id":3,"duration":"foo","idempotency_key":"k"}`},
		{"group_below_paid_min", `{"group_id":2,"duration":"month","idempotency_key":"k"}`},
		{"free_group_price_below_one", `{"group_id":3,"duration":"month","idempotency_key":"k"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var api *UpgradeApi
			var lst *ledger.MemoryStore
			var store *upgradesvc.MemoryStore
			if c.name == "free_group_price_below_one" {
				g := testGroup()
				g.PointsFree = upgradesvc.PointsFreeYes // resolves price 0 → group_upgrade_invalid
				api, lst, store = seededGroup(t, g, 42, 4000, nil)
			} else {
				api, lst, store = seeded(t, 42, 4000, nil)
			}
			r := newRouter(api)

			w, env := do(t, r, c.body, nil)
			if w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
			}
			if env.Status != "error" || env.Error != "group_upgrade_invalid" {
				t.Fatalf("envelope = %#v, want error/group_upgrade_invalid", env)
			}
			if lst.RowCount() != 0 {
				t.Fatalf("ledger rows = %d after invalid quote, want 0", lst.RowCount())
			}
			if got := store.GroupIDs(42); len(got) != 0 {
				t.Fatalf("group map = %v after invalid quote, want empty", got)
			}
		})
	}
}

func testUpgradeInsufficientBalance(t *testing.T) {
	future := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	api, lst, store := seeded(t, 42, 100, &future) // month costs 2000
	r := newRouter(api)

	w, env := do(t, r, `{"group_id":3,"duration":"month","idempotency_key":"k"}`, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "points_insufficient_balance" {
		t.Fatalf("envelope = %#v, want error/points_insufficient_balance", env)
	}
	// No write: balance intact, no ledger row, vip_end_at unchanged, no map row.
	if p, _, _ := lst.Account(42); p != 100 {
		t.Fatalf("balance = %d, want 100", p)
	}
	if lst.RowCount() != 0 {
		t.Fatalf("ledger rows = %d after insufficient balance, want 0", lst.RowCount())
	}
	if v, ok := store.VipEndAt(42); !ok || v == nil || !v.Equal(future) {
		t.Fatalf("vip_end_at changed: ok=%v v=%v", ok, v)
	}
	if got := store.GroupIDs(42); len(got) != 0 {
		t.Fatalf("group map = %v after insufficient balance, want empty", got)
	}
}

func testUpgradeReplayNoRecharge(t *testing.T) {
	future := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	api, lst, store := seeded(t, 42, 4000, &future)
	r := newRouter(api)

	body := `{"group_id":3,"duration":"month","idempotency_key":"replay-key"}`
	w1, env1 := do(t, r, body, nil)
	if w1.Code != http.StatusOK {
		t.Fatalf("first status = %d, want 200 (body %s)", w1.Code, w1.Body.String())
	}
	wantEnd := "2027-01-19 00:00:00" // 2026-12-20 + 30 days (顺延)
	var d1 upgradeData
	if err := json.Unmarshal(env1.Data, &d1); err != nil {
		t.Fatalf("decode first data: %v", err)
	}
	if d1.VipEndAt != wantEnd {
		t.Fatalf("first vip_end_at = %q, want %q", d1.VipEndAt, wantEnd)
	}

	// Replay the same key: success, no second deduction, no second extension.
	w2, env2 := do(t, r, body, nil)
	if w2.Code != http.StatusOK {
		t.Fatalf("replay status = %d, want 200 (body %s)", w2.Code, w2.Body.String())
	}
	var d2 upgradeData
	if err := json.Unmarshal(env2.Data, &d2); err != nil {
		t.Fatalf("decode replay data: %v", err)
	}
	if d2.VipEndAt != wantEnd {
		t.Fatalf("replay vip_end_at = %q, want unchanged %q", d2.VipEndAt, wantEnd)
	}
	if d2.Points != 2000 {
		t.Fatalf("replay points = %d, want 2000 (echoed price)", d2.Points)
	}
	if lst.RowCount() != 1 {
		t.Fatalf("ledger rows = %d after replay, want 1", lst.RowCount())
	}
	if p, _, _ := lst.Account(42); p != 2000 {
		t.Fatalf("balance = %d after replay, want 2000", p)
	}
	if v, _ := store.VipEndAt(42); v == nil || v.Format(upgradesvc.DateTimeLayout) != wantEnd {
		t.Fatalf("stored vip_end_at = %v, want %s", v, wantEnd)
	}
}

// testUpgradeCouponAccepted proves coupon_id is white-listed (v11
// Trade::upgradeGroup allows the key) but not consumed: the scene=vip coupon
// path is out of scope for this slice, so a coupon_id does not change the
// charged points (full price, no discount) and the upgrade still succeeds.
func testUpgradeCouponAccepted(t *testing.T) {
	api, lst, _ := seeded(t, 42, 4000, nil)
	r := newRouter(api)

	w, env := do(t, r, `{"group_id":3,"duration":"month","idempotency_key":"k","coupon_id":5}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var data upgradeData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if data.Points != 2000 {
		t.Fatalf("points = %d, want 2000 (coupon not consumed, full price)", data.Points)
	}
	if p, _, _ := lst.Account(42); p != 2000 {
		t.Fatalf("balance = %d, want 2000 (full price charged)", p)
	}
}

func testUpgradeUnauthenticated(t *testing.T) {
	// nil resolver → default deny → 401 unauthenticated.
	lst := ledger.NewMemoryStore()
	g := testGroup()
	svc := upgradesvc.NewUpgrade(&stubLoader{group: &g}, upgradesvc.NewMemoryStore(), ledgerAdapter{svc: ledger.New(lst, nil, nil)}, nil)
	api := NewUpgradeApi(svc, nil)
	r := newRouter(api)

	w, env := do(t, r, `{"group_id":3,"duration":"month","idempotency_key":"k"}`, nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "unauthenticated" {
		t.Fatalf("envelope = %#v, want error/unauthenticated", env)
	}
	if lst.RowCount() != 0 {
		t.Fatalf("ledger rows = %d after unauthenticated, want 0", lst.RowCount())
	}
}

func testUpgradeUserNotFound(t *testing.T) {
	// The group loader resolves the group, but the ledger has no account →
	// not_found 404 (the 18-domain ledger's ErrNotFound for a missing user).
	lst := ledger.NewMemoryStore()
	g := testGroup()
	store := upgradesvc.NewMemoryStore()
	svc := upgradesvc.NewUpgrade(&stubLoader{group: &g}, store, ledgerAdapter{svc: ledger.New(lst, nil, nil)}, nil)
	api := NewUpgradeApi(svc, stubResolver{userID: 99, ok: true})
	api.now = func() time.Time { return fixedNow }
	r := newRouter(api)

	w, env := do(t, r, `{"group_id":3,"duration":"month","idempotency_key":"k"}`, nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "not_found" {
		t.Fatalf("envelope = %#v, want error/not_found", env)
	}
}

func testUpgradeServiceErrorInternal(t *testing.T) {
	spy := &spyService{err: errors.New("boom: secret detail")}
	api := NewUpgradeApi(spy, stubResolver{userID: 42, ok: true})
	r := newRouter(api)

	w, env := do(t, r, `{"group_id":3,"duration":"month","idempotency_key":"k"}`, nil)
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

func testUpgradeTraceID(t *testing.T) {
	api, _, _ := seeded(t, 42, 4000, nil)
	r := newRouter(api)

	valid := strings.Repeat("a", 32)
	w, env := do(t, r, `{"group_id":3,"duration":"day","idempotency_key":"k1"}`, map[string]string{"X-Trace-Id": valid})
	if env.TraceID != valid {
		t.Fatalf("trace_id = %q, want reused %q", env.TraceID, valid)
	}
	if w.Header().Get("X-Trace-Id") != valid {
		t.Fatalf("X-Trace-Id = %q, want %q", w.Header().Get("X-Trace-Id"), valid)
	}

	// Invalid (uppercase) request trace id is replaced with a fresh lowercase one.
	w2, env2 := do(t, r, `{"group_id":3,"duration":"day","idempotency_key":"k2"}`, map[string]string{"X-Trace-Id": strings.Repeat("A", 32)})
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

// TestUpgradeCallsOnlyUpgrade proves the adapter's only reachable service
// surface is the transactional Upgrade method (the Service interface exposes
// nothing else, so the adapter can never reach quotation internals).
func TestUpgradeCallsOnlyUpgrade(t *testing.T) {
	spy := &spyService{result: upgradesvc.UpgradeResult{GroupID: 3, Duration: "day", Points: 100}}
	api := NewUpgradeApi(spy, stubResolver{userID: 42, ok: true})
	r := newRouter(api)

	w, env := do(t, r, `{"group_id":3,"duration":"day","idempotency_key":"k"}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "ok" {
		t.Fatalf("status = %q, want ok", env.Status)
	}
	if spy.calls != 1 {
		t.Fatalf("Upgrade called %d times, want exactly 1", spy.calls)
	}
}
