package coupon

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

	couponsvc "github.com/flipped-aurora/gin-vue-admin/server/service/points/coupon"
	"github.com/gin-gonic/gin"
)

// fixedNow is the deterministic clock for every handler test.
var fixedNow = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

// hexTraceID matches a valid trace id: exactly 32 lowercase hex chars.
var hexTraceID = regexp.MustCompile(`^[0-9a-f]{32}$`)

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
// adapter instance can serve several synthetic users in the isolation and
// stock-exhaustion tests. A missing/non-numeric/non-positive value denies.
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

// seeded builds a CouponApi over a real coupon.Service (MemoryStore) with the
// given coupons pre-seeded, resolved identity userID, and a fixed clock.
func seeded(t *testing.T, userID int64, seeds ...couponsvc.Coupon) (*CouponApi, *couponsvc.MemoryStore) {
	t.Helper()
	store := couponsvc.NewMemoryStore(seeds...)
	api := NewCouponApi(couponsvc.New(store), stubResolver{userID: userID, ok: true}, store)
	api.now = func() time.Time { return fixedNow }
	return api, store
}

// seededMulti builds a CouponApi whose resolver reads the identity from the
// X-User-Id header, sharing one store across the synthetic users.
func seededMulti(t *testing.T, seeds ...couponsvc.Coupon) (*CouponApi, *couponsvc.MemoryStore) {
	t.Helper()
	store := couponsvc.NewMemoryStore(seeds...)
	api := NewCouponApi(couponsvc.New(store), headerResolver{header: "X-User-Id"}, store)
	api.now = func() time.Time { return fixedNow }
	return api, store
}

func newRouter(api *CouponApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitCouponRouter(r.Group("/api"), api)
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

// paginatedData is the {items, pagination} success payload shared by the two
// list endpoints.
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

// listItem is one GET /api/coupons item.
type listItem struct {
	ID       int64   `json:"id"`
	Name     string  `json:"name"`
	Type     string  `json:"type"`
	Value    string  `json:"value"`
	MinPrice string  `json:"min_price"`
	Scene    string  `json:"scene"`
	Target   any     `json:"target"`
	Total    int64   `json:"total"`
	Received int64   `json:"received"`
	PerUser  int     `json:"per_user"`
	StartAt  *string `json:"start_at"`
	EndAt    *string `json:"end_at"`
	Status   int8    `json:"status"`
	Claimed  bool    `json:"claimed"`
}

// mineListItem is one GET /api/coupons/mine item.
type mineListItem struct {
	ID       int64   `json:"id"`
	CouponID int64   `json:"coupon_id"`
	Name     string  `json:"name"`
	Value    string  `json:"value"`
	MinPrice string  `json:"min_price"`
	Status   int8    `json:"status"`
	StartAt  *string `json:"start_at"`
	EndAt    *string `json:"end_at"`
}

// claimData is the POST /api/coupons/{id}/claim success payload.
type claimData struct {
	ID        int64  `json:"id"`
	CouponID  int64  `json:"coupon_id"`
	Status    int8   `json:"status"`
	CreatedAt string `json:"created_at"`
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

// TestD18 is the D18 domain entry owned by this package: the frontend coupon
// endpoints (GET /api/coupons, GET /api/coupons/mine, POST
// /api/coupons/{id}/claim). It runs the acceptance V37347/V37388/V37429 from
// reference/raw/trace.tsv plus the task acceptance (本人券隔离 / 并发限领 422 /
// 库存耗尽 422).
func TestD18(t *testing.T) {
	t.Run("V37347_list_claimable", testV37347ListClaimable)
	t.Run("V37388_my_coupons", testV37388MyCoupons)
	t.Run("V37429_claim", testV37429Claim)
}

func testV37347ListClaimable(t *testing.T) {
	t.Run("success_structure_and_window_filter", testListStructure)
	t.Run("claimed_flag_reflects_current_user", testListClaimedFlag)
	t.Run("pagination_and_bounds", testListPagination)
	t.Run("unauthenticated_401", testListUnauthenticated)
}

func testV37388MyCoupons(t *testing.T) {
	t.Run("success_structure_and_query_time_expiry", testMineStructure)
	t.Run("isolation_between_users", testMineIsolation)
	t.Run("pagination_invalid_422", testMinePaginationInvalid)
	t.Run("unauthenticated_401", testMineUnauthenticated)
}

func testV37429Claim(t *testing.T) {
	t.Run("success_201", testClaimSuccess)
	t.Run("coupon_not_found_404", testClaimNotFound)
	t.Run("coupon_not_available_422", testClaimNotAvailable)
	t.Run("coupon_limit_exceeded_422", testClaimLimitExceeded)
	t.Run("stock_exhausted_422", testClaimStockExhausted)
	t.Run("concurrent_limit_422", testClaimConcurrentLimit)
	t.Run("unauthenticated_401", testClaimUnauthenticated)
}

// --- V37347 · GET /api/coupons ---

func testListStructure(t *testing.T) {
	inWindow := couponsvc.Coupon{
		ID: 2, Name: "满减券", Type: couponsvc.TypeAmount, Value: "50.00", MinPrice: "100.00",
		Scene: couponsvc.SceneRecharge, Target: `["alipay","wechat"]`,
		Status: couponsvc.StatusEnabled, Total: 100, Received: 10, PerUser: 2,
		StartAt: ts("2026-12-01 00:00:00"), EndAt: ts("2026-12-31 23:59:59"),
	}
	api, _ := seeded(t, 42,
		inWindow,
		couponsvc.Coupon{ID: 1, Name: "已停用", Status: couponsvc.StatusDisabled, Total: 10, PerUser: 1},
		couponsvc.Coupon{ID: 3, Name: "未开始", Status: couponsvc.StatusEnabled, Total: 10, PerUser: 1, StartAt: ts("2026-12-16 00:00:00")},
		couponsvc.Coupon{ID: 4, Name: "已过期", Status: couponsvc.StatusEnabled, Total: 10, PerUser: 1, EndAt: ts("2026-12-14 23:59:59")},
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
		t.Fatalf("trace_id = %q / header %q, want valid reused id", env.TraceID, w.Header().Get("X-Trace-Id"))
	}

	var data paginatedData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if data.Pagination != (pagination{Page: 1, PerPage: 20, Total: 1, TotalPages: 1}) {
		t.Fatalf("pagination = %+v, want page1/per20/total1/pages1", data.Pagination)
	}
	var items []listItem
	if err := json.Unmarshal(data.Items, &items); err != nil {
		t.Fatalf("decode items %q: %v", data.Items, err)
	}
	if len(items) != 1 {
		t.Fatalf("items = %d, want 1 (only the in-window enabled coupon)", len(items))
	}
	it := items[0]
	if it.ID != 2 || it.Name != "满减券" || it.Type != couponsvc.TypeAmount || it.Value != "50.00" ||
		it.MinPrice != "100.00" || it.Scene != couponsvc.SceneRecharge || it.Total != 100 ||
		it.Received != 10 || it.PerUser != 2 || it.Status != 1 || it.Claimed {
		t.Fatalf("item = %+v, want the in-window coupon with claimed=false", it)
	}
	if it.StartAt == nil || *it.StartAt != "2026-12-01 00:00:00" || it.EndAt == nil || *it.EndAt != "2026-12-31 23:59:59" {
		t.Fatalf("start_at/end_at = %v/%v, want formatted datetimes", it.StartAt, it.EndAt)
	}
	// target decoded to a JSON array (pay_type list).
	targetArr, ok := it.Target.([]any)
	if !ok || len(targetArr) != 2 || targetArr[0] != "alipay" || targetArr[1] != "wechat" {
		t.Fatalf("target = %#v, want decoded [alipay wechat]", it.Target)
	}
}

func testListClaimedFlag(t *testing.T) {
	c := couponsvc.Coupon{
		ID: 1, Name: "券", Type: couponsvc.TypeAmount, Value: "10.00", MinPrice: "0.00",
		Scene: couponsvc.SceneAll, Status: couponsvc.StatusEnabled, Total: 10, PerUser: 1,
	}
	api, store := seeded(t, 42, c)
	r := newRouter(api)

	// Before claiming: claimed=false.
	if _, env := doRequest(t, r, http.MethodGet, ListPath, nil); itemClaimed(t, env) {
		t.Fatalf("claimed=true before claim, want false")
	}

	// Claim once, then the list marks it claimed.
	if w, _ := doRequest(t, r, http.MethodPost, "/api/coupons/1/claim", nil); w.Code != http.StatusCreated {
		t.Fatalf("claim status = %d, want 201", w.Code)
	}
	if _, env := doRequest(t, r, http.MethodGet, ListPath, nil); !itemClaimed(t, env) {
		t.Fatalf("claimed=false after claim, want true")
	}
	if got, _ := store.Received(1); got != 1 {
		t.Fatalf("received = %d, want 1", got)
	}
}

func itemClaimed(t *testing.T, env envelope) bool {
	t.Helper()
	var data paginatedData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	var items []listItem
	if err := json.Unmarshal(data.Items, &items); err != nil {
		t.Fatalf("decode items: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("items = %d, want 1", len(items))
	}
	return items[0].Claimed
}

func testListPagination(t *testing.T) {
	seeds := make([]couponsvc.Coupon, 0, 3)
	for i := 1; i <= 3; i++ {
		seeds = append(seeds, couponsvc.Coupon{
			ID: int64(i), Name: "券" + strconv.Itoa(i), Type: couponsvc.TypeAmount, Value: "10.00",
			MinPrice: "0.00", Scene: couponsvc.SceneAll, Status: couponsvc.StatusEnabled, Total: 0, PerUser: 1,
		})
	}
	api, _ := seeded(t, 42, seeds...)
	r := newRouter(api)

	// per_page=1 returns one item but total still 3.
	if _, env := doRequest(t, r, http.MethodGet, ListPath+"?per_page=1", nil); paginationTotal(t, env) != 3 {
		t.Fatalf("total with per_page=1 = %d, want 3", paginationTotal(t, env))
	}
	// page=2&per_page=2 returns one remaining item.
	_, env := doRequest(t, r, http.MethodGet, ListPath+"?page=2&per_page=2", nil)
	if env.Status != "ok" || paginationTotal(t, env) != 3 {
		t.Fatalf("page2/per2 total = %d, want 3", paginationTotal(t, env))
	}

	// Out-of-range / non-integer values → 422 validation_failed.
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

func paginationTotal(t *testing.T, env envelope) int {
	t.Helper()
	var data paginatedData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	return data.Pagination.Total
}

func testListUnauthenticated(t *testing.T) {
	store := couponsvc.NewMemoryStore()
	api := NewCouponApi(couponsvc.New(store), nil, store) // nil resolver → default deny
	r := newRouter(api)

	w, env := doRequest(t, r, http.MethodGet, ListPath, nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "unauthenticated" {
		t.Fatalf("envelope = %#v, want error/unauthenticated", env)
	}
}

// --- V37388 · GET /api/coupons/mine ---

func testMineStructure(t *testing.T) {
	// willExpire is claimable at fixedNow (end_at 13:00 > 12:00) but expires
	// once the clock advances to 14:00 — the query-time-expiry probe.
	willExpire := couponsvc.Coupon{
		ID: 1, Name: "将过期券", Type: couponsvc.TypeAmount, Value: "10.00", MinPrice: "0.00",
		Scene: couponsvc.SceneAll, Status: couponsvc.StatusEnabled, Total: 0, PerUser: 1,
		EndAt: ts("2026-12-15 13:00:00"),
	}
	active := couponsvc.Coupon{
		ID: 2, Name: "有效券", Type: couponsvc.TypeAmount, Value: "20.00", MinPrice: "0.00",
		Scene: couponsvc.SceneAll, Status: couponsvc.StatusEnabled, Total: 0, PerUser: 1,
		StartAt: ts("2026-12-01 00:00:00"), EndAt: ts("2026-12-31 23:59:59"),
	}
	api, _ := seeded(t, 42, willExpire, active)
	r := newRouter(api)

	// Claim both for user 42 while both are inside their window.
	for _, id := range []string{"1", "2"} {
		if w, _ := doRequest(t, r, http.MethodPost, "/api/coupons/"+id+"/claim", nil); w.Code != http.StatusCreated {
			t.Fatalf("claim %s status = %d, want 201", id, w.Code)
		}
	}

	// Advance the clock past coupon 1's end_at but not coupon 2's.
	api.now = func() time.Time { return time.Date(2026, 12, 15, 14, 0, 0, 0, time.UTC) }

	_, env := doRequest(t, r, http.MethodGet, MinePath, nil)
	if env.Status != "ok" {
		t.Fatalf("status = %q, want ok", env.Status)
	}
	var data paginatedData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if data.Pagination.Total != 2 {
		t.Fatalf("total = %d, want 2", data.Pagination.Total)
	}
	var items []mineListItem
	if err := json.Unmarshal(data.Items, &items); err != nil {
		t.Fatalf("decode items: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	// id desc order: coupon 2 first, coupon 1 second.
	if items[0].CouponID != 2 || items[1].CouponID != 1 {
		t.Fatalf("order = %d,%d, want 2,1 (id desc)", items[0].CouponID, items[1].CouponID)
	}
	// Query-time expiry: the unused coupon whose end_at passed reads status=2,
	// derived at query time — nothing is persisted (the store row stays status 0).
	if items[1].Status != couponsvc.CouponUserStatusExpired {
		t.Fatalf("expired coupon status = %d, want 2 (query-time derived, not persisted)", items[1].Status)
	}
	if items[0].Status != couponsvc.CouponUserStatusUnused {
		t.Fatalf("active coupon status = %d, want 0", items[0].Status)
	}
	if items[1].EndAt == nil || *items[1].EndAt != "2026-12-15 13:00:00" {
		t.Fatalf("expired end_at = %v, want the stored end_at", items[1].EndAt)
	}
}

func testMineIsolation(t *testing.T) {
	c := couponsvc.Coupon{
		ID: 1, Name: "券", Type: couponsvc.TypeAmount, Value: "10.00", MinPrice: "0.00",
		Scene: couponsvc.SceneAll, Status: couponsvc.StatusEnabled, Total: 0, PerUser: 1,
	}
	api, store := seededMulti(t, c)
	r := newRouter(api)

	// User 1 claims the coupon.
	w, _ := doRequest(t, r, http.MethodPost, "/api/coupons/1/claim", map[string]string{"X-User-Id": "1"})
	if w.Code != http.StatusCreated {
		t.Fatalf("user 1 claim status = %d, want 201", w.Code)
	}

	// User 2's mine list is empty — no cross-user leakage.
	_, env := doRequest(t, r, http.MethodGet, MinePath, map[string]string{"X-User-Id": "2"})
	if env.Status != "ok" || paginationTotal(t, env) != 0 {
		t.Fatalf("user 2 mine total = %d, want 0 (isolation)", paginationTotal(t, env))
	}

	// User 1 sees exactly one row.
	_, env = doRequest(t, r, http.MethodGet, MinePath, map[string]string{"X-User-Id": "1"})
	if env.Status != "ok" || paginationTotal(t, env) != 1 {
		t.Fatalf("user 1 mine total = %d, want 1", paginationTotal(t, env))
	}
	if got, _ := store.Received(1); got != 1 {
		t.Fatalf("received = %d, want 1", got)
	}
}

func testMinePaginationInvalid(t *testing.T) {
	api, _ := seeded(t, 42)
	r := newRouter(api)
	w, env := doRequest(t, r, http.MethodGet, MinePath+"?per_page=0", nil)
	if w.Code != http.StatusUnprocessableEntity || env.Error != "validation_failed" {
		t.Fatalf("status=%d error=%q, want 422 validation_failed", w.Code, env.Error)
	}
}

func testMineUnauthenticated(t *testing.T) {
	store := couponsvc.NewMemoryStore()
	api := NewCouponApi(couponsvc.New(store), nil, store)
	r := newRouter(api)
	w, env := doRequest(t, r, http.MethodGet, MinePath, nil)
	if w.Code != http.StatusUnauthorized || env.Error != "unauthenticated" {
		t.Fatalf("status=%d error=%q, want 401 unauthenticated", w.Code, env.Error)
	}
}

// --- V37429 · POST /api/coupons/{id}/claim ---

func testClaimSuccess(t *testing.T) {
	c := couponsvc.Coupon{
		ID: 1, Name: "券", Type: couponsvc.TypeAmount, Value: "50.00", MinPrice: "0.00",
		Scene: couponsvc.SceneAll, Status: couponsvc.StatusEnabled, Total: 10, PerUser: 1,
		StartAt: ts("2026-12-01 00:00:00"), EndAt: ts("2026-12-31 23:59:59"),
	}
	api, store := seeded(t, 42, c)
	r := newRouter(api)

	w, env := doRequest(t, r, http.MethodPost, "/api/coupons/1/claim", nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "ok" {
		t.Fatalf("status = %q, want ok", env.Status)
	}
	var data claimData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if data.CouponID != 1 || data.Status != couponsvc.CouponUserStatusUnused || data.ID == 0 {
		t.Fatalf("data = %+v, want coupon_id=1 status=0 non-zero id", data)
	}
	if data.CreatedAt != "2026-12-15 12:00:00" {
		t.Fatalf("created_at = %q, want fixed now", data.CreatedAt)
	}
	if got, _ := store.Received(1); got != 1 {
		t.Fatalf("received = %d, want 1", got)
	}
}

func testClaimNotFound(t *testing.T) {
	api, _ := seeded(t, 42, couponsvc.Coupon{ID: 1, Status: couponsvc.StatusEnabled, Total: 10, PerUser: 1})
	r := newRouter(api)

	for _, id := range []string{"999", "0", "abc"} {
		w, env := doRequest(t, r, http.MethodPost, "/api/coupons/"+id+"/claim", nil)
		if w.Code != http.StatusNotFound {
			t.Fatalf("id %q status = %d, want 404 (body %s)", id, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "coupon_not_found" {
			t.Fatalf("id %q envelope = %#v, want error/coupon_not_found", id, env)
		}
	}
}

func testClaimNotAvailable(t *testing.T) {
	cases := []struct {
		name string
		c    couponsvc.Coupon
	}{
		{"disabled", couponsvc.Coupon{ID: 1, Status: couponsvc.StatusDisabled, Total: 10, PerUser: 1}},
		{"not_started", couponsvc.Coupon{ID: 1, Status: couponsvc.StatusEnabled, Total: 10, PerUser: 1, StartAt: ts("2026-12-16 00:00:00")}},
		{"expired", couponsvc.Coupon{ID: 1, Status: couponsvc.StatusEnabled, Total: 10, PerUser: 1, EndAt: ts("2026-12-14 23:59:59")}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			api, store := seeded(t, 42, c.c)
			r := newRouter(api)
			w, env := doRequest(t, r, http.MethodPost, "/api/coupons/1/claim", nil)
			if w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
			}
			if env.Status != "error" || env.Error != "coupon_not_available" {
				t.Fatalf("envelope = %#v, want error/coupon_not_available", env)
			}
			if got, _ := store.Received(1); got != 0 {
				t.Fatalf("received = %d after rejected claim, want 0", got)
			}
		})
	}
}

func testClaimLimitExceeded(t *testing.T) {
	api, store := seeded(t, 42, couponsvc.Coupon{
		ID: 1, Status: couponsvc.StatusEnabled, Total: 10, PerUser: 1,
	})
	r := newRouter(api)

	if w, _ := doRequest(t, r, http.MethodPost, "/api/coupons/1/claim", nil); w.Code != http.StatusCreated {
		t.Fatalf("first claim status = %d, want 201", w.Code)
	}
	w, env := doRequest(t, r, http.MethodPost, "/api/coupons/1/claim", nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("second claim status = %d, want 422", w.Code)
	}
	if env.Status != "error" || env.Error != "coupon_limit_exceeded" {
		t.Fatalf("envelope = %#v, want error/coupon_limit_exceeded", env)
	}
	if got, _ := store.Received(1); got != 1 {
		t.Fatalf("received = %d, want 1 (limit exceeded does not increment)", got)
	}
}

// testClaimStockExhausted locks the 库存耗尽 acceptance: total=2 with three
// distinct users — exactly two succeed and the third gets coupon_not_available,
// with received pinned at 2 (never exceeding total).
func testClaimStockExhausted(t *testing.T) {
	api, store := seededMulti(t, couponsvc.Coupon{
		ID: 1, Status: couponsvc.StatusEnabled, Total: 2, PerUser: 2,
	})
	r := newRouter(api)

	created, notAvailable := 0, 0
	for _, uid := range []string{"1", "2", "3"} {
		w, env := doRequest(t, r, http.MethodPost, "/api/coupons/1/claim", map[string]string{"X-User-Id": uid})
		switch w.Code {
		case http.StatusCreated:
			created++
		case http.StatusUnprocessableEntity:
			if env.Error != "coupon_not_available" {
				t.Fatalf("user %s error = %q, want coupon_not_available", uid, env.Error)
			}
			notAvailable++
		default:
			t.Fatalf("user %s status = %d, want 201 or 422", uid, w.Code)
		}
	}
	if created != 2 || notAvailable != 1 {
		t.Fatalf("created=%d notAvailable=%d, want 2/1", created, notAvailable)
	}
	if got, _ := store.Received(1); got != 2 {
		t.Fatalf("received = %d, want 2 (never exceeds total)", got)
	}
}

// testClaimConcurrentLimit locks the 并发限领 acceptance: per_user=1, one user
// fires two concurrent claims — exactly one succeeds and the other returns
// coupon_limit_exceeded, with received pinned at 1.
func testClaimConcurrentLimit(t *testing.T) {
	api, store := seeded(t, 42, couponsvc.Coupon{
		ID: 1, Status: couponsvc.StatusEnabled, Total: 5, PerUser: 1,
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
			// Raw request (no t.Fatalf) — assertions run after wg.Wait so a
			// failure in one goroutine cannot Goexit the test silently.
			req := httptest.NewRequest(http.MethodPost, "/api/coupons/1/claim", nil)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			results[i].code = w.Code
			_ = json.Unmarshal(w.Body.Bytes(), &results[i].env)
		}(i)
	}
	wg.Wait()

	created, limited := 0, 0
	for i := 0; i < n; i++ {
		switch results[i].code {
		case http.StatusCreated:
			created++
		case http.StatusUnprocessableEntity:
			if results[i].env.Error != "coupon_limit_exceeded" {
				t.Fatalf("concurrent error[%d] = %q, want coupon_limit_exceeded", i, results[i].env.Error)
			}
			limited++
		default:
			t.Fatalf("concurrent code[%d] = %d, want 201 or 422", i, results[i].code)
		}
	}
	if created != 1 || limited != 1 {
		t.Fatalf("created=%d limited=%d, want 1/1", created, limited)
	}
	if got, _ := store.Received(1); got != 1 {
		t.Fatalf("received = %d, want 1 (concurrent limit does not double-increment)", got)
	}
}

func testClaimUnauthenticated(t *testing.T) {
	store := couponsvc.NewMemoryStore()
	api := NewCouponApi(couponsvc.New(store), nil, store)
	r := newRouter(api)
	w, env := doRequest(t, r, http.MethodPost, "/api/coupons/1/claim", nil)
	if w.Code != http.StatusUnauthorized || env.Error != "unauthenticated" {
		t.Fatalf("status=%d error=%q, want 401 unauthenticated", w.Code, env.Error)
	}
}

// --- adapter-level safety ---

// spyService records Claim invocations and returns a fixed result/error.
type spyService struct {
	err error
}

func (s *spyService) ListClaimable(context.Context, time.Time, int, int) (couponsvc.Page, error) {
	return couponsvc.Page{}, nil
}

func (s *spyService) ListMine(context.Context, int64, time.Time, int, int) (couponsvc.MinePage, error) {
	return couponsvc.MinePage{}, nil
}

func (s *spyService) Claim(context.Context, int64, int64, time.Time) (*couponsvc.IssuedCoupon, error) {
	return nil, s.err
}

// TestCouponInternalErrorNotLeaked proves a non-coupon service error maps to
// 500 internal_error and never echoes the underlying text.
func TestCouponInternalErrorNotLeaked(t *testing.T) {
	store := couponsvc.NewMemoryStore()
	api := NewCouponApi(&spyService{err: errors.New("boom: secret detail")}, stubResolver{userID: 42, ok: true}, store)
	r := newRouter(api)

	w, env := doRequest(t, r, http.MethodPost, "/api/coupons/1/claim", nil)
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

// TestCouponTraceID proves a valid X-Trace-Id is reused and echoed, and an
// invalid one is replaced with a fresh lowercase-hex id.
func TestCouponTraceID(t *testing.T) {
	api, _ := seeded(t, 42, couponsvc.Coupon{ID: 1, Status: couponsvc.StatusEnabled, Total: 10, PerUser: 1})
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
