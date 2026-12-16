package cash

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	cashsvc "github.com/flipped-aurora/gin-vue-admin/server/service/trade/cash"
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

// fakeLedger is a minimal cashsvc.Ledger for the admin flows (only
// SettleFrozen/Unfreeze are exercised; Freeze is an Apply-only path and just
// returns nil). Frozen balances are seeded per pending row so approve/reject/
// delete succeed.
type fakeLedger struct {
	mu            sync.Mutex
	froze         map[int64]int64
	settleErr     error
	unfreezeErr   error
	settleCalls   int
	unfreezeCalls int
}

func (l *fakeLedger) Freeze(_ context.Context, _, _ int64) error { return nil }

func (l *fakeLedger) Unfreeze(_ context.Context, uid, amount int64) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.unfreezeErr != nil {
		return l.unfreezeErr
	}
	l.froze[uid] -= amount
	l.unfreezeCalls++
	return nil
}

func (l *fakeLedger) SettleFrozen(_ context.Context, uid int64, _, _ string, amount int64, _, _ string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.settleErr != nil {
		return l.settleErr
	}
	l.froze[uid] -= amount
	l.settleCalls++
	return nil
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
	readSet   = permissions.NewSet(cashActionList)
	manageSet = permissions.NewSet(cashActionApproveBatch, cashActionApprove, cashActionReject)
	deleteSet = permissions.NewSet(cashActionDelete)
	allSet    = permissions.NewSet(permissions.Wildcard)
)

func newRouter(api *CashApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitCashRouter(r.Group("/admin"), api)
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

func seedCash(id, uid int64, status cashsvc.Status, points int64, bankNo string) cashsvc.Cash {
	return cashsvc.Cash{
		ID:         id,
		UserID:     uid,
		Status:     status,
		Points:     points,
		MoneyCents: points * 10, // ratio 10 -> e.g. 300 points -> "30.00"
		BankName:   "工商银行",
		BankNo:     bankNo,
		PayeeName:  "收款人",
		CreatedAt:  time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC),
	}
}

func newService(t *testing.T, seed ...cashsvc.Cash) (*cashsvc.Service, *cashsvc.MemoryStore, *fakeLedger) {
	t.Helper()
	store := cashsvc.NewMemoryStore(seed...)
	ledger := &fakeLedger{froze: map[int64]int64{}}
	for _, c := range seed {
		if c.Status == cashsvc.StatusPending {
			ledger.froze[c.UserID] += c.Points
		}
	}
	svc := cashsvc.New(store, ledger, cashsvc.ConfigFunc(func(context.Context) (cashsvc.Config, error) {
		return cashsvc.Config{Enabled: true, Ratio: 10, MinPoints: 1}, nil
	}))
	return svc, store, ledger
}

func frozen(t *testing.T, l *fakeLedger, uid int64) int64 {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.froze[uid]
}

// ---- 权限反例（在服务访问前拒绝） -------------------------------------

func TestListRequiresCashRead(t *testing.T) {
	svc, _, _ := newService(t, seedCash(1, 7, cashsvc.StatusPending, 300, "62220001"))
	api := NewCashApi(svc, fakeActor{id: 1, set: manageSet}, nil) // cash.manage only
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/cash", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("expected 403 forbidden, got %d %#v", w.Code, env)
	}
}

func TestUnauthorizedWhenIdentityUnresolved(t *testing.T) {
	svc, _, _ := newService(t)
	api := NewCashApi(svc, fakeActor{err: errors.New("no identity")}, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/cash", "")
	if w.Code != http.StatusUnauthorized || errData(env) != "unauthorized" {
		t.Fatalf("expected 401 unauthorized, got %d %#v", w.Code, env)
	}
}

func TestDefaultDenyWithoutActor(t *testing.T) {
	svc, _, _ := newService(t, seedCash(1, 7, cashsvc.StatusPending, 300, "62220001"))
	api := NewCashApi(svc, nil, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/cash", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("expected 403 forbidden, got %d %#v", w.Code, env)
	}
}

func TestApproveRequiresCashManage(t *testing.T) {
	svc, _, _ := newService(t, seedCash(1, 7, cashsvc.StatusPending, 300, "62220001"))
	api := NewCashApi(svc, fakeActor{id: 1, set: readSet}, nil) // cash.read only
	r := newRouter(api)

	for _, path := range []string{"/admin/cash/approve", "/admin/cash/1/approve", "/admin/cash/1/reject"} {
		w, env := do(t, r, http.MethodPost, path, `{"ids":[1]}`)
		if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
			t.Fatalf("path %q: expected 403 forbidden, got %d %#v", path, w.Code, env)
		}
	}
}

func TestDeleteRequiresCashDelete(t *testing.T) {
	svc, _, _ := newService(t, seedCash(1, 7, cashsvc.StatusPending, 300, "62220001"))
	api := NewCashApi(svc, fakeActor{id: 1, set: manageSet}, nil) // cash.manage only
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/cash", `{"ids":[1]}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("expected 403 forbidden, got %d %#v", w.Code, env)
	}
}

// ---- GET /admin/cash（V38686） -----------------------------------------

func TestListFiltersAndPagination(t *testing.T) {
	svc, _, _ := newService(t,
		seedCash(1, 7, cashsvc.StatusPending, 300, "62220001"),
		seedCash(2, 7, cashsvc.StatusPaid, 500, "62220002"),
		seedCash(3, 8, cashsvc.StatusPending, 700, "63330001"),
	)
	api := NewCashApi(svc, fakeActor{id: 1, set: readSet}, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/cash?status=0", "")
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
	if first["audited_by"] != float64(0) {
		t.Fatalf("admin list must expose audited_by, got %#v", first["audited_by"])
	}
	if first["audited_at"] != nil {
		t.Fatalf("pending audited_at must be null, got %#v", first["audited_at"])
	}
	if first["money"] != "70.00" {
		t.Fatalf("money = %#v, want %q", first["money"], "70.00")
	}
	if first["created_at"] != "2026-12-15 10:00:00" {
		t.Fatalf("created_at = %#v, want v11 datetime string", first["created_at"])
	}
	pag := env.Data["pagination"].(map[string]any)
	if pag["page"] != float64(1) || pag["per_page"] != float64(20) || pag["total"] != float64(2) || pag["total_pages"] != float64(1) {
		t.Fatalf("pagination = %#v, want page 1 per_page 20 total 2 total_pages 1", pag)
	}

	// user_id filter
	_, env = do(t, r, http.MethodGet, "/admin/cash?user_id=8", "")
	if items, _ := env.Data["items"].([]any); len(items) != 1 || items[0].(map[string]any)["user_id"] != float64(8) {
		t.Fatalf("user_id filter items = %#v, want 1 row for user 8", env.Data["items"])
	}

	// keyword filter (bank_no substring)
	_, env = do(t, r, http.MethodGet, "/admin/cash?keyword=6333", "")
	if items, _ := env.Data["items"].([]any); len(items) != 1 || items[0].(map[string]any)["bank_no"] != "63330001" {
		t.Fatalf("keyword filter items = %#v, want 1 row bank_no=63330001", env.Data["items"])
	}
}

func TestListAllowsLargePage(t *testing.T) {
	// v11 AdminCashListValidate has no page upper bound (page => integer|egt:1);
	// a page above the push-queue slice's 1e9 cap must still be accepted here.
	svc, _, _ := newService(t)
	api := NewCashApi(svc, fakeActor{id: 1, set: readSet}, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/cash?page=1000000001", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for large page, got %d %#v", w.Code, env)
	}
}

func TestListAttachesUserName(t *testing.T) {
	svc, _, _ := newService(t,
		seedCash(1, 7, cashsvc.StatusPending, 300, "62220001"),
		seedCash(2, 99, cashsvc.StatusPending, 400, "62220002"),
	)
	api := NewCashApi(svc, fakeActor{id: 1, set: readSet}, fakeNames{7: "张三", 99: "李四"})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/cash", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	items := env.Data["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items = %#v, want 2", env.Data["items"])
	}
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
	svc, _, _ := newService(t)
	api := NewCashApi(svc, fakeActor{id: 1, set: readSet}, nil)
	r := newRouter(api)

	w, _ := do(t, r, http.MethodGet, "/admin/cash", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Fatalf("empty items must serialize as [], got %s", w.Body.String())
	}
}

func TestListRejectsUnknownKey(t *testing.T) {
	svc, _, _ := newService(t)
	api := NewCashApi(svc, fakeActor{id: 1, set: readSet}, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/cash?foo=1", "")
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("expected 422 validation_failed, got %d %#v", w.Code, env)
	}
}

func TestListRejectsInvalidValues(t *testing.T) {
	svc, _, _ := newService(t)
	api := NewCashApi(svc, fakeActor{id: 1, set: readSet}, nil)
	r := newRouter(api)

	for _, q := range []string{
		"?status=4",
		"?status=abc",
		"?status=",
		"?user_id=0",
		"?user_id=-1",
		"?page=0",
		"?page=abc",
		"?per_page=0",
		"?per_page=101",
		"?keyword=" + strings.Repeat("长", 51),
	} {
		w, env := do(t, r, http.MethodGet, "/admin/cash"+q, "")
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("query %q: expected 422 validation_failed, got %d %#v", q, w.Code, env)
		}
	}
}

// ---- DELETE /admin/cash（V38739） ---------------------------------------

func TestDeleteByIds(t *testing.T) {
	svc, store, ledger := newService(t,
		seedCash(1, 7, cashsvc.StatusPaid, 300, "n1"),
		seedCash(2, 7, cashsvc.StatusPending, 400, "n2"),
		seedCash(3, 8, cashsvc.StatusPending, 500, "n3"),
	)
	api := NewCashApi(svc, fakeActor{id: 1, set: deleteSet}, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/cash", `{"ids":[1,2,999]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Data["deleted"] != float64(2) {
		t.Fatalf("deleted = %#v, want 2 (id1 paid + id2 pending; 999 missing)", env.Data["deleted"])
	}
	// only the still-pending id2 returned frozen points; id1 (paid) did not.
	if ledger.unfreezeCalls != 1 {
		t.Fatalf("unfreezeCalls = %d, want 1", ledger.unfreezeCalls)
	}
	for _, id := range []int64{1, 2} {
		if _, found, _ := store.Find(context.Background(), id); found {
			t.Fatalf("row %d still present after delete", id)
		}
	}
	if _, found, _ := store.Find(context.Background(), 3); !found {
		t.Fatal("row 3 must be untouched")
	}
}

func TestDeleteAll(t *testing.T) {
	svc, store, _ := newService(t,
		seedCash(1, 7, cashsvc.StatusPending, 300, "n1"),
		seedCash(2, 8, cashsvc.StatusPaid, 400, "n2"),
	)
	api := NewCashApi(svc, fakeActor{id: 1, set: deleteSet}, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/cash", `{"all":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Data["deleted"] != float64(2) {
		t.Fatalf("deleted = %#v, want 2", env.Data["deleted"])
	}
	for _, id := range []int64{1, 2} {
		if _, found, _ := store.Find(context.Background(), id); found {
			t.Fatalf("row %d still present after delete all", id)
		}
	}
}

func TestDeleteRejectsInvalidTarget(t *testing.T) {
	svc, store, _ := newService(t, seedCash(1, 7, cashsvc.StatusPending, 300, "n1"))
	api := NewCashApi(svc, fakeActor{id: 1, set: deleteSet}, nil)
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
		w, env := do(t, r, http.MethodDelete, "/admin/cash", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("body %q: expected 422 validation_failed, got %d %#v", body, w.Code, env)
		}
	}
	if _, found, _ := store.Find(context.Background(), 1); !found {
		t.Fatal("invalid delete must not remove rows")
	}
}

// ---- POST /admin/cash/approve（V38790） ---------------------------------

func TestApproveBatchPartialSuccess(t *testing.T) {
	svc, _, ledger := newService(t,
		seedCash(1, 7, cashsvc.StatusPending, 300, "n1"),
		seedCash(2, 7, cashsvc.StatusPending, 300, "n2"),
		seedCash(3, 7, cashsvc.StatusPending, 300, "n3"),
	)
	// settle id1 first, so the batch sees it as non-pending.
	if _, err := svc.Approve(context.Background(), 1, 1); err != nil {
		t.Fatalf("pre-approve err = %v", err)
	}
	api := NewCashApi(svc, fakeActor{id: 1, set: manageSet}, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/cash/approve", `{"ids":[1,2,3,999]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	approved := env.Data["approved"].([]any)
	skipped := env.Data["skipped"].([]any)
	if len(approved) != 2 || len(skipped) != 2 {
		t.Fatalf("approved/skipped = %#v/%#v, want 2/2", approved, skipped)
	}
	if approved[0] != float64(2) || approved[1] != float64(3) {
		t.Fatalf("approved = %#v, want [2 3]", approved)
	}
	if skipped[0] != float64(1) || skipped[1] != float64(999) {
		t.Fatalf("skipped = %#v, want [1 999]", skipped)
	}
	// 1 (pre) + 2 + 3 = 3 settlements, no double settlement of id1.
	if ledger.settleCalls != 3 {
		t.Fatalf("settleCalls = %d, want 3", ledger.settleCalls)
	}
}

func TestApproveBatchEmptySideSerializesArray(t *testing.T) {
	svc, _, _ := newService(t,
		seedCash(1, 7, cashsvc.StatusPending, 300, "n1"),
		seedCash(2, 7, cashsvc.StatusPending, 300, "n2"),
	)
	api := NewCashApi(svc, fakeActor{id: 1, set: manageSet}, nil)
	r := newRouter(api)

	// all approved -> skipped must be [] (never null).
	w, _ := do(t, r, http.MethodPost, "/admin/cash/approve", `{"ids":[1,2]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), `"skipped":[]`) {
		t.Fatalf("all-approved skipped must serialize as [], got %s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), `"skipped":null`) {
		t.Fatalf("skipped must not be null, got %s", w.Body.String())
	}

	// all skipped -> approved must be [] (never null).
	w2, _ := do(t, r, http.MethodPost, "/admin/cash/approve", `{"ids":[1,2]}`)
	if w2.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w2.Code)
	}
	if !strings.Contains(w2.Body.String(), `"approved":[]`) {
		t.Fatalf("all-skipped approved must serialize as [], got %s", w2.Body.String())
	}
}

func TestApproveBatchRejectsInvalidIds(t *testing.T) {
	svc, _, ledger := newService(t, seedCash(1, 7, cashsvc.StatusPending, 300, "n1"))
	api := NewCashApi(svc, fakeActor{id: 1, set: manageSet}, nil)
	r := newRouter(api)

	for _, body := range []string{
		`{}`,
		`{"ids":[]}`,
		`{"ids":[0]}`,
		`{"ids":[-1]}`,
		`{"ids":["1"]}`,
		`{"ids":{}}`,
		`{"ids":[1],"foo":1}`,
		`{"all":true}`,
		`{`,
	} {
		w, env := do(t, r, http.MethodPost, "/admin/cash/approve", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("body %q: expected 422 validation_failed, got %d %#v", body, w.Code, env)
		}
	}
	if ledger.settleCalls != 0 {
		t.Fatalf("invalid batch must not settle, settleCalls = %d", ledger.settleCalls)
	}
}

// ---- POST /admin/cash/{id}/approve（V38844） ----------------------------

func TestApproveSingleSucceeds(t *testing.T) {
	svc, _, ledger := newService(t, seedCash(5, 7, cashsvc.StatusPending, 300, "n1"))
	api := NewCashApi(svc, fakeActor{id: 42, set: manageSet}, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/cash/5/approve", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Data["status"] != float64(1) || env.Data["audited_by"] != float64(42) {
		t.Fatalf("status/audited_by = %#v/%#v, want 1/42", env.Data["status"], env.Data["audited_by"])
	}
	if env.Data["audited_at"] == nil {
		t.Fatal("audited_at must be set on approve")
	}
	if env.Data["id"] != float64(5) {
		t.Fatalf("id = %#v, want 5", env.Data["id"])
	}
	if ledger.settleCalls != 1 || ledger.unfreezeCalls != 0 {
		t.Fatalf("settle/unfreeze = %d/%d, want 1/0", ledger.settleCalls, ledger.unfreezeCalls)
	}
}

func TestApproveSingleNotFound(t *testing.T) {
	svc, _, _ := newService(t)
	api := NewCashApi(svc, fakeActor{id: 1, set: manageSet}, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/cash/999/approve", "")
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("expected 404 not_found, got %d %#v", w.Code, env)
	}
}

func TestApproveSingleNotPending(t *testing.T) {
	svc, _, ledger := newService(t, seedCash(5, 7, cashsvc.StatusPaid, 300, "n1"))
	api := NewCashApi(svc, fakeActor{id: 1, set: manageSet}, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/cash/5/approve", "")
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "cash_not_pending" {
		t.Fatalf("expected 422 cash_not_pending, got %d %#v", w.Code, env)
	}
	if ledger.settleCalls != 0 {
		t.Fatalf("non-pending approve must not re-settle, settleCalls = %d", ledger.settleCalls)
	}
}

func TestApproveSingleZeroIDIsNotFound(t *testing.T) {
	svc, _, _ := newService(t, seedCash(1, 7, cashsvc.StatusPending, 300, "n1"))
	api := NewCashApi(svc, fakeActor{id: 1, set: manageSet}, nil)
	r := newRouter(api)

	// v11 route pattern \d+ matches 0; the service maps a missing row to 404.
	w, env := do(t, r, http.MethodPost, "/admin/cash/0/approve", "")
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("expected 404 not_found for id=0, got %d %#v", w.Code, env)
	}

	w2, env2 := do(t, r, http.MethodPost, "/admin/cash/abc/approve", "")
	if w2.Code != http.StatusNotFound || errData(env2) != "not_found" {
		t.Fatalf("expected 404 not_found for non-numeric id, got %d %#v", w2.Code, env2)
	}
}

// ---- POST /admin/cash/{id}/reject（V38885） -----------------------------

func TestRejectSingleSucceeds(t *testing.T) {
	svc, _, ledger := newService(t, seedCash(5, 7, cashsvc.StatusPending, 300, "n1"))
	api := NewCashApi(svc, fakeActor{id: 42, set: manageSet}, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/cash/5/reject", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Data["status"] != float64(2) || env.Data["audited_by"] != float64(42) {
		t.Fatalf("status/audited_by = %#v/%#v, want 2/42", env.Data["status"], env.Data["audited_by"])
	}
	if ledger.unfreezeCalls != 1 || ledger.settleCalls != 0 {
		t.Fatalf("unfreeze/settle = %d/%d, want 1/0 (reject returns points, no ledger row)", ledger.unfreezeCalls, ledger.settleCalls)
	}
	if frozen(t, ledger, 7) != 0 {
		t.Fatalf("frozen = %d, want 0 after reject", frozen(t, ledger, 7))
	}
}

func TestRejectSingleNotFoundAndNotPending(t *testing.T) {
	svc, _, _ := newService(t, seedCash(5, 7, cashsvc.StatusRejected, 300, "n1"))
	api := NewCashApi(svc, fakeActor{id: 1, set: manageSet}, nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/cash/999/reject", "")
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("missing id: expected 404 not_found, got %d %#v", w.Code, env)
	}

	w2, env2 := do(t, r, http.MethodPost, "/admin/cash/5/reject", "")
	if w2.Code != http.StatusUnprocessableEntity || errData(env2) != "cash_not_pending" {
		t.Fatalf("already-rejected: expected 422 cash_not_pending, got %d %#v", w2.Code, env2)
	}
}

// ---- 通配权限 -------------------------------------

func TestWildcardAuthorizesEverything(t *testing.T) {
	svc, _, _ := newService(t, seedCash(1, 7, cashsvc.StatusPending, 300, "n1"))
	api := NewCashApi(svc, fakeActor{id: 1, set: allSet}, nil)
	r := newRouter(api)

	if w, _ := do(t, r, http.MethodGet, "/admin/cash", ""); w.Code != http.StatusOK {
		t.Fatalf("wildcard list: expected 200, got %d", w.Code)
	}
	if w, _ := do(t, r, http.MethodPost, "/admin/cash/1/approve", ""); w.Code != http.StatusOK {
		t.Fatalf("wildcard approve: expected 200, got %d", w.Code)
	}
	if w, _ := do(t, r, http.MethodDelete, "/admin/cash", `{"ids":[1]}`); w.Code != http.StatusOK {
		t.Fatalf("wildcard delete: expected 200, got %d", w.Code)
	}
}
