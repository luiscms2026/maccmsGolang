package orders

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/orderadmin"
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

// fakeNames is a synthetic UserNameResolver.
type fakeNames map[int64]string

func (f fakeNames) ResolveNames(_ context.Context, ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	for _, id := range ids {
		if name, ok := f[id]; ok {
			out[id] = name
		}
	}
	return out, nil
}

// ---- helpers ------------------------------------------------------------

var (
	readSet   = permissions.NewSet(orderActionList, orderActionDetail)
	deleteSet = permissions.NewSet(orderActionDelete)
	allSet    = permissions.NewSet(permissions.Wildcard)
)

func newRouter(api *OrdersApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitOrdersRouter(r.Group("/admin"), api)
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

func seedOrder(id, uid int64, status int8, code, payType, price string, points int64, createdAt time.Time) orderadmin.Order {
	return orderadmin.Order{
		ID: id, UserID: uid, Status: status, Code: code, PayType: payType,
		Price: price, Points: points, CreatedAt: createdAt,
	}
}

func newService(seed ...orderadmin.Order) *orderadmin.Service {
	store := orderadmin.NewMemoryStore()
	for _, o := range seed {
		store.Seed(o)
	}
	return orderadmin.New(store)
}

func day(d int) time.Time {
	return time.Date(2026, 12, d, 12, 0, 0, 0, time.UTC)
}

// ---- 权限反例（在服务访问前拒绝） -------------------------------------

func TestListRequiresOrderRead(t *testing.T) {
	svc := newService(seedOrder(1, 7, 0, "PAY1", "alipay", "10.00", 1000, day(15)))
	api := NewOrdersApi(svc, fakeActor{id: 1, set: deleteSet}, nil) // order.delete only
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/orders", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("expected 403 forbidden, got %d %#v", w.Code, env)
	}
}

func TestDetailRequiresOrderRead(t *testing.T) {
	svc := newService(seedOrder(1, 7, 0, "PAY1", "alipay", "10.00", 1000, day(15)))
	api := NewOrdersApi(svc, fakeActor{id: 1, set: deleteSet}, nil) // order.delete only
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/orders/1", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("expected 403 forbidden, got %d %#v", w.Code, env)
	}
}

func TestDeleteRequiresOrderDelete(t *testing.T) {
	svc := newService(seedOrder(1, 7, 0, "PAY1", "alipay", "10.00", 1000, day(15)))
	api := NewOrdersApi(svc, fakeActor{id: 1, set: readSet}, nil) // order.read only
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/orders", `{"ids":[1]}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("expected 403 forbidden, got %d %#v", w.Code, env)
	}
}

func TestUnauthorizedWhenIdentityUnresolved(t *testing.T) {
	svc := newService()
	api := NewOrdersApi(svc, fakeActor{err: errors.New("no identity")}, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/orders", "")
	if w.Code != http.StatusUnauthorized || errData(env) != "unauthorized" {
		t.Fatalf("expected 401 unauthorized, got %d %#v", w.Code, env)
	}
}

func TestDefaultDenyWithoutActor(t *testing.T) {
	svc := newService(seedOrder(1, 7, 0, "PAY1", "alipay", "10.00", 1000, day(15)))
	api := NewOrdersApi(svc, nil, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/orders", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("expected 403 forbidden, got %d %#v", w.Code, env)
	}
}

// ---- GET /admin/orders（V38925） ----------------------------------------

func TestListFiltersAndPagination(t *testing.T) {
	svc := newService(
		seedOrder(1, 7, orderadmin.StatusPending, "PAY202612151200001", "alipay", "10.00", 1000, day(14)),
		seedOrder(2, 7, orderadmin.StatusPaid, "PAY202612151200002", "alipay", "10.50", 1050, day(15)),
		seedOrder(3, 8, orderadmin.StatusPending, "PAY202612161200003", "weixin", "8.00", 800, day(16)),
	)
	api := NewOrdersApi(svc, fakeActor{id: 1, set: readSet}, nil)
	r := newRouter(api)

	// status filter + id DESC.
	w, env := do(t, r, http.MethodGet, "/admin/orders?status=0", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	items, ok := env.Data["items"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("items = %#v, want 2 pending rows", env.Data["items"])
	}
	first := items[0].(map[string]any)
	if first["id"] != float64(3) {
		t.Fatalf("items[0].id = %#v, want 3 (id DESC)", first["id"])
	}
	if first["code"] != "PAY202612161200003" {
		t.Fatalf("items[0].code = %#v", first["code"])
	}
	if first["price"] != float64(8) {
		t.Fatalf("items[0].price = %#v, want 8 (YuanAmount::normalize of 8.00)", first["price"])
	}
	if first["created_at"] != "2026-12-16 12:00:00" {
		t.Fatalf("items[0].created_at = %#v, want v11 datetime string", first["created_at"])
	}
	if first["paid_at"] != nil {
		t.Fatalf("pending paid_at must be null, got %#v", first["paid_at"])
	}
	pag := env.Data["pagination"].(map[string]any)
	if pag["page"] != float64(1) || pag["per_page"] != float64(20) || pag["total"] != float64(2) || pag["total_pages"] != float64(1) {
		t.Fatalf("pagination = %#v, want page 1 per_page 20 total 2 total_pages 1", pag)
	}

	// code keyword (fuzzy substring) filter.
	_, env = do(t, r, http.MethodGet, "/admin/orders?code=1215", "")
	if items, _ := env.Data["items"].([]any); len(items) != 2 {
		t.Fatalf("code filter items = %#v, want 2 rows containing 1215", env.Data["items"])
	}

	// user_id filter.
	_, env = do(t, r, http.MethodGet, "/admin/orders?user_id=8", "")
	if items, _ := env.Data["items"].([]any); len(items) != 1 || items[0].(map[string]any)["user_id"] != float64(8) {
		t.Fatalf("user_id filter items = %#v, want 1 row for user 8", env.Data["items"])
	}

	// date range filter (inclusive of both boundary days).
	_, env = do(t, r, http.MethodGet, "/admin/orders?start_date=2026-12-15&end_date=2026-12-15", "")
	if items, _ := env.Data["items"].([]any); len(items) != 1 || items[0].(map[string]any)["id"] != float64(2) {
		t.Fatalf("date filter items = %#v, want 1 row (id 2 on 2026-12-15)", env.Data["items"])
	}

	// fractional price renders as float (10.5).
	_, env = do(t, r, http.MethodGet, "/admin/orders?status=1", "")
	if items, _ := env.Data["items"].([]any); len(items) != 1 || items[0].(map[string]any)["price"] != 10.5 {
		t.Fatalf("status=1 price = %#v, want 10.5", env.Data["items"])
	}
}

func TestListPagination(t *testing.T) {
	svc := newService(
		seedOrder(1, 7, 0, "PAY1", "alipay", "10.00", 1000, day(15)),
		seedOrder(2, 7, 0, "PAY2", "alipay", "10.00", 1000, day(15)),
		seedOrder(3, 7, 0, "PAY3", "alipay", "10.00", 1000, day(15)),
	)
	api := NewOrdersApi(svc, fakeActor{id: 1, set: readSet}, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/orders?page=2&per_page=2", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	items := env.Data["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"] != float64(1) {
		t.Fatalf("page2 items = %#v, want [1]", env.Data["items"])
	}
	pag := env.Data["pagination"].(map[string]any)
	if pag["total"] != float64(3) || pag["total_pages"] != float64(2) {
		t.Fatalf("pagination = %#v, want total 3 total_pages 2", pag)
	}
}

func TestListAttachesUserName(t *testing.T) {
	svc := newService(
		seedOrder(1, 7, 0, "PAY1", "alipay", "10.00", 1000, day(15)),
		seedOrder(2, 99, 0, "PAY2", "alipay", "10.00", 1000, day(15)),
	)
	api := NewOrdersApi(svc, fakeActor{id: 1, set: readSet}, fakeNames{7: "张三", 99: "李四"})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/orders", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	items := env.Data["items"].([]any)
	got := map[float64]string{}
	for _, it := range items {
		m := it.(map[string]any)
		got[m["id"].(float64)] = m["user_name"].(string)
	}
	if got[1] != "张三" || got[2] != "李四" {
		t.Fatalf("user_name = %#v, want {1:张三, 2:李四}", got)
	}
}

func TestListEmptyItemsIsArray(t *testing.T) {
	svc := newService()
	api := NewOrdersApi(svc, fakeActor{id: 1, set: readSet}, nil)
	r := newRouter(api)

	w, _ := do(t, r, http.MethodGet, "/admin/orders", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Fatalf("empty items must serialize as [], got %s", w.Body.String())
	}
}

func TestListRejectsUnknownKey(t *testing.T) {
	svc := newService()
	api := NewOrdersApi(svc, fakeActor{id: 1, set: readSet}, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/orders?foo=1", "")
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("expected 422 validation_failed, got %d %#v", w.Code, env)
	}
}

func TestListRejectsInvalidValues(t *testing.T) {
	svc := newService()
	api := NewOrdersApi(svc, fakeActor{id: 1, set: readSet}, nil)
	r := newRouter(api)

	for _, q := range []string{
		"?status=3",
		"?status=abc",
		"?status=",
		"?user_id=0",
		"?user_id=-1",
		"?user_id=abc",
		"?page=0",
		"?page=abc",
		"?per_page=0",
		"?per_page=101",
		"?code=" + strings.Repeat("a", 31),
		"?pay_type=" + strings.Repeat("p", 21),
		// only one of start_date/end_date, or end before start (service-level
		// 422 mapping).
		"?start_date=2026-12-15",
		"?end_date=2026-12-15",
		"?start_date=2026-12-16&end_date=2026-12-15",
		"?start_date=12/15/2026&end_date=12/16/2026",
	} {
		w, env := do(t, r, http.MethodGet, "/admin/orders"+q, "")
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("query %q: expected 422 validation_failed, got %d %#v", q, w.Code, env)
		}
	}
}

// ---- GET /admin/orders/{id}（V39040） -----------------------------------

func TestDetailSucceeds(t *testing.T) {
	paid := time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC)
	svc := newService(orderadmin.Order{
		ID: 5, UserID: 7, Status: orderadmin.StatusPaid, Code: "PAY1", Price: "10.50",
		Points: 1050, PayType: "alipay", PaidAt: &paid,
		CreatedAt: day(15),
	})
	api := NewOrdersApi(svc, fakeActor{id: 1, set: readSet}, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/orders/5", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Data["id"] != float64(5) || env.Data["user_id"] != float64(7) {
		t.Fatalf("id/user_id = %#v/%#v, want 5/7", env.Data["id"], env.Data["user_id"])
	}
	if env.Data["code"] != "PAY1" || env.Data["pay_type"] != "alipay" {
		t.Fatalf("code/pay_type = %#v/%#v", env.Data["code"], env.Data["pay_type"])
	}
	if env.Data["price"] != 10.5 {
		t.Fatalf("price = %#v, want 10.5 (fractional yuan float)", env.Data["price"])
	}
	if env.Data["points"] != float64(1050) || env.Data["status"] != float64(1) {
		t.Fatalf("points/status = %#v/%#v, want 1050/1", env.Data["points"], env.Data["status"])
	}
	if env.Data["paid_at"] != "2026-12-15 13:00:00" {
		t.Fatalf("paid_at = %#v, want v11 datetime string", env.Data["paid_at"])
	}
	if env.Data["created_at"] != "2026-12-15 12:00:00" {
		t.Fatalf("created_at = %#v, want v11 datetime string", env.Data["created_at"])
	}
	// v11 formatOrder does not expose remarks/user_name on the detail.
	if _, has := env.Data["remarks"]; has {
		t.Fatalf("detail must not expose remarks, got %#v", env.Data["remarks"])
	}
	if _, has := env.Data["user_name"]; has {
		t.Fatalf("detail must not expose user_name, got %#v", env.Data["user_name"])
	}
}

func TestDetailPendingPaidAtNull(t *testing.T) {
	svc := newService(seedOrder(5, 7, orderadmin.StatusPending, "PAY1", "alipay", "10.00", 1000, day(15)))
	api := NewOrdersApi(svc, fakeActor{id: 1, set: readSet}, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/orders/5", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if env.Data["paid_at"] != nil {
		t.Fatalf("pending paid_at must be null, got %#v", env.Data["paid_at"])
	}
	if env.Data["price"] != float64(10) {
		t.Fatalf("price = %#v, want 10 (whole yuan int)", env.Data["price"])
	}
}

func TestDetailNotFound(t *testing.T) {
	svc := newService()
	api := NewOrdersApi(svc, fakeActor{id: 1, set: readSet}, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/orders/999", "")
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("expected 404 not_found, got %d %#v", w.Code, env)
	}

	// id=0 matches v11 \d+ and reaches the service -> 404.
	w2, env2 := do(t, r, http.MethodGet, "/admin/orders/0", "")
	if w2.Code != http.StatusNotFound || errData(env2) != "not_found" {
		t.Fatalf("id=0: expected 404 not_found, got %d %#v", w2.Code, env2)
	}

	// non-numeric id does not match the route -> 404.
	w3, env3 := do(t, r, http.MethodGet, "/admin/orders/abc", "")
	if w3.Code != http.StatusNotFound || errData(env3) != "not_found" {
		t.Fatalf("id=abc: expected 404 not_found, got %d %#v", w3.Code, env3)
	}
}

// ---- DELETE /admin/orders（V38990） -------------------------------------

func TestDeleteByIdsPartialSuccess(t *testing.T) {
	store := orderadmin.NewMemoryStore()
	for _, o := range []orderadmin.Order{
		seedOrder(1, 7, orderadmin.StatusPending, "PAY1", "alipay", "10.00", 1000, day(15)),
		seedOrder(2, 7, orderadmin.StatusPaid, "PAY2", "alipay", "10.00", 1000, day(15)),
		seedOrder(3, 8, orderadmin.StatusCanceled, "PAY3", "weixin", "10.00", 1000, day(15)),
	} {
		store.Seed(o)
	}
	svc := orderadmin.New(store)
	api := NewOrdersApi(svc, fakeActor{id: 1, set: deleteSet}, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/orders", `{"ids":[1,2,999,1]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Data["deleted"] != float64(2) {
		t.Fatalf("deleted = %#v, want 2 (id1+id2 deleted; 999 missing; 1 de-duplicated)", env.Data["deleted"])
	}
	for _, id := range []int64{1, 2} {
		if _, found, _ := store.FindAdmin(context.Background(), id); found {
			t.Fatalf("row %d still present after delete", id)
		}
	}
	if _, found, _ := store.FindAdmin(context.Background(), 3); !found {
		t.Fatal("row 3 must be untouched")
	}
}

func TestDeleteAll(t *testing.T) {
	store := orderadmin.NewMemoryStore()
	for _, o := range []orderadmin.Order{
		seedOrder(1, 7, orderadmin.StatusPending, "PAY1", "alipay", "10.00", 1000, day(15)),
		seedOrder(2, 8, orderadmin.StatusPaid, "PAY2", "alipay", "10.00", 1000, day(15)),
	} {
		store.Seed(o)
	}
	svc := orderadmin.New(store)
	api := NewOrdersApi(svc, fakeActor{id: 1, set: deleteSet}, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/orders", `{"all":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Data["deleted"] != float64(2) {
		t.Fatalf("deleted = %#v, want 2", env.Data["deleted"])
	}
	for _, id := range []int64{1, 2} {
		if _, found, _ := store.FindAdmin(context.Background(), id); found {
			t.Fatalf("row %d still present after delete all", id)
		}
	}
}

func TestDeleteRejectsInvalidTarget(t *testing.T) {
	store := orderadmin.NewMemoryStore()
	store.Seed(seedOrder(1, 7, orderadmin.StatusPending, "PAY1", "alipay", "10.00", 1000, day(15)))
	svc := orderadmin.New(store)
	api := NewOrdersApi(svc, fakeActor{id: 1, set: deleteSet}, nil)
	r := newRouter(api)

	for _, body := range []string{
		`{}`,                     // neither ids nor all
		`{"ids":[1],"all":true}`, // both
		`{"all":false}`,          // all not true
		`{"all":1}`,              // all not boolean true
		`{"ids":[]}`,             // empty ids
		`{"ids":[0]}`,            // non-positive id
		`{"ids":[-1]}`,           // negative id
		`{"ids":["1"]}`,          // string id
		`{"ids":[1.5]}`,          // non-integer id
		`{"ids":{}}`,             // object not list
		`{"ids":[1],"foo":1}`,    // unknown key
		`{`,                      // not json
	} {
		w, env := do(t, r, http.MethodDelete, "/admin/orders", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("body %q: expected 422 validation_failed, got %d %#v", body, w.Code, env)
		}
	}
	if _, found, _ := store.FindAdmin(context.Background(), 1); !found {
		t.Fatal("invalid delete must not remove rows")
	}
}

// ---- 通配权限 -----------------------------------------------------------

func TestWildcardAuthorizesEverything(t *testing.T) {
	svc := newService(seedOrder(1, 7, 0, "PAY1", "alipay", "10.00", 1000, day(15)))
	api := NewOrdersApi(svc, fakeActor{id: 1, set: allSet}, nil)
	r := newRouter(api)

	if w, _ := do(t, r, http.MethodGet, "/admin/orders", ""); w.Code != http.StatusOK {
		t.Fatalf("wildcard list: expected 200, got %d", w.Code)
	}
	if w, _ := do(t, r, http.MethodGet, "/admin/orders/1", ""); w.Code != http.StatusOK {
		t.Fatalf("wildcard detail: expected 200, got %d", w.Code)
	}
	if w, _ := do(t, r, http.MethodDelete, "/admin/orders", `{"ids":[1]}`); w.Code != http.StatusOK {
		t.Fatalf("wildcard delete: expected 200, got %d", w.Code)
	}
}

// ---- price normalization ------------------------------------------------

func TestNormalizePrice(t *testing.T) {
	cases := []struct {
		in   string
		want any
	}{
		{"10.00", int64(10)},
		{"10.50", 10.5},
		{"8.00", int64(8)},
		{"0.00", int64(0)},
		{"10.05", 10.05},
	}
	for _, c := range cases {
		got := normalizePrice(c.in)
		if got != c.want {
			t.Fatalf("normalizePrice(%q) = %v (%T), want %v (%T)", c.in, got, got, c.want, c.want)
		}
	}
}
