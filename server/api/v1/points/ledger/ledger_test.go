package ledger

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

	svcledger "github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/gin-gonic/gin"
)

// hexTraceID matches a valid trace id: exactly 32 lowercase hex chars.
var hexTraceID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// stubResolver is a UserResolver double returning a fixed member identity.
type stubResolver struct {
	userID int64
	ok     bool
}

func (r stubResolver) ResolveUser(*gin.Context) (int64, bool) { return r.userID, r.ok }

// newAPI builds a handler backed by a real ledger.Service over a MemoryStore.
func newAPI(t *testing.T, userID int64) (*Api, *svcledger.MemoryStore) {
	t.Helper()
	store := svcledger.NewMemoryStore()
	svc := svcledger.New(store, nil, nil)
	return NewApi(svc, stubResolver{userID: userID, ok: true}), store
}

func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitPointsRouter(r.Group("/api"), api)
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

// pagination is the shared pagination block.
type pagination struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int64 `json:"total_pages"`
}

// doJSON drives the real handler through a gin engine.
func doJSON(t *testing.T, r *gin.Engine, method, path string, header map[string]string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode response %q: %v", w.Body.String(), err)
		}
	}
	return w, env
}

// recordAt records one entry at a fixed created_at instant, with a distinct
// idempotency key derived from the instant.
func recordAt(t *testing.T, store *svcledger.MemoryStore, svc *svcledger.Service, uid int64, bizType string, delta int64, at time.Time) *svcledger.Entry {
	t.Helper()
	store.Now = func() time.Time { return at }
	e, err := svc.Record(context.Background(), uid, bizType, at.Format("20060102150405.000000000"), delta, "", "")
	if err != nil {
		t.Fatalf("recordAt(%s): %v", at, err)
	}
	return e
}

func seededSvc(t *testing.T, store *svcledger.MemoryStore) *svcledger.Service {
	t.Helper()
	return svcledger.New(store, nil, nil)
}

// TestD18 is the D18 domain acceptance entry owned by this package: the
// frontend member points HTTP endpoints. It runs the acceptance V34501 and
// V34538 from reference/raw/trace.tsv plus the cross-cutting auth and
// fault-injection probes.
func TestD18(t *testing.T) {
	t.Run("A1", func(t *testing.T) {
		t.Run("V34501", testV34501Points)
		t.Run("V34538", testV34538Ledger)
	})
	t.Run("auth", testAuth)
	t.Run("fault_injection", testFaultInjection)
}

// --- V34501 GET /api/user/points ---

func testV34501Points(t *testing.T) {
	t.Run("balance_plus_recent_ledger", testPointsBalancePlusLedger)
	t.Run("default_per_page_twenty", testPointsDefaultPerPage)
	t.Run("pagination_page_two", testPointsPaginationPageTwo)
	t.Run("unknown_query_key_rejected", testPointsUnknownKeyRejected)
	t.Run("invalid_page_rejected", testPointsInvalidPageRejected)
	t.Run("invalid_per_page_rejected", testPointsInvalidPerPageRejected)
	t.Run("missing_account_404", testPointsMissingAccount)
}

func testPointsBalancePlusLedger(t *testing.T) {
	api, store := newAPI(t, 7)
	svc := seededSvc(t, store)
	store.SeedUser(7, 42, 0)
	recordAt(t, store, svc, 7, svcledger.BizSignIn, 5, time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC))
	recordAt(t, store, svc, 7, svcledger.BizTaskReward, 10, time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC))
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/user/points", nil)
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

	var data struct {
		Balance    int64            `json:"balance"`
		Items      []ledgerItemView `json:"items"`
		Pagination pagination       `json:"pagination"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if data.Balance != 57 {
		t.Fatalf("balance = %d, want 57 (42 seeded + 5 + 10)", data.Balance)
	}
	if len(data.Items) != 2 {
		t.Fatalf("items = %d, want 2", len(data.Items))
	}
	if data.Pagination.Total != 2 || data.Pagination.TotalPages != 1 {
		t.Fatalf("pagination = %+v, want total=2 total_pages=1", data.Pagination)
	}
	// id DESC: task_reward (id=2) first, then sign_in (id=1).
	if data.Items[0].BizType != svcledger.BizTaskReward || data.Items[1].BizType != svcledger.BizSignIn {
		t.Fatalf("order = %q,%q, want task_reward,sign_in", data.Items[0].BizType, data.Items[1].BizType)
	}
	first := data.Items[0]
	if first.UserID != 7 || first.Delta != 10 || first.BalanceAfter != 57 || first.BizType != svcledger.BizTaskReward {
		t.Fatalf("first item = %+v, want user_id=7 delta=10 balance_after=57 biz_type=task_reward", first)
	}
	if first.CreatedAt == "" || first.ID == 0 {
		t.Fatalf("first item missing id/created_at: %+v", first)
	}
}

func testPointsDefaultPerPage(t *testing.T) {
	api, store := newAPI(t, 7)
	svc := seededSvc(t, store)
	store.SeedUser(7, 0, 0)
	for i := 0; i < 25; i++ {
		recordAt(t, store, svc, 7, svcledger.BizSignIn, 1, time.Date(2026, 12, 17, 0, 0, i, 0, time.UTC))
	}
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/user/points", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var data struct {
		Items      []ledgerItemView `json:"items"`
		Pagination pagination       `json:"pagination"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if data.Pagination.PerPage != 20 || len(data.Items) != 20 {
		t.Fatalf("default per_page=%d items=%d, want 20/20", data.Pagination.PerPage, len(data.Items))
	}
	if data.Pagination.Total != 25 || data.Pagination.TotalPages != 2 {
		t.Fatalf("pagination = %+v, want total=25 total_pages=2", data.Pagination)
	}
}

func testPointsPaginationPageTwo(t *testing.T) {
	api, store := newAPI(t, 7)
	svc := seededSvc(t, store)
	store.SeedUser(7, 0, 0)
	for i := 0; i < 5; i++ {
		recordAt(t, store, svc, 7, svcledger.BizSignIn, int64(i+1), time.Date(2026, 12, 17, 0, 0, i, 0, time.UTC))
	}
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/user/points?page=2&per_page=2", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var data struct {
		Items      []ledgerItemView `json:"items"`
		Pagination pagination       `json:"pagination"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if data.Pagination.Page != 2 || data.Pagination.PerPage != 2 {
		t.Fatalf("pagination = %+v, want page=2 per_page=2", data.Pagination)
	}
	// id DESC over ids 5..1: page 1 = [5,4], page 2 = [3,2].
	if len(data.Items) != 2 || data.Items[0].ID != 3 || data.Items[1].ID != 2 {
		t.Fatalf("page 2 items = %+v, want ids [3,2]", data.Items)
	}
}

func testPointsUnknownKeyRejected(t *testing.T) {
	api, store := newAPI(t, 7)
	store.SeedUser(7, 1, 0)
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/user/points?foo=1", nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "validation_failed" {
		t.Fatalf("envelope = %#v, want error/validation_failed", env)
	}
}

func testPointsInvalidPageRejected(t *testing.T) {
	api, store := newAPI(t, 7)
	store.SeedUser(7, 1, 0)
	r := newRouter(api)

	for _, q := range []string{"page=0", "page=-1", "page=abc", "page=1000000001"} {
		w, env := doJSON(t, r, http.MethodGet, "/api/user/points?"+q, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%q status = %d, want 422 (body %s)", q, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("%q envelope = %#v, want error/validation_failed", q, env)
		}
	}
}

func testPointsInvalidPerPageRejected(t *testing.T) {
	api, store := newAPI(t, 7)
	store.SeedUser(7, 1, 0)
	r := newRouter(api)

	for _, q := range []string{"per_page=0", "per_page=101", "per_page=abc"} {
		w, env := doJSON(t, r, http.MethodGet, "/api/user/points?"+q, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%q status = %d, want 422 (body %s)", q, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("%q envelope = %#v, want error/validation_failed", q, env)
		}
	}
}

func testPointsMissingAccount(t *testing.T) {
	// Authenticated (resolver ok) but the account row is gone: Balance returns
	// not_found → 404, mirroring v11 PointsLedgerService::balance().
	store := svcledger.NewMemoryStore()
	svc := svcledger.New(store, nil, nil)
	api := NewApi(svc, stubResolver{userID: 99, ok: true})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/user/points", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "not_found" {
		t.Fatalf("envelope = %#v, want error/not_found", env)
	}
}

// --- V34538 GET /api/user/points/ledger ---

func testV34538Ledger(t *testing.T) {
	t.Run("biz_type_filter", testLedgerBizTypeFilter)
	t.Run("date_range_filter", testLedgerDateRangeFilter)
	t.Run("pagination", testLedgerPagination)
	t.Run("does_not_return_other_users", testLedgerOtherUsersScoped)
	t.Run("read_only_no_balance_change", testLedgerReadOnly)
	t.Run("unknown_query_key_rejected", testLedgerUnknownKeyRejected)
	t.Run("unpaired_dates_rejected", testLedgerUnpairedDatesRejected)
	t.Run("inverted_dates_rejected", testLedgerInvertedDatesRejected)
	t.Run("overlong_biz_type_rejected", testLedgerOverlongBizTypeRejected)
}

func testLedgerBizTypeFilter(t *testing.T) {
	api, store := newAPI(t, 7)
	svc := seededSvc(t, store)
	store.SeedUser(7, 0, 0)
	recordAt(t, store, svc, 7, svcledger.BizSignIn, 5, time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC))
	recordAt(t, store, svc, 7, svcledger.BizTaskReward, 10, time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC))
	recordAt(t, store, svc, 7, svcledger.BizSignIn, 5, time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC))
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/user/points/ledger?biz_type=sign_in", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var data struct {
		Items      []ledgerItemView `json:"items"`
		Pagination pagination       `json:"pagination"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if data.Pagination.Total != 2 || len(data.Items) != 2 {
		t.Fatalf("sign_in filter total=%d items=%d, want 2/2", data.Pagination.Total, len(data.Items))
	}
	for _, it := range data.Items {
		if it.BizType != svcledger.BizSignIn {
			t.Fatalf("biz_type filter leaked %q", it.BizType)
		}
	}
}

func testLedgerDateRangeFilter(t *testing.T) {
	api, store := newAPI(t, 7)
	svc := seededSvc(t, store)
	store.SeedUser(7, 0, 0)
	recordAt(t, store, svc, 7, svcledger.BizSignIn, 5, time.Date(2026, 12, 16, 23, 59, 59, 0, time.UTC))     // out (before)
	recordAt(t, store, svc, 7, svcledger.BizSignIn, 5, time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC))        // in
	recordAt(t, store, svc, 7, svcledger.BizTaskReward, 5, time.Date(2026, 12, 17, 23, 59, 59, 0, time.UTC)) // in
	recordAt(t, store, svc, 7, svcledger.BizSignIn, 5, time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC))        // out (after)
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/user/points/ledger?start_date=2026-12-17&end_date=2026-12-17", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var data struct {
		Items      []ledgerItemView `json:"items"`
		Pagination pagination       `json:"pagination"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if data.Pagination.Total != 2 || len(data.Items) != 2 {
		t.Fatalf("date range total=%d items=%d, want 2/2", data.Pagination.Total, len(data.Items))
	}
	for _, it := range data.Items {
		if it.CreatedAt < "2026-12-17 00:00:00" || it.CreatedAt > "2026-12-17 23:59:59" {
			t.Fatalf("date range leaked %q", it.CreatedAt)
		}
	}
}

func testLedgerPagination(t *testing.T) {
	api, store := newAPI(t, 7)
	svc := seededSvc(t, store)
	store.SeedUser(7, 0, 0)
	for i := 0; i < 5; i++ {
		recordAt(t, store, svc, 7, svcledger.BizSignIn, int64(i+1), time.Date(2026, 12, 17, 0, 0, i, 0, time.UTC))
	}
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/user/points/ledger?page=2&per_page=2", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var data struct {
		Items      []ledgerItemView `json:"items"`
		Pagination pagination       `json:"pagination"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if data.Pagination.Page != 2 || data.Pagination.PerPage != 2 || data.Pagination.Total != 5 || data.Pagination.TotalPages != 3 {
		t.Fatalf("pagination = %+v, want page=2 per_page=2 total=5 total_pages=3", data.Pagination)
	}
	if len(data.Items) != 2 || data.Items[0].ID != 3 || data.Items[1].ID != 2 {
		t.Fatalf("page 2 items = %+v, want ids [3,2]", data.Items)
	}
}

func testLedgerOtherUsersScoped(t *testing.T) {
	// The SQL-level user_id scoping (GormStore.ListEntries) and the service's
	// per-uid ListEntries are exercised through the real service; the adapter
	// only passes the resolved identity. Seed uid 2's rows and assert uid 7's
	// page never leaks them.
	api, store := newAPI(t, 7)
	svc := seededSvc(t, store)
	store.SeedUser(7, 0, 0)
	store.SeedUser(2, 0, 0)
	recordAt(t, store, svc, 7, svcledger.BizSignIn, 5, time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC))
	recordAt(t, store, svc, 2, svcledger.BizSignIn, 99, time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC))
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/user/points/ledger", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var data struct {
		Items      []ledgerItemView `json:"items"`
		Pagination pagination       `json:"pagination"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if data.Pagination.Total != 1 || len(data.Items) != 1 || data.Items[0].UserID != 7 {
		t.Fatalf("uid=7 ledger = total %d items %+v, want 1 row of user_id=7 only", data.Pagination.Total, data.Items)
	}
}

func testLedgerReadOnly(t *testing.T) {
	api, store := newAPI(t, 7)
	svc := seededSvc(t, store)
	store.SeedUser(7, 42, 7)
	recordAt(t, store, svc, 7, svcledger.BizSignIn, 5, time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC))
	r := newRouter(api)

	before := store.RowCount()
	w, _ := doJSON(t, r, http.MethodGet, "/api/user/points/ledger", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if store.RowCount() != before {
		t.Fatalf("ledger read wrote rows: %d -> %d", before, store.RowCount())
	}
	if p, f, _ := store.Account(7); p != 47 || f != 7 {
		t.Fatalf("ledger read changed balance: points=%d frozen=%d, want 47/7", p, f)
	}
}

func testLedgerUnknownKeyRejected(t *testing.T) {
	api, store := newAPI(t, 7)
	store.SeedUser(7, 1, 0)
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/user/points/ledger?foo=1", nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "validation_failed" {
		t.Fatalf("envelope = %#v, want error/validation_failed", env)
	}
}

func testLedgerUnpairedDatesRejected(t *testing.T) {
	api, store := newAPI(t, 7)
	store.SeedUser(7, 1, 0)
	r := newRouter(api)

	for _, q := range []string{"start_date=2026-12-17", "end_date=2026-12-17"} {
		w, env := doJSON(t, r, http.MethodGet, "/api/user/points/ledger?"+q, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%q status = %d, want 422 (body %s)", q, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("%q envelope = %#v, want error/validation_failed", q, env)
		}
	}
}

func testLedgerInvertedDatesRejected(t *testing.T) {
	api, store := newAPI(t, 7)
	store.SeedUser(7, 1, 0)
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/user/points/ledger?start_date=2026-12-18&end_date=2026-12-17", nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "validation_failed" {
		t.Fatalf("envelope = %#v, want error/validation_failed", env)
	}
}

func testLedgerOverlongBizTypeRejected(t *testing.T) {
	api, store := newAPI(t, 7)
	store.SeedUser(7, 1, 0)
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/user/points/ledger?biz_type="+strings.Repeat("a", 51), nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "validation_failed" {
		t.Fatalf("envelope = %#v, want error/validation_failed", env)
	}
}

// --- auth ---

func testAuth(t *testing.T) {
	t.Run("guest_401", testGuestUnauthorized)
	t.Run("resolver_false_401", testResolverFalseUnauthorized)
}

func testGuestUnauthorized(t *testing.T) {
	// nil resolver → default deny → 401 on both endpoints.
	api := NewApi(nil, nil)
	r := newRouter(api)

	for _, path := range []string{"/api/user/points", "/api/user/points/ledger"} {
		w, env := doJSON(t, r, http.MethodGet, path, nil)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s status = %d, want 401 (body %s)", path, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "unauthenticated" {
			t.Fatalf("%s envelope = %#v, want error/unauthenticated", path, env)
		}
	}
}

func testResolverFalseUnauthorized(t *testing.T) {
	// A resolver that reports ok=false (e.g. a banned/pending member) → 401.
	store := svcledger.NewMemoryStore()
	svc := svcledger.New(store, nil, nil)
	store.SeedUser(7, 5, 0)
	api := NewApi(svc, stubResolver{userID: 7, ok: false})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/api/user/points", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "unauthenticated" {
		t.Fatalf("envelope = %#v, want error/unauthenticated", env)
	}
	if p, _, _ := store.Account(7); p != 5 {
		t.Fatalf("balance changed by a denied request = %d, want 5", p)
	}
}

// --- fault injection ---

// failingStore wraps a MemoryStore and fails Balance / ListEntries, emulating
// a down database without leaking driver detail.
type failingStore struct {
	*svcledger.MemoryStore
	err error
}

func (f *failingStore) Balance(context.Context, int64) (int64, error) {
	return 0, f.err
}

func (f *failingStore) ListEntries(context.Context, int64) ([]svcledger.Entry, error) {
	return nil, f.err
}

func testFaultInjection(t *testing.T) {
	t.Run("store_failure_500_no_leak", testStoreFailure)
}

func testStoreFailure(t *testing.T) {
	fs := &failingStore{MemoryStore: svcledger.NewMemoryStore(), err: errors.New("db down: secret detail")}
	fs.SeedUser(7, 5, 0)
	svc := svcledger.New(fs, nil, nil)
	api := NewApi(svc, stubResolver{userID: 7, ok: true})
	r := newRouter(api)

	for _, path := range []string{"/api/user/points", "/api/user/points/ledger"} {
		w, env := doJSON(t, r, http.MethodGet, path, nil)
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("%s status = %d, want 500 (body %s)", path, w.Code, w.Body.String())
		}
		if env.Status != "error" || env.Error != "internal_error" {
			t.Fatalf("%s envelope = %#v, want error/internal_error", path, env)
		}
		if strings.Contains(w.Body.String(), "secret detail") || strings.Contains(w.Body.String(), "db down") {
			t.Fatalf("internal detail leaked into response: %s", w.Body.String())
		}
	}
}
