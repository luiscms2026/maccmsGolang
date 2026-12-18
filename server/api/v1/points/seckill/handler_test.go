package seckill

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	svcledger "github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	svcseckill "github.com/flipped-aurora/gin-vue-admin/server/service/points/seckill"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/seckilladmin"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/upgrade"
	"github.com/gin-gonic/gin"
)

// fixedNow is the deterministic clock for the order-code and purchase tests.
var fixedNow = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

// hexTraceID matches a valid trace id: exactly 32 lowercase hex chars.
var hexTraceID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// skOrderCode matches a v11 seckill order code: "SK" + 14-digit YmdHis + 6-digit
// random suffix (22 chars total).
var skOrderCode = regexp.MustCompile(`^SK[0-9]{20}$`)

// ts parses a "2006-01-02 15:04:05" string into a *time.Time.
func ts(s string) *time.Time {
	t, err := time.Parse("2006-01-02 15:04:05", s)
	if err != nil {
		panic(err)
	}
	return &t
}

// stubResolver is a UserResolver double returning a fixed member identity.
type stubResolver struct {
	userID int64
	ok     bool
}

func (r stubResolver) ResolveUser(*gin.Context) (int64, bool) { return r.userID, r.ok }

// headerResolver reads the member identity from a request header, so a single
// adapter instance can serve several synthetic users in the stock-exhaustion
// and concurrency tests. A missing/non-numeric/non-positive value denies.
type headerResolver struct{ header string }

func (r headerResolver) ResolveUser(c *gin.Context) (int64, bool) {
	raw := c.GetHeader(r.header)
	if raw == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// memAdminStore is a synthetic in-memory seckilladmin.Store. It is only used by
// the list tests through seckilladmin.Service.ListActive, so List/CountPurchases
// are the exercised methods; the CRUD methods exist solely to satisfy the Store
// interface (they are not reached by the list endpoint).
type memAdminStore struct {
	mu        sync.Mutex
	seckills  map[int64]*seckilladmin.AdminSeckill
	purchases map[[2]int64]int // (seckill_id, user_id) -> count
}

func newMemAdminStore(seed ...*seckilladmin.AdminSeckill) *memAdminStore {
	m := &memAdminStore{
		seckills:  make(map[int64]*seckilladmin.AdminSeckill),
		purchases: make(map[[2]int64]int),
	}
	for _, sk := range seed {
		cp := *sk
		if sk.StartAt != nil {
			t := *sk.StartAt
			cp.StartAt = &t
		}
		if sk.EndAt != nil {
			t := *sk.EndAt
			cp.EndAt = &t
		}
		m.seckills[sk.ID] = &cp
	}
	return m
}

func (m *memAdminStore) addPurchase(seckillID, userID int64, n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.purchases[[2]int64{seckillID, userID}] += n
}

func (m *memAdminStore) List(_ context.Context) ([]seckilladmin.AdminSeckill, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]seckilladmin.AdminSeckill, 0, len(m.seckills))
	for _, sk := range m.seckills {
		out = append(out, *sk)
	}
	return out, nil
}

func (m *memAdminStore) Find(_ context.Context, id int64) (*seckilladmin.AdminSeckill, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sk, ok := m.seckills[id]
	if !ok {
		return nil, false, nil
	}
	cp := *sk
	return &cp, true, nil
}

func (m *memAdminStore) CountPurchases(_ context.Context, seckillID, userID int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.purchases[[2]int64{seckillID, userID}], nil
}

// The CRUD methods below are never reached by ListActive (the list endpoint's
// only store dependency); they exist to satisfy seckilladmin.Store.

func (m *memAdminStore) Create(_ context.Context, sk seckilladmin.AdminSeckill) (*seckilladmin.AdminSeckill, error) {
	return &sk, nil
}

func (m *memAdminStore) Save(_ context.Context, _ int64, sk seckilladmin.AdminSeckill) (*seckilladmin.AdminSeckill, error) {
	return &sk, nil
}

func (m *memAdminStore) Delete(_ context.Context, _ int64) error { return nil }

func (m *memAdminStore) DeleteMany(_ context.Context, ids []int64) (int, error) {
	return len(ids), nil
}

func (m *memAdminStore) SetStatus(_ context.Context, ids []int64, _ int) (int, error) {
	return len(ids), nil
}

// seededList builds a list-backed Api over a real seckilladmin.Service with the
// given activities pre-seeded and the resolved identity userID.
func seededList(userID int64, seeds ...*seckilladmin.AdminSeckill) (*Api, *memAdminStore) {
	store := newMemAdminStore(seeds...)
	svc := seckilladmin.NewService(store)
	return NewApi(svc, svcseckill.New(svcseckill.NewMemoryStore()), stubResolver{userID: userID, ok: true}), store
}

// seededPurchase builds a purchase-backed Api over a real seckill.Service
// (reservation-only) with the given seckill activities pre-seeded, the resolved
// identity userID and a deterministic order code.
func seededPurchase(userID int64, seeds ...*svcseckill.Seckill) (*Api, *svcseckill.MemoryStore) {
	store := svcseckill.NewMemoryStore(seeds...)
	svc := svcseckill.New(store)
	api := NewApi(seckilladminStub{}, svc, stubResolver{userID: userID, ok: true})
	api.code = func(now time.Time) string { return "SK" + now.Format("20060102150405") + "123456" }
	api.now = func() time.Time { return fixedNow }
	return api, store
}

// seckilladminStub is a zero-value Lister used only to satisfy NewApi's list
// slot in the purchase-only fixtures (the list endpoint is never hit).
type seckilladminStub struct{}

func (seckilladminStub) ListActive(context.Context, int64, int, int) (*seckilladmin.ActivePage, error) {
	return &seckilladmin.ActivePage{}, nil
}

// seededPurchaseMulti builds a purchase-backed Api whose resolver reads the
// identity from the X-User-Id header, sharing one store across synthetic users.
func seededPurchaseMulti(seeds ...*svcseckill.Seckill) (*Api, *svcseckill.MemoryStore) {
	store := svcseckill.NewMemoryStore(seeds...)
	svc := svcseckill.New(store)
	api := NewApi(seckilladminStub{}, svc, headerResolver{header: "X-User-Id"})
	api.code = func(now time.Time) string { return "SK" + now.Format("20060102150405") + "123456" }
	api.now = func() time.Time { return fixedNow }
	return api, store
}

func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitSeckillRouter(r.Group("/api"), api)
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

// paginatedData is the {items, pagination} success payload of the list endpoint.
type paginatedData struct {
	Items      json.RawMessage `json:"items"`
	Pagination pagination      `json:"pagination"`
}

type pagination struct {
	Page       int `json:"page"`
	PerPage    int `json:"per_page"`
	Total      int `json:"total"`
	TotalPages int `json:"total_pages"`
}

// seckillListItem is one GET /api/seckills item.
type seckillListItem struct {
	ID             int64   `json:"id"`
	Name           string  `json:"name"`
	TargetType     string  `json:"target_type"`
	TargetID       int64   `json:"target_id"`
	TargetLong     string  `json:"target_long"`
	OriginPoints   int64   `json:"origin_points"`
	PricePoints    int64   `json:"price_points"`
	Total          int64   `json:"total"`
	Sold           int64   `json:"sold"`
	PerUser        int     `json:"per_user"`
	StartAt        *string `json:"start_at"`
	EndAt          *string `json:"end_at"`
	Status         int     `json:"status"`
	CreatedAt      string  `json:"created_at"`
	PurchasedCount int     `json:"purchased_count"`
	LimitReached   bool    `json:"limit_reached"`
}

// purchaseData is the POST /api/seckills/{id}/purchase success payload.
type purchaseData struct {
	ID          int64   `json:"id"`
	SeckillID   int64   `json:"seckill_id"`
	OrderCode   string  `json:"order_code"`
	PricePoints int64   `json:"price_points"`
	VipEndAt    *string `json:"vip_end_at"`
}

func doRequest(t *testing.T, r *gin.Engine, method, path string, header map[string]string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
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

// TestD18 is the D18 domain entry owned by this package: the frontend seckill
// endpoints (GET /api/seckills, POST /api/seckills/{id}/purchase). It runs the
// acceptance V37468/V37509 from reference/raw/trace.tsv plus the task
// acceptance (only running activities / concurrent total=1 single winner /
// disabled-expired excluded / insufficient-balance rollback mapping / anonymous
// 401).
func TestD18(t *testing.T) {
	t.Run("V37468_list_active", func(t *testing.T) {
		t.Run("only_running_returned", testListOnlyRunning)
		t.Run("purchased_count_and_limit_reached", testListPurchasedCountAndLimit)
		t.Run("pagination_validation", testListPaginationValidation)
		t.Run("unauthenticated_401", testListUnauthenticated)
	})
	t.Run("V37509_purchase", func(t *testing.T) {
		t.Run("success_201", testPurchaseSuccess)
		t.Run("seckill_not_found_404", testPurchaseNotFound)
		t.Run("seckill_not_active_422", testPurchaseNotActive)
		t.Run("seckill_sold_out_422", testPurchaseSoldOut)
		t.Run("seckill_limit_exceeded_422", testPurchaseLimitExceeded)
		t.Run("concurrent_total1_single_winner", testPurchaseConcurrentOneWins)
		t.Run("insufficient_balance_422", testPurchaseInsufficientBalance)
		t.Run("group_upgrade_invalid_422", testPurchaseGroupUpgradeInvalid)
		t.Run("unauthenticated_401", testPurchaseUnauthenticated)
	})
}

// --- V37468 · GET /api/seckills ---

func testListOnlyRunning(t *testing.T) {
	now := time.Now()
	api, _ := seededList(42,
		&seckilladmin.AdminSeckill{ID: 1, Name: "running", Status: seckilladmin.StatusEnabled, Total: 10, PerUser: 1},
		&seckilladmin.AdminSeckill{ID: 2, Name: "windowed", Status: seckilladmin.StatusEnabled, Total: 10, PerUser: 1,
			StartAt: timePtr(now.Add(-time.Hour)), EndAt: timePtr(now.Add(time.Hour))},
		&seckilladmin.AdminSeckill{ID: 3, Name: "disabled", Status: seckilladmin.StatusDisabled, Total: 10, PerUser: 1},
		&seckilladmin.AdminSeckill{ID: 4, Name: "future", Status: seckilladmin.StatusEnabled, Total: 10, PerUser: 1,
			StartAt: timePtr(now.Add(time.Hour))},
		&seckilladmin.AdminSeckill{ID: 5, Name: "expired", Status: seckilladmin.StatusEnabled, Total: 10, PerUser: 1,
			EndAt: timePtr(now.Add(-time.Hour))},
	)
	r := newRouter(api)

	w, env := doRequest(t, r, http.MethodGet, ListPath, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "ok" {
		t.Fatalf("status = %q, want ok", env.Status)
	}
	if !hexTraceID.MatchString(env.TraceID) || w.Header().Get("X-Trace-Id") != env.TraceID {
		t.Fatalf("trace_id = %q / header %q, want valid id", env.TraceID, w.Header().Get("X-Trace-Id"))
	}

	var data paginatedData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if data.Pagination.Total != 2 {
		t.Fatalf("pagination total = %d, want 2 (running + windowed)", data.Pagination.Total)
	}
	var items []seckillListItem
	if err := json.Unmarshal(data.Items, &items); err != nil {
		t.Fatalf("decode items %q: %v", data.Items, err)
	}
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2 (disabled/future/expired filtered out)", len(items))
	}
	// id desc order: windowed(2) then running(1).
	if items[0].ID != 2 || items[1].ID != 1 {
		t.Fatalf("order = %d,%d, want 2,1 (id desc)", items[0].ID, items[1].ID)
	}
	for _, it := range items {
		if it.Status != seckilladmin.StatusEnabled {
			t.Fatalf("item %d status = %d, want enabled", it.ID, it.Status)
		}
	}
}

func testListPurchasedCountAndLimit(t *testing.T) {
	api, store := seededList(10,
		&seckilladmin.AdminSeckill{ID: 1, Name: "bought", TargetType: "vip_group", TargetID: 3, TargetLong: "month",
			OriginPoints: 300, PricePoints: 99, Total: 10, Sold: 1, PerUser: 1, Status: seckilladmin.StatusEnabled,
			CreatedAt: "2026-12-15 00:00:00"},
		&seckilladmin.AdminSeckill{ID: 2, Name: "open", Status: seckilladmin.StatusEnabled, Total: 10, PerUser: 2},
	)
	store.addPurchase(1, 10, 1) // user 10 bought id=1 once (per_user=1 → reached)
	store.addPurchase(2, 10, 1) // user 10 bought id=2 once (per_user=2 → not reached)
	r := newRouter(api)

	_, env := doRequest(t, r, http.MethodGet, ListPath, nil)
	var data paginatedData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	var items []seckillListItem
	if err := json.Unmarshal(data.Items, &items); err != nil {
		t.Fatalf("decode items: %v", err)
	}
	byID := map[int64]seckillListItem{}
	for _, it := range items {
		byID[it.ID] = it
	}
	if byID[1].PurchasedCount != 1 || !byID[1].LimitReached {
		t.Fatalf("id=1 = purchased %d reached %v, want 1 true", byID[1].PurchasedCount, byID[1].LimitReached)
	}
	if byID[2].PurchasedCount != 1 || byID[2].LimitReached {
		t.Fatalf("id=2 = purchased %d reached %v, want 1 false", byID[2].PurchasedCount, byID[2].LimitReached)
	}
	// full field round-trip for the enriched item.
	it := byID[1]
	if it.Name != "bought" || it.TargetType != "vip_group" || it.TargetID != 3 || it.TargetLong != "month" ||
		it.OriginPoints != 300 || it.PricePoints != 99 || it.Total != 10 || it.Sold != 1 || it.PerUser != 1 ||
		it.CreatedAt != "2026-12-15 00:00:00" {
		t.Fatalf("id=1 item = %+v, want full formatted row", it)
	}
	if it.StartAt != nil || it.EndAt != nil {
		t.Fatalf("start_at/end_at = %v/%v, want null (unbounded)", it.StartAt, it.EndAt)
	}

	// A different user sees zero counts (no cross-user leakage).
	api2, _ := seededList(99,
		&seckilladmin.AdminSeckill{ID: 1, Name: "bought", Status: seckilladmin.StatusEnabled, Total: 10, PerUser: 1},
		&seckilladmin.AdminSeckill{ID: 2, Name: "open", Status: seckilladmin.StatusEnabled, Total: 10, PerUser: 2},
	)
	r2 := newRouter(api2)
	_, env2 := doRequest(t, r2, http.MethodGet, ListPath, nil)
	if err := json.Unmarshal(env2.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if err := json.Unmarshal(data.Items, &items); err != nil {
		t.Fatalf("decode items: %v", err)
	}
	for _, it := range items {
		if it.PurchasedCount != 0 || it.LimitReached {
			t.Fatalf("user99 id=%d = purchased %d reached %v, want 0 false", it.ID, it.PurchasedCount, it.LimitReached)
		}
	}
}

func testListPaginationValidation(t *testing.T) {
	api, _ := seededList(42)
	r := newRouter(api)

	for _, q := range []string{
		"page=0", "page=-1", "page=abc", "page=1000000001",
		"per_page=0", "per_page=101", "per_page=abc",
	} {
		w, env := doRequest(t, r, http.MethodGet, ListPath+"?"+q, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s status = %d, want 422 (body %s)", q, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("%s envelope = %#v, want error/validation_failed", q, env)
		}
	}
}

func testListUnauthenticated(t *testing.T) {
	api := NewApi(seckilladminStub{}, svcseckill.New(svcseckill.NewMemoryStore()), nil) // nil resolver → default deny
	r := newRouter(api)

	w, env := doRequest(t, r, http.MethodGet, ListPath, nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "unauthenticated" {
		t.Fatalf("envelope = %#v, want error/unauthenticated", env)
	}
}

// --- V37509 · POST /api/seckills/{id}/purchase ---

func testPurchaseSuccess(t *testing.T) {
	api, store := seededPurchase(42, &svcseckill.Seckill{
		ID: 1, Status: svcseckill.StatusOnline, Total: 10, PerUser: 1, PricePoints: 100,
	})
	r := newRouter(api)

	w, env := doRequest(t, r, http.MethodPost, "/api/seckills/1/purchase", nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "ok" {
		t.Fatalf("status = %q, want ok", env.Status)
	}
	var data purchaseData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if data.ID != 1 || data.SeckillID != 1 || data.PricePoints != 100 {
		t.Fatalf("data = %+v, want id=1 seckill_id=1 price_points=100", data)
	}
	if data.OrderCode != "SK20261215120000123456" {
		t.Fatalf("order_code = %q, want the deterministic code", data.OrderCode)
	}
	if data.VipEndAt != nil {
		t.Fatalf("vip_end_at = %v, want null (non-vip_group)", *data.VipEndAt)
	}
	if sold, _ := store.Sold(1); sold != 1 {
		t.Fatalf("sold = %d, want 1", sold)
	}
}

func testPurchaseNotFound(t *testing.T) {
	api, _ := seededPurchase(42, &svcseckill.Seckill{ID: 1, Status: svcseckill.StatusOnline, Total: 10, PerUser: 1})
	r := newRouter(api)

	for _, id := range []string{"999", "0", "abc"} {
		w, env := doRequest(t, r, http.MethodPost, "/api/seckills/"+id+"/purchase", nil)
		if w.Code != http.StatusNotFound {
			t.Fatalf("id %q status = %d, want 404 (body %s)", id, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "seckill_not_found" {
			t.Fatalf("id %q envelope = %#v, want error/seckill_not_found", id, env)
		}
	}
}

func testPurchaseNotActive(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name string
		sk   *svcseckill.Seckill
	}{
		{"disabled", &svcseckill.Seckill{ID: 1, Status: svcseckill.StatusOffline, Total: 10, PerUser: 1}},
		{"not_started", &svcseckill.Seckill{ID: 1, Status: svcseckill.StatusOnline, Total: 10, PerUser: 1, StartAt: timePtr(now.Add(time.Hour))}},
		{"expired", &svcseckill.Seckill{ID: 1, Status: svcseckill.StatusOnline, Total: 10, PerUser: 1, EndAt: timePtr(now.Add(-time.Hour))}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			api, store := seededPurchase(42, c.sk)
			r := newRouter(api)
			w, env := doRequest(t, r, http.MethodPost, "/api/seckills/1/purchase", nil)
			if w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
			}
			if env.Status != "error" || env.Error != "seckill_not_active" {
				t.Fatalf("envelope = %#v, want error/seckill_not_active", env)
			}
			if sold, _ := store.Sold(1); sold != 0 {
				t.Fatalf("sold = %d after rejected purchase, want 0", sold)
			}
		})
	}
}

func testPurchaseSoldOut(t *testing.T) {
	api, store := seededPurchaseMulti(&svcseckill.Seckill{
		ID: 1, Status: svcseckill.StatusOnline, Total: 1, PerUser: 1, PricePoints: 100,
	})
	r := newRouter(api)

	// User 1 wins the single unit.
	w, _ := doRequest(t, r, http.MethodPost, "/api/seckills/1/purchase", map[string]string{"X-User-Id": "1"})
	if w.Code != http.StatusCreated {
		t.Fatalf("user 1 status = %d, want 201", w.Code)
	}
	// User 2 hits sold out.
	w, env := doRequest(t, r, http.MethodPost, "/api/seckills/1/purchase", map[string]string{"X-User-Id": "2"})
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("user 2 status = %d, want 422", w.Code)
	}
	if env.Status != "error" || env.Error != "seckill_sold_out" {
		t.Fatalf("envelope = %#v, want error/seckill_sold_out", env)
	}
	if sold, _ := store.Sold(1); sold != 1 {
		t.Fatalf("sold = %d, want 1 (never exceeds total)", sold)
	}
}

func testPurchaseLimitExceeded(t *testing.T) {
	api, store := seededPurchase(42, &svcseckill.Seckill{
		ID: 1, Status: svcseckill.StatusOnline, Total: 10, PerUser: 1,
	})
	r := newRouter(api)

	if w, _ := doRequest(t, r, http.MethodPost, "/api/seckills/1/purchase", nil); w.Code != http.StatusCreated {
		t.Fatalf("first purchase status = %d, want 201", w.Code)
	}
	w, env := doRequest(t, r, http.MethodPost, "/api/seckills/1/purchase", nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("second purchase status = %d, want 422", w.Code)
	}
	if env.Status != "error" || env.Error != "seckill_limit_exceeded" {
		t.Fatalf("envelope = %#v, want error/seckill_limit_exceeded", env)
	}
	if sold, _ := store.Sold(1); sold != 1 {
		t.Fatalf("sold = %d, want 1 (limit exceeded does not double-reserve)", sold)
	}
}

// testPurchaseConcurrentOneWins locks the 并发抢购 acceptance: total=1 with two
// racing users — exactly one 201 and one 422 seckill_sold_out, with sold pinned
// at 1.
func testPurchaseConcurrentOneWins(t *testing.T) {
	api, store := seededPurchaseMulti(&svcseckill.Seckill{
		ID: 1, Status: svcseckill.StatusOnline, Total: 1, PerUser: 1, PricePoints: 100,
	})
	r := newRouter(api)

	const n = 2
	type result struct {
		code int
		env  envelope
	}
	results := make([]result, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, "/api/seckills/1/purchase", nil)
			req.Header.Set("X-User-Id", strconv.Itoa(i+1))
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			results[i].code = w.Code
			_ = json.Unmarshal(w.Body.Bytes(), &results[i].env)
		}(i)
	}
	wg.Wait()

	created, soldOut := 0, 0
	for i := 0; i < n; i++ {
		switch results[i].code {
		case http.StatusCreated:
			created++
		case http.StatusUnprocessableEntity:
			if results[i].env.Error != "seckill_sold_out" {
				t.Fatalf("concurrent error[%d] = %q, want seckill_sold_out", i, results[i].env.Error)
			}
			soldOut++
		default:
			t.Fatalf("concurrent code[%d] = %d, want 201 or 422", i, results[i].code)
		}
	}
	if created != 1 || soldOut != 1 {
		t.Fatalf("created=%d soldOut=%d, want 1/1", created, soldOut)
	}
	if sold, _ := store.Sold(1); sold != 1 {
		t.Fatalf("sold = %d, want 1 (single winner)", sold)
	}
}

// fakePurchaser is a Purchaser double returning a fixed result/error, used to
// exercise the cross-domain error mapping without a real ledger/vip wiring.
type fakePurchaser struct {
	p   *svcseckill.Purchase
	err error
}

func (f *fakePurchaser) Purchase(context.Context, int64, int64, string) (*svcseckill.Purchase, error) {
	return f.p, f.err
}

// purchaseOnly builds an Api whose purchase slot is the fake and whose list slot
// is a stub, with a fixed resolver and order code.
func purchaseOnly(p Purchaser) *Api {
	api := NewApi(seckilladminStub{}, p, stubResolver{userID: 42, ok: true})
	api.code = func(now time.Time) string { return "SK" + now.Format("20060102150405") + "123456" }
	api.now = func() time.Time { return fixedNow }
	return api
}

func testPurchaseInsufficientBalance(t *testing.T) {
	r := newRouter(purchaseOnly(&fakePurchaser{err: svcledger.ErrInsufficientBalance}))
	w, env := doRequest(t, r, http.MethodPost, "/api/seckills/1/purchase", nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "points_insufficient_balance" {
		t.Fatalf("envelope = %#v, want error/points_insufficient_balance", env)
	}
	if env.Message != "积分余额不足" {
		t.Fatalf("message = %q, want 积分余额不足", env.Message)
	}
}

func testPurchaseGroupUpgradeInvalid(t *testing.T) {
	r := newRouter(purchaseOnly(&fakePurchaser{err: upgrade.ErrGroupUpgradeInvalid}))
	w, env := doRequest(t, r, http.MethodPost, "/api/seckills/1/purchase", nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "group_upgrade_invalid" {
		t.Fatalf("envelope = %#v, want error/group_upgrade_invalid", env)
	}
}

func testPurchaseUnauthenticated(t *testing.T) {
	api := NewApi(seckilladminStub{}, svcseckill.New(svcseckill.NewMemoryStore()), nil)
	r := newRouter(api)
	w, env := doRequest(t, r, http.MethodPost, "/api/seckills/1/purchase", nil)
	if w.Code != http.StatusUnauthorized || env.Error != "unauthenticated" {
		t.Fatalf("status=%d error=%q, want 401 unauthenticated", w.Code, env.Error)
	}
}

// TestSeckillInternalErrorNotLeaked proves a non-seckill service error maps to
// 500 internal_error and never echoes the underlying text.
func TestSeckillInternalErrorNotLeaked(t *testing.T) {
	r := newRouter(purchaseOnly(&fakePurchaser{err: errors.New("boom: secret detail")}))
	w, env := doRequest(t, r, http.MethodPost, "/api/seckills/1/purchase", nil)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "internal_error" {
		t.Fatalf("envelope = %#v, want error/internal_error", env)
	}
	if strings.Contains(w.Body.String(), "boom") || strings.Contains(w.Body.String(), "secret detail") {
		t.Fatalf("internal detail leaked into response: %s", w.Body.String())
	}
}

// TestSeckillDefaultOrderCode proves the default generator emits the v11 seckill
// order code shape ("SK" + 14-digit YmdHis + 6-digit random).
func TestSeckillDefaultOrderCode(t *testing.T) {
	gen := DefaultCodeGenerator()
	code := gen(fixedNow)
	if !skOrderCode.MatchString(code) {
		t.Fatalf("order code = %q, want ^SK[0-9]{20}$", code)
	}
}

// TestSeckillTraceID proves a valid X-Trace-Id is reused and echoed, and an
// invalid one is replaced with a fresh lowercase-hex id.
func TestSeckillTraceID(t *testing.T) {
	api, _ := seededList(42, &seckilladmin.AdminSeckill{ID: 1, Name: "x", Status: seckilladmin.StatusEnabled, Total: 10, PerUser: 1})
	r := newRouter(api)

	valid := strings.Repeat("a", 32)
	w, env := doRequest(t, r, http.MethodGet, ListPath, map[string]string{"X-Trace-Id": valid})
	if env.TraceID != valid || w.Header().Get("X-Trace-Id") != valid {
		t.Fatalf("trace_id = %q / header %q, want reused %q", env.TraceID, w.Header().Get("X-Trace-Id"), valid)
	}

	_, env2 := doRequest(t, r, http.MethodGet, ListPath, map[string]string{"X-Trace-Id": strings.Repeat("A", 32)})
	if env2.TraceID == strings.Repeat("A", 32) || !hexTraceID.MatchString(env2.TraceID) {
		t.Fatalf("generated trace_id = %q, want fresh lowercase hex", env2.TraceID)
	}
}

// timePtr returns a pointer to t, for the nullable window columns.
func timePtr(t time.Time) *time.Time { return &t }
