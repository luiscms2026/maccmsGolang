package couponadmin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	couponadminsvc "github.com/flipped-aurora/gin-vue-admin/server/service/points/couponadmin"
	"github.com/gin-gonic/gin"
)

// ---- fakes --------------------------------------------------------------

// fakeActor is a synthetic ActorResolver. A nil set denies everything; err
// simulates an unresolved/invalid identity (mapped to 401).
type fakeActor struct {
	id  uint
	set *permissions.Set
	err error
}

func (f fakeActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return f.id, f.set, f.err
}

// fakeStore is a synthetic in-memory couponadminsvc.Store. It never persists
// real data and is per-test. refs counts coupon_user references per coupon id
// (the reference-protection input).
type fakeStore struct {
	mu      sync.Mutex
	nextID  int64
	coupons map[int64]*couponadminsvc.AdminCoupon
	refs    map[int64]int

	// Fault injection (test-only).
	listErr   error
	findErr   error
	createErr error
	saveErr   error
	deleteErr error
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		nextID:  1,
		coupons: map[int64]*couponadminsvc.AdminCoupon{},
		refs:    map[int64]int{},
	}
}

func (s *fakeStore) List(_ context.Context) ([]couponadminsvc.AdminCoupon, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listErr != nil {
		return nil, s.listErr
	}
	out := make([]couponadminsvc.AdminCoupon, 0, len(s.coupons))
	for _, c := range s.coupons {
		out = append(out, *c)
	}
	return out, nil
}

func (s *fakeStore) Find(_ context.Context, id int64) (*couponadminsvc.AdminCoupon, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.findErr != nil {
		return nil, false, s.findErr
	}
	c, ok := s.coupons[id]
	if !ok {
		return nil, false, nil
	}
	cp := *c
	return &cp, true, nil
}

func (s *fakeStore) Create(_ context.Context, c couponadminsvc.AdminCoupon) (*couponadminsvc.AdminCoupon, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.createErr != nil {
		return nil, s.createErr
	}
	c.ID = s.nextID
	s.nextID++
	s.coupons[c.ID] = &c
	cp := c
	return &cp, nil
}

func (s *fakeStore) Save(_ context.Context, id int64, c couponadminsvc.AdminCoupon) (*couponadminsvc.AdminCoupon, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saveErr != nil {
		return nil, s.saveErr
	}
	cur, ok := s.coupons[id]
	if !ok {
		return nil, couponadminsvc.ErrAdminNotFound
	}
	c.ID = id
	c.Received = cur.Received
	c.Used = cur.Used
	c.CreatedAt = cur.CreatedAt
	s.coupons[id] = &c
	cp := c
	return &cp, nil
}

// Delete implements the atomic Store.Delete contract: existence check
// (ErrAdminNotFound) first, then the coupon_user reference check
// (ErrCouponInUse), then the delete — all under one lock.
func (s *fakeStore) Delete(_ context.Context, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deleteErr != nil {
		return s.deleteErr
	}
	if _, ok := s.coupons[id]; !ok {
		return couponadminsvc.ErrAdminNotFound
	}
	if s.refs[id] > 0 {
		return couponadminsvc.ErrCouponInUse
	}
	delete(s.coupons, id)
	return nil
}

func (s *fakeStore) DeleteMany(_ context.Context, ids []int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, id := range ids {
		if _, ok := s.coupons[id]; !ok {
			continue
		}
		if s.refs[id] > 0 {
			continue // referenced: skip, never orphan
		}
		delete(s.coupons, id)
		n++
	}
	return n, nil
}

func (s *fakeStore) seedCoupon(c couponadminsvc.AdminCoupon) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c.ID == 0 {
		c.ID = s.nextID
		s.nextID++
	}
	s.coupons[c.ID] = &c
}

func (s *fakeStore) seedRef(couponID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refs[couponID]++
}

// failingService returns a fixed error from every method, simulating a storage
// failure for the 500 mapping test.
type failingService struct{ err error }

func (f failingService) List(context.Context, couponadminsvc.ListFilter, int, int) ([]couponadminsvc.AdminCoupon, int, error) {
	return nil, 0, f.err
}
func (f failingService) Detail(context.Context, int64) (*couponadminsvc.AdminCoupon, error) {
	return nil, f.err
}
func (f failingService) Create(context.Context, couponadminsvc.WriteInput) (*couponadminsvc.AdminCoupon, error) {
	return nil, f.err
}
func (f failingService) Update(context.Context, int64, couponadminsvc.WriteInput) (*couponadminsvc.AdminCoupon, error) {
	return nil, f.err
}
func (f failingService) Delete(context.Context, int64) error { return f.err }
func (f failingService) DeleteMany(context.Context, []int64) (int, error) {
	return 0, f.err
}

// ---- helpers ------------------------------------------------------------

var (
	readSet        = permissions.NewSet(couponListAction)
	createSet      = permissions.NewSet(couponCreateAction)
	updateSet      = permissions.NewSet(couponUpdateAction)
	deleteSet      = permissions.NewSet(couponDeleteAction)
	batchDeleteSet = permissions.NewSet(couponBatchDeleteAction)
	allSet         = permissions.NewSet(permissions.Wildcard)
)

func newAPI(seed ...couponadminsvc.AdminCoupon) (*CouponAdminApi, *fakeStore) {
	store := newFakeStore()
	for _, c := range seed {
		store.seedCoupon(c)
	}
	return NewCouponAdminApi(couponadminsvc.NewService(store), fakeActor{id: 1, set: allSet}), store
}

func newRouter(api *CouponAdminApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitCouponAdminRouter(r.Group("/admin"), api)
	return r
}

type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

func do(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

func errData(env envelope) string {
	if env.Data == nil {
		return ""
	}
	s, _ := env.Data["error"].(string)
	return s
}

func seededRow(id int64, name string, status int) couponadminsvc.AdminCoupon {
	return couponadminsvc.AdminCoupon{
		ID: id, Name: name, Type: "amount", Value: "10.00",
		MinPrice: "50.00", Scene: "all", Total: 100, PerUser: 1,
		Status: status, CreatedAt: "2026-12-01 00:00:00",
	}
}

// ---- V37554 · GET /admin/coupons (list) ----------------------------------

func TestListSuccessStructureOrderAndPagination(t *testing.T) {
	api, _ := newAPI(
		seededRow(1, "满减券一", couponadminsvc.StatusEnabled),
		seededRow(2, "满减券二", couponadminsvc.StatusDisabled),
		seededRow(3, "满减券三", couponadminsvc.StatusEnabled),
	)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/coupons", "")
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("status=%d code=%d, want 200/0 (body %s)", w.Code, env.Code, w.Body.String())
	}
	items, ok := env.Data["items"].([]any)
	if !ok || len(items) != 3 {
		t.Fatalf("items = %#v, want 3", env.Data["items"])
	}
	// id desc: 3, 2, 1.
	want := []int64{3, 2, 1}
	for i, id := range want {
		if got := items[i].(map[string]any)["id"].(float64); int64(got) != id {
			t.Fatalf("items[%d].id = %v, want %d (order %v)", i, got, id, want)
		}
	}
	pagination := env.Data["pagination"].(map[string]any)
	if pagination["total"].(float64) != 3 || pagination["total_pages"].(float64) != 1 {
		t.Fatalf("pagination = %#v", pagination)
	}
	// Full v11 format shape on the first item.
	first := items[0].(map[string]any)
	for _, k := range []string{"id", "name", "type", "value", "min_price", "scene", "target", "total", "received", "used", "per_user", "start_at", "end_at", "status", "created_at"} {
		if _, present := first[k]; !present {
			t.Fatalf("list item missing field %q: %#v", k, first)
		}
	}
}

func TestListStatusFilterAndPagination(t *testing.T) {
	api, _ := newAPI(
		seededRow(1, "enabled-1", couponadminsvc.StatusEnabled),
		seededRow(2, "disabled", couponadminsvc.StatusDisabled),
		seededRow(3, "enabled-2", couponadminsvc.StatusEnabled),
	)
	r := newRouter(api)

	_, env := do(t, r, http.MethodGet, "/admin/coupons?status=1", "")
	items := env.Data["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("status=1 items = %#v, want 2", items)
	}
	if env.Data["pagination"].(map[string]any)["total"].(float64) != 2 {
		t.Fatalf("status=1 total = %v, want 2", env.Data["pagination"])
	}

	_, env = do(t, r, http.MethodGet, "/admin/coupons?page=2&per_page=2", "")
	items = env.Data["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"].(float64) != 1 {
		t.Fatalf("page=2 per_page=2 items = %#v, want [id 1]", items)
	}
}

func TestListUnknownQueryKeyRejected(t *testing.T) {
	api, _ := newAPI(seededRow(1, "a", couponadminsvc.StatusEnabled))
	r := newRouter(api)

	for _, q := range []string{"bogus=1", "id=1", "status=1&name=x"} {
		w, env := do(t, r, http.MethodGet, "/admin/coupons?"+q, "")
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("%s: status=%d error=%q, want 422 validation_failed", q, w.Code, errData(env))
		}
	}
}

func TestListInvalidFieldRejected(t *testing.T) {
	api, _ := newAPI(seededRow(1, "a", couponadminsvc.StatusEnabled))
	r := newRouter(api)

	for _, q := range []string{"status=2", "status=abc", "scene=bogus", "type=bogus", "validity=bogus", "page=0", "per_page=101"} {
		w, env := do(t, r, http.MethodGet, "/admin/coupons?"+q, "")
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("%s: status=%d error=%q, want 422 validation_failed", q, w.Code, errData(env))
		}
	}
}

func TestListRequiresReadPermission(t *testing.T) {
	api, _ := newAPI(seededRow(1, "a", couponadminsvc.StatusEnabled))
	api.actor = fakeActor{id: 1, set: createSet} // create only, no read
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/coupons", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

func TestListUnauthenticated(t *testing.T) {
	api, _ := newAPI()
	api.actor = fakeActor{id: 0, set: nil, err: errors.New("no token")}
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/coupons", "")
	if w.Code != http.StatusUnauthorized || errData(env) != "unauthorized" {
		t.Fatalf("status=%d error=%q, want 401 unauthorized", w.Code, errData(env))
	}
}

// ---- V37632 · POST /admin/coupons (create) --------------------------------

func TestCreateSucceeds201(t *testing.T) {
	api, store := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/coupons", `{"name":"满50减10","type":"amount","value":"10.00"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", w.Code, w.Body.String())
	}
	data := env.Data
	if data["id"].(float64) <= 0 || data["name"] != "满50减10" || data["type"] != "amount" || data["value"] != "10.00" {
		t.Fatalf("create response = %#v", data)
	}
	if data["min_price"] != "0.00" || data["scene"] != "all" || data["total"].(float64) != 0 ||
		data["per_user"].(float64) != 1 || data["status"].(float64) != 1 {
		t.Fatalf("create defaults = %#v, want min_price 0.00 / scene all / total 0 / per_user 1 / status 1", data)
	}
	if data["created_at"] == "" {
		t.Fatalf("create created_at empty: %#v", data)
	}
	if len(store.coupons) != 1 {
		t.Fatalf("store rows = %d, want 1", len(store.coupons))
	}
}

func TestCreateExplicitFieldsAndTargetRoundTrip(t *testing.T) {
	api, store := newAPI()
	r := newRouter(api)

	body := `{"name":"折扣券","type":"discount","value":0.9,"min_price":"30.00","scene":"vip","target":{"groups":[3,4],"longs":["month"]},"total":10,"status":0,"start_at":"2026-12-01 00:00:00","end_at":"2026-12-31 23:59:59"}`
	w, env := do(t, r, http.MethodPost, "/admin/coupons", body)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	data := env.Data
	if data["type"] != "discount" || data["value"] != "0.9" || data["scene"] != "vip" ||
		data["min_price"] != "30.00" || data["total"].(float64) != 10 || data["status"].(float64) != 0 {
		t.Fatalf("create explicit = %#v", data)
	}
	// target decoded back to the object shape.
	tgt, ok := data["target"].(map[string]any)
	if !ok {
		t.Fatalf("target = %#v, want object", data["target"])
	}
	if tgt["groups"] == nil || tgt["longs"] == nil {
		t.Fatalf("target groups/longs missing: %#v", tgt)
	}
	if data["start_at"] == nil || data["end_at"] == nil {
		t.Fatalf("start_at/end_at not round-tripped: %#v", data)
	}
	if len(store.coupons) != 1 {
		t.Fatalf("store rows = %d, want 1", len(store.coupons))
	}
}

func TestCreateInvalidInput(t *testing.T) {
	api, store := newAPI()
	r := newRouter(api)

	cases := []string{
		`{}`,                                                                        // missing everything
		`{"type":"amount","value":"10.00"}`,                                         // missing name
		`{"name":"x","value":"10.00"}`,                                              // missing type
		`{"name":"x","type":"amount"}`,                                              // missing value
		`{"name":123,"type":"amount","value":"10.00"}`,                              // name not string
		`{"name":"x","type":1,"value":"10.00"}`,                                     // type not string
		`{"name":"x","type":"amount","value":true}`,                                 // value bool
		`{"name":"x","type":"amount","value":"0.00"}`,                               // amount value zero
		`{"name":"x","type":"discount","value":"1.50"}`,                             // discount value over one
		`{"name":"x","type":"amount","value":"10.00","min_price":"-1.00"}`,          // negative min_price
		`{"name":"x","type":"amount","value":"10.00","total":-1}`,                   // negative total
		`{"name":"x","type":"amount","value":"10.00","status":2}`,                   // status out of range
		`{"name":"x","type":"amount","value":"10.00","per_user":0}`,                 // per_user below 1
		`{"name":"x","type":"amount","value":"10.00","start_at":"not-a-date"}`,      // bad start_at
		`{"name":"x","type":"amount","value":"10.00","scene":"vip","target":"str"}`, // target scalar
	}
	for _, body := range cases {
		w, env := do(t, r, http.MethodPost, "/admin/coupons", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("body %s: status=%d error=%q, want 422 validation_failed", body, w.Code, errData(env))
		}
	}
	if len(store.coupons) != 0 {
		t.Fatalf("rejected creates wrote %d rows, want 0", len(store.coupons))
	}
}

func TestCreateRequiresCreatePermission(t *testing.T) {
	api, _ := newAPI()
	api.actor = fakeActor{id: 1, set: readSet}
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/coupons", `{"name":"x","type":"amount","value":"10.00"}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// ---- V37712 · PUT /admin/coupons/:id (update) -----------------------------

func TestUpdateSucceedsAndPreservesRuntimeCounters(t *testing.T) {
	api, store := newAPI(seededRow(7, "满减券", couponadminsvc.StatusEnabled))
	store.mu.Lock()
	store.coupons[7].Received = 5
	store.coupons[7].Used = 1
	store.mu.Unlock()
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/coupons/7", `{"name":"改名券","type":"discount","value":"0.8"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if env.Data["name"] != "改名券" || env.Data["type"] != "discount" || env.Data["value"] != "0.8" {
		t.Fatalf("update = %#v", env.Data)
	}
	// received/used/created_at are server-maintained and preserved.
	if env.Data["received"].(float64) != 5 || env.Data["used"].(float64) != 1 {
		t.Fatalf("update received=%v used=%v, want 5/1 (preserved)", env.Data["received"], env.Data["used"])
	}
	if env.Data["created_at"] != "2026-12-01 00:00:00" {
		t.Fatalf("update created_at = %v, want immutable", env.Data["created_at"])
	}
}

func TestUpdateInvalidInput(t *testing.T) {
	api, _ := newAPI(seededRow(7, "满减券", couponadminsvc.StatusEnabled))
	r := newRouter(api)

	cases := []string{
		`{}`,                                           // missing everything
		`{"type":"amount","value":"10.00"}`,            // missing name
		`{"name":"x","value":"10.00"}`,                 // missing type
		`{"name":"x","type":"amount"}`,                 // missing value
		`{"name":123,"type":"amount","value":"10.00"}`, // name not string
		`{"name":"x","type":"amount","value":"0.00"}`,  // value zero
	}
	for _, body := range cases {
		w, env := do(t, r, http.MethodPut, "/admin/coupons/7", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("body %s: status=%d error=%q, want 422 validation_failed", body, w.Code, errData(env))
		}
	}
}

func TestUpdateUnknownID(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/coupons/99", `{"name":"x","type":"amount","value":"10.00"}`)
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

func TestUpdateInvalidValuePrecedesExistence(t *testing.T) {
	// v11 order: field validation runs before the service existence check, so
	// an unknown id with an invalid field returns 422, not 404.
	api, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/coupons/99", `{"name":"x","type":"amount","value":"0.00"}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("status=%d error=%q, want 422 validation_failed", w.Code, errData(env))
	}
}

func TestUpdateRequiresUpdatePermission(t *testing.T) {
	api, _ := newAPI(seededRow(7, "满减券", couponadminsvc.StatusEnabled))
	api.actor = fakeActor{id: 1, set: readSet}
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/coupons/7", `{"name":"x","type":"amount","value":"10.00"}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// ---- V37753 · DELETE /admin/coupons/:id (delete) --------------------------

func TestDeleteSucceeds(t *testing.T) {
	api, store := newAPI(seededRow(7, "满减券", couponadminsvc.StatusEnabled))
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/coupons/7", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if len(env.Data) != 0 {
		t.Fatalf("delete data = %#v, want empty object", env.Data)
	}
	if _, found, _ := store.Find(context.Background(), 7); found {
		t.Fatalf("coupon 7 still present after delete")
	}
}

func TestDeleteReferencedRejected(t *testing.T) {
	api, store := newAPI(seededRow(7, "满减券", couponadminsvc.StatusEnabled))
	store.seedRef(7)
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/coupons/7", "")
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "coupon_in_use" {
		t.Fatalf("status=%d error=%q, want 422 coupon_in_use", w.Code, errData(env))
	}
	if _, found, _ := store.Find(context.Background(), 7); !found {
		t.Fatalf("referenced coupon must not be deleted")
	}
}

func TestDeleteNotFound(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/coupons/99", "")
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

func TestDeleteNonNumericID(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/coupons/abc", "")
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errData(env))
	}
}

func TestDeleteRequiresDeletePermission(t *testing.T) {
	api, _ := newAPI(seededRow(7, "满减券", couponadminsvc.StatusEnabled))
	api.actor = fakeActor{id: 1, set: readSet}
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/coupons/7", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// ---- V37666 · DELETE /admin/coupons (batch delete) ------------------------

func TestDeleteManyOnlyDeletesUnreferencedRows(t *testing.T) {
	api, store := newAPI(
		seededRow(1, "a", couponadminsvc.StatusEnabled),
		seededRow(2, "b", couponadminsvc.StatusEnabled),
		seededRow(3, "c", couponadminsvc.StatusEnabled),
	)
	store.seedRef(2) // b is referenced → skipped
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/coupons", `{"ids":[1,2,3,999999]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if env.Data["deleted"].(float64) != 2 {
		t.Fatalf("deleted = %v, want 2 (b referenced skipped, absent ignored)", env.Data["deleted"])
	}
	if _, found, _ := store.Find(context.Background(), 1); found {
		t.Fatalf("coupon 1 should be deleted")
	}
	if _, found, _ := store.Find(context.Background(), 3); found {
		t.Fatalf("coupon 3 should be deleted")
	}
	if _, found, _ := store.Find(context.Background(), 2); !found {
		t.Fatalf("referenced coupon 2 must be retained")
	}
}

func TestDeleteManyDedupes(t *testing.T) {
	api, store := newAPI(seededRow(1, "a", couponadminsvc.StatusEnabled))
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/coupons", `{"ids":[1,1,1]}`)
	if w.Code != http.StatusOK || env.Data["deleted"].(float64) != 1 {
		t.Fatalf("status=%d deleted=%v, want 200/1", w.Code, env.Data["deleted"])
	}
	if _, found, _ := store.Find(context.Background(), 1); found {
		t.Fatalf("coupon 1 should be deleted")
	}
}

func TestDeleteManyInvalidInput(t *testing.T) {
	api, _ := newAPI(seededRow(1, "a", couponadminsvc.StatusEnabled))
	r := newRouter(api)

	cases := []string{
		`{}`,                   // missing ids
		`{"ids":[]}`,           // empty array
		`{"ids":"1"}`,          // not an array
		`{"ids":{"0":1}}`,      // object (is_list fails)
		`{"ids":[0]}`,          // non-positive
		`{"ids":[-1]}`,         // negative
		`{"ids":[1.5]}`,        // non-integer
		`{"ids":["1"]}`,        // string element
		`{"ids":[4294967296]}`, // above uint32 max
	}
	for _, body := range cases {
		w, env := do(t, r, http.MethodDelete, "/admin/coupons", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("body %s: status=%d error=%q, want 422 validation_failed", body, w.Code, errData(env))
		}
	}
}

func TestDeleteManyTooManyIDs(t *testing.T) {
	api, _ := newAPI()
	r := newRouter(api)

	ids := make([]string, 1001)
	for i := range ids {
		ids[i] = "1"
	}
	body := `{"ids":[` + strings.Join(ids, ",") + `]}`
	w, env := do(t, r, http.MethodDelete, "/admin/coupons", body)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("status=%d error=%q, want 422 validation_failed", w.Code, errData(env))
	}
}

func TestDeleteManyRequiresDeletePermission(t *testing.T) {
	api, _ := newAPI(seededRow(1, "a", couponadminsvc.StatusEnabled))
	api.actor = fakeActor{id: 1, set: readSet}
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/coupons", `{"ids":[1]}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// A role holding only the single-delete action (coupon.delete for :id) must
// not authorize the batch endpoint; both are separate (path, method) actions.
func TestDeleteManyRequiresBatchAction(t *testing.T) {
	api, _ := newAPI(seededRow(1, "a", couponadminsvc.StatusEnabled))
	api.actor = fakeActor{id: 1, set: deleteSet} // single :id delete only
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/coupons", `{"ids":[1]}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// ---- error mapping / auth ------------------------------------------------

func TestStorageFailureMapsTo500(t *testing.T) {
	api := NewCouponAdminApi(failingService{err: errors.New("store unavailable")}, fakeActor{id: 1, set: allSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/coupons", "")
	if w.Code != http.StatusInternalServerError || errData(env) != "internal_error" {
		t.Fatalf("status=%d error=%q, want 500 internal_error", w.Code, errData(env))
	}
}

func TestDefaultDenyWithoutActor(t *testing.T) {
	api := NewCouponAdminApi(couponadminsvc.NewService(newFakeStore()), nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/coupons", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}
}

// ---- domain entry --------------------------------------------------------

// TestD18 is the D18 domain entry owned by this package: the HTTP adapter for
// the /admin/coupons route family. It runs the acceptance
// V37554/V37632/V37666/V37712/V37753 from reference/raw/trace.tsv plus the task
// acceptance (valid create 201; field validation 422; batch physical delete
// only deletes rows; no-permission 403; referenced delete rejected 422; unknown
// query key 422), so `go test -run '^TestD18$'` never passes with zero tests.
func TestD18(t *testing.T) {
	t.Run("V37554_list", func(t *testing.T) {
		t.Run("success_structure_order_pagination", TestListSuccessStructureOrderAndPagination)
		t.Run("status_filter_and_pagination", TestListStatusFilterAndPagination)
		t.Run("unknown_query_key_422", TestListUnknownQueryKeyRejected)
		t.Run("invalid_field_422", TestListInvalidFieldRejected)
		t.Run("requires_read_permission_403", TestListRequiresReadPermission)
		t.Run("unauthenticated_401", TestListUnauthenticated)
	})
	t.Run("V37632_create", func(t *testing.T) {
		t.Run("success_201", TestCreateSucceeds201)
		t.Run("explicit_fields_and_target_round_trip", TestCreateExplicitFieldsAndTargetRoundTrip)
		t.Run("invalid_input_422", TestCreateInvalidInput)
		t.Run("requires_create_permission_403", TestCreateRequiresCreatePermission)
	})
	t.Run("V37712_update", func(t *testing.T) {
		t.Run("success_preserves_runtime_counters", TestUpdateSucceedsAndPreservesRuntimeCounters)
		t.Run("invalid_input_422", TestUpdateInvalidInput)
		t.Run("unknown_id_404", TestUpdateUnknownID)
		t.Run("invalid_value_precedes_existence", TestUpdateInvalidValuePrecedesExistence)
		t.Run("requires_update_permission_403", TestUpdateRequiresUpdatePermission)
	})
	t.Run("V37753_delete", func(t *testing.T) {
		t.Run("success_200", TestDeleteSucceeds)
		t.Run("referenced_rejected_422", TestDeleteReferencedRejected)
		t.Run("not_found_404", TestDeleteNotFound)
		t.Run("non_numeric_id_404", TestDeleteNonNumericID)
		t.Run("requires_delete_permission_403", TestDeleteRequiresDeletePermission)
	})
	t.Run("V37666_delete_many", func(t *testing.T) {
		t.Run("only_deletes_unreferenced_rows", TestDeleteManyOnlyDeletesUnreferencedRows)
		t.Run("dedupes", TestDeleteManyDedupes)
		t.Run("invalid_input_422", TestDeleteManyInvalidInput)
		t.Run("too_many_ids_422", TestDeleteManyTooManyIDs)
		t.Run("requires_delete_permission_403", TestDeleteManyRequiresDeletePermission)
		t.Run("requires_batch_action_403", TestDeleteManyRequiresBatchAction)
	})
	t.Run("error_mapping_and_auth", func(t *testing.T) {
		t.Run("storage_failure_500", TestStorageFailureMapsTo500)
		t.Run("default_deny_without_actor_403", TestDefaultDenyWithoutActor)
	})
}
