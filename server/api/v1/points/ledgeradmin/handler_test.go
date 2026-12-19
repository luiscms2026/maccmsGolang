package ledgeradmin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	ledgersvc "github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	ledgeradminsvc "github.com/flipped-aurora/gin-vue-admin/server/service/points/ledgeradmin"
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

// allowAuthorizer grants every ledgeradmin permission (the service-layer
// Authorizer; the handler's coarse permission check is a separate boundary).
type allowAuthorizer struct{}

func (allowAuthorizer) Assert(_ context.Context, _ ledgeradminsvc.Permission) error {
	return nil
}

// failLimiter always rejects, simulating an over-limit admin-adjust operator.
type failLimiter struct{}

func (failLimiter) Assert(_, _ string, _, _ int) error { return errors.New("over limit") }

// failingLedgerAdminService returns a fixed error from both methods (500 path).
type failingLedgerAdminService struct{ err error }

func (f failingLedgerAdminService) AdminLedger(context.Context, ledgeradminsvc.Filter) (*ledgeradminsvc.AdminLedgerPage, error) {
	return nil, f.err
}
func (f failingLedgerAdminService) AdminDeleteLedger(context.Context, ledgeradminsvc.DeleteTarget) (int64, error) {
	return 0, f.err
}

// failingAdjustService returns a fixed error (500 path).
type failingAdjustService struct{ err error }

func (f failingAdjustService) AdminAdjust(context.Context, int64, int64, int64, string, string) (*ledgersvc.Entry, error) {
	return nil, f.err
}

// ---- helpers ------------------------------------------------------------

// allSet is the super-admin Wildcard set (authorizes every action).
var allSet = permissions.NewSet(permissions.Wildcard)

// adminConfig is the resolved points config for the admin-adjust tests.
func adminConfig() ledgersvc.Config {
	return ledgersvc.Config{AdminAdjustMax: 100000, AdminAdjustRateMax: 20, AdminAdjustRateWindow: 60}
}

// newAPI wires the real ledgeradmin service (admin store) and the real ledger
// service (ledger store, seeded balance) under an all-permitted admin (id 7).
func newAPI() (*AdminApi, *ledgeradminsvc.MemoryStore, *ledgersvc.MemoryStore) {
	adminStore := ledgeradminsvc.NewMemoryStore()
	ledgerStore := ledgersvc.NewMemoryStore()
	ledgerAdminSvc := ledgeradminsvc.New(adminStore, allowAuthorizer{})
	ledgerSvc := ledgersvc.New(ledgerStore, adminConfig, nil)
	api := NewAdminApi(ledgerAdminSvc, ledgerSvc, fakeActor{id: 7, set: allSet})
	return api, adminStore, ledgerStore
}

func newRouter(api *AdminApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitAdminRouter(r.Group("/admin"), api)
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

func errCode(env envelope) string {
	if env.Data == nil {
		return ""
	}
	s, _ := env.Data["error"].(string)
	return s
}

func seedAdminRow(m *ledgeradminsvc.MemoryStore, id, uid int64, bizType, remark, createdAt string) {
	m.Seed(ledgeradminsvc.SeedRow{
		ID: id, UserID: uid, Delta: 5, BalanceAfter: 5,
		BizType: bizType, Remark: remark, CreatedAt: createdAt,
	})
}

func itemsOf(env envelope) []map[string]any {
	if env.Data == nil {
		return nil
	}
	raw, _ := env.Data["items"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, it := range raw {
		m, _ := it.(map[string]any)
		out = append(out, m)
	}
	return out
}

// ---- PermissionPoints (points.read/update/delete) -----------------------

// actionSetEqual reports whether two action slices hold the same actions
// regardless of order.
func actionSetEqual(a, b []permissions.Action) bool {
	if len(a) != len(b) {
		return false
	}
	seen := make(map[permissions.Action]int, len(a))
	for _, x := range a {
		seen[x]++
	}
	for _, x := range b {
		if seen[x] == 0 {
			return false
		}
		seen[x]--
	}
	return true
}

// TestPermissionPointsCatalogShape pins that PermissionPoints() returns exactly
// the three points the four endpoints consume, each under the "points" group.
func TestPermissionPointsCatalogShape(t *testing.T) {
	points := PermissionPoints()
	if len(points) != 3 {
		t.Fatalf("PermissionPoints() returned %d points, want 3", len(points))
	}
	want := map[string]bool{"points.read": false, "points.update": false, "points.delete": false}
	for _, p := range points {
		if p.Group != "points" {
			t.Fatalf("point %q group = %q, want points", p.Name, p.Group)
		}
		if _, ok := want[p.Name]; !ok {
			t.Fatalf("unexpected point %q", p.Name)
		}
		want[p.Name] = true
	}
	for name, seen := range want {
		if !seen {
			t.Fatalf("PermissionPoints() missing %q", name)
		}
	}
}

// TestPermissionPointsActionsMatchCanonical pins that the point actions are the
// exact same values the authorized() check enforces, so the catalog and the
// runtime check can never drift apart.
func TestPermissionPointsActionsMatchCanonical(t *testing.T) {
	byName := map[string][]permissions.Action{}
	for _, p := range PermissionPoints() {
		byName[p.Name] = p.Actions
	}
	cases := []struct {
		name string
		got  []permissions.Action
		want []permissions.Action
	}{
		{"points.read", byName["points.read"], []permissions.Action{userLedgerAction, ledgerListAction}},
		{"points.update", byName["points.update"], []permissions.Action{adjustAction}},
		{"points.delete", byName["points.delete"], []permissions.Action{ledgerDeleteAction}},
	}
	for _, tc := range cases {
		if !actionSetEqual(tc.got, tc.want) {
			t.Fatalf("point %q actions = %v, want %v", tc.name, tc.got, tc.want)
		}
	}
}

// TestPermissionPointsCatalogResolves drives the real permissions.Catalog (the
// integrator's registration target) and proves all three points resolve and
// authorize exactly their own endpoints — the regression that previously masked
// the missing points.update declaration.
func TestPermissionPointsCatalogResolves(t *testing.T) {
	cat, err := permissions.NewCatalog(PermissionPoints()...)
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}
	for _, name := range []string{"points.read", "points.update", "points.delete"} {
		if _, ok := cat.Point(name); !ok {
			t.Fatalf("catalog missing point %q", name)
		}
	}

	update, err := cat.Resolve([]string{"points.update"})
	if err != nil {
		t.Fatalf("resolve points.update: %v", err)
	}
	if !update.Allows(adjustAction) {
		t.Fatalf("points.update does not authorize the adjust action")
	}
	if update.Allows(userLedgerAction) || update.Allows(ledgerListAction) || update.Allows(ledgerDeleteAction) {
		t.Fatalf("points.update authorizes a read/delete action it must not")
	}

	read, err := cat.Resolve([]string{"points.read"})
	if err != nil {
		t.Fatalf("resolve points.read: %v", err)
	}
	if !read.Allows(userLedgerAction) || !read.Allows(ledgerListAction) {
		t.Fatalf("points.read does not authorize the ledger read actions")
	}
	if read.Allows(adjustAction) || read.Allows(ledgerDeleteAction) {
		t.Fatalf("points.read authorizes adjust/delete it must not")
	}

	del, err := cat.Resolve([]string{"points.delete"})
	if err != nil {
		t.Fatalf("resolve points.delete: %v", err)
	}
	if !del.Allows(ledgerDeleteAction) {
		t.Fatalf("points.delete does not authorize the delete action")
	}
	if del.Allows(adjustAction) || del.Allows(userLedgerAction) || del.Allows(ledgerListAction) {
		t.Fatalf("points.delete authorizes a read/adjust action it must not")
	}

	// An unknown point must not silently resolve (the grant path rejects it).
	if _, err := cat.Resolve([]string{"points.unknown"}); err == nil {
		t.Fatalf("resolve of an unknown point succeeded, want error")
	}
}

// TestPermissionEnforcedAgainstCatalog drives the real catalog-resolved sets
// through the handler, proving a restricted admin holding points.read can read
// but not adjust/delete, and one holding points.update can adjust but not
// read/delete (the runtime enforcement matches the catalog).
func TestPermissionEnforcedAgainstCatalog(t *testing.T) {
	cat, err := permissions.NewCatalog(PermissionPoints()...)
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}
	readSet, err := cat.Resolve([]string{"points.read"})
	if err != nil {
		t.Fatalf("resolve points.read: %v", err)
	}
	updateSet, err := cat.Resolve([]string{"points.update"})
	if err != nil {
		t.Fatalf("resolve points.update: %v", err)
	}

	api, _, ledgerStore := newAPI()
	ledgerStore.SeedUser(5, 100, 0)

	readOnly := newRouter(NewAdminApi(api.ledger, api.adjust, fakeActor{id: 7, set: readSet}))
	if w, _ := do(t, readOnly, http.MethodGet, "/admin/points/ledger", ""); w.Code != http.StatusOK {
		t.Fatalf("points.read GET global ledger: status = %d, want 200", w.Code)
	}
	if w, _ := do(t, readOnly, http.MethodGet, "/admin/users/5/points/ledger", ""); w.Code != http.StatusOK {
		t.Fatalf("points.read GET user ledger: status = %d, want 200", w.Code)
	}
	if w, env := do(t, readOnly, http.MethodPost, "/admin/users/5/points/adjust", `{"delta":10,"idempotency_key":"k"}`); w.Code != http.StatusForbidden || errCode(env) != "forbidden" {
		t.Fatalf("points.read adjust: status=%d code=%q, want 403 forbidden", w.Code, errCode(env))
	}
	if w, env := do(t, readOnly, http.MethodDelete, "/admin/points/ledger", `{"ids":[1]}`); w.Code != http.StatusForbidden || errCode(env) != "forbidden" {
		t.Fatalf("points.read delete: status=%d code=%q, want 403 forbidden", w.Code, errCode(env))
	}

	adjustOnly := newRouter(NewAdminApi(api.ledger, api.adjust, fakeActor{id: 7, set: updateSet}))
	if w, env := do(t, adjustOnly, http.MethodPost, "/admin/users/5/points/adjust", `{"delta":10,"remark":"x","idempotency_key":"k"}`); w.Code != http.StatusOK {
		t.Fatalf("points.update adjust: status=%d code=%q, want 200 (body %s)", w.Code, errCode(env), w.Body.String())
	}
	if w, env := do(t, adjustOnly, http.MethodGet, "/admin/points/ledger", ""); w.Code != http.StatusForbidden || errCode(env) != "forbidden" {
		t.Fatalf("points.update read: status=%d code=%q, want 403 forbidden", w.Code, errCode(env))
	}
	if w, env := do(t, adjustOnly, http.MethodDelete, "/admin/points/ledger", `{"ids":[1]}`); w.Code != http.StatusForbidden || errCode(env) != "forbidden" {
		t.Fatalf("points.update delete: status=%d code=%q, want 403 forbidden", w.Code, errCode(env))
	}
}

// ---- V34642 · GET /admin/users/:id/points/ledger ------------------------

func TestUserLedgerPinsUserIDAndFilters(t *testing.T) {
	api, adminStore, _ := newAPI()
	seedAdminRow(adminStore, 1, 1, ledgersvc.BizSignIn, "", "2026-12-17 09:00:00")
	seedAdminRow(adminStore, 2, 1, ledgersvc.BizTaskReward, "", "2026-12-17 10:00:00")
	seedAdminRow(adminStore, 3, 2, ledgersvc.BizSignIn, "", "2026-12-17 11:00:00")
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/users/1/points/ledger", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("envelope code = %d, want 0", env.Code)
	}
	items := itemsOf(env)
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2 (only uid 1)", len(items))
	}
	for _, it := range items {
		if it["user_id"].(float64) != 1 {
			t.Fatalf("leaked other user's row: %#v", it)
		}
	}
	pagination := env.Data["pagination"].(map[string]any)
	if pagination["total"].(float64) != 2 {
		t.Fatalf("pagination total = %v, want 2", pagination["total"])
	}
	// id desc order.
	if items[0]["id"].(float64) != 2 || items[1]["id"].(float64) != 1 {
		t.Fatalf("order = %v/%v, want [2,1]", items[0]["id"], items[1]["id"])
	}
	// commission_level always present (null for non-commission rows).
	if _, present := items[0]["commission_level"]; !present {
		t.Fatalf("item missing commission_level: %#v", items[0])
	}
	if items[0]["commission_level"] != nil {
		t.Fatalf("sign/task commission_level = %v, want null", items[0]["commission_level"])
	}

	// biz_type filter.
	_, env = do(t, r, http.MethodGet, "/admin/users/1/points/ledger?biz_type=task_reward", "")
	items = itemsOf(env)
	if len(items) != 1 || items[0]["id"].(float64) != 2 {
		t.Fatalf("biz_type=task_reward items = %v, want [id 2]", items)
	}
}

func TestUserLedgerDateRangeFilter(t *testing.T) {
	api, adminStore, _ := newAPI()
	seedAdminRow(adminStore, 1, 1, ledgersvc.BizSignIn, "", "2026-12-16 23:59:59")
	seedAdminRow(adminStore, 2, 1, ledgersvc.BizSignIn, "", "2026-12-17 00:00:00")
	seedAdminRow(adminStore, 3, 1, ledgersvc.BizSignIn, "", "2026-12-17 23:59:59")
	seedAdminRow(adminStore, 4, 1, ledgersvc.BizSignIn, "", "2026-12-18 00:00:00")
	r := newRouter(api)

	_, env := do(t, r, http.MethodGet, "/admin/users/1/points/ledger?start_date=2026-12-17&end_date=2026-12-17", "")
	items := itemsOf(env)
	if len(items) != 2 {
		t.Fatalf("date range items = %d, want 2", len(items))
	}
	pagination := env.Data["pagination"].(map[string]any)
	if pagination["total"].(float64) != 2 {
		t.Fatalf("date range total = %v, want 2", pagination["total"])
	}
}

func TestUserLedgerRejectsGlobalKeys(t *testing.T) {
	api, _, _ := newAPI()
	r := newRouter(api)
	// user_id and commission_level are NOT in the userLedger whitelist.
	for _, q := range []string{"user_id=1", "commission_level=1", "foo=bar"} {
		w, env := do(t, r, http.MethodGet, "/admin/users/1/points/ledger?"+q, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("query %q: status = %d, want 422", q, w.Code)
		}
		if errCode(env) != "validation_failed" {
			t.Fatalf("query %q: code = %q, want validation_failed", q, errCode(env))
		}
	}
}

func TestUserLedgerInvalidQuery422(t *testing.T) {
	api, _, _ := newAPI()
	r := newRouter(api)
	for _, q := range []string{"page=0", "per_page=101", "per_page=abc", "biz_type=" + strings.Repeat("x", 51)} {
		w, env := do(t, r, http.MethodGet, "/admin/users/1/points/ledger?"+q, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("query %q: status = %d, want 422", q, w.Code)
		}
		if errCode(env) != "validation_failed" {
			t.Fatalf("query %q: code = %q, want validation_failed", q, errCode(env))
		}
	}
}

// ---- V34787 · GET /admin/points/ledger ----------------------------------

func TestLedgerGlobalFilters(t *testing.T) {
	api, adminStore, _ := newAPI()
	seedAdminRow(adminStore, 1, 1, ledgersvc.BizSignIn, "", "2026-12-17 09:00:00")
	seedAdminRow(adminStore, 2, 2, ledgersvc.BizTaskReward, "", "2026-12-17 10:00:00")
	seedAdminRow(adminStore, 3, 1, ledgersvc.BizTaskReward, "", "2026-12-17 11:00:00")
	r := newRouter(api)

	// user_id filter.
	_, env := do(t, r, http.MethodGet, "/admin/points/ledger?user_id=1", "")
	items := itemsOf(env)
	if len(items) != 2 {
		t.Fatalf("user_id=1 items = %d, want 2", len(items))
	}
	for _, it := range items {
		if it["user_id"].(float64) != 1 {
			t.Fatalf("user_id filter leaked %v", it["user_id"])
		}
	}

	// biz_type filter.
	_, env = do(t, r, http.MethodGet, "/admin/points/ledger?biz_type=task_reward", "")
	items = itemsOf(env)
	if len(items) != 2 || items[0]["id"].(float64) != 3 || items[1]["id"].(float64) != 2 {
		t.Fatalf("biz_type=task_reward items = %v, want [3,2]", items)
	}

	// combined user_id + time window.
	_, env = do(t, r, http.MethodGet, "/admin/points/ledger?user_id=1&start_date=2026-12-17&end_date=2026-12-17", "")
	items = itemsOf(env)
	if len(items) != 2 {
		t.Fatalf("combined filter items = %d, want 2", len(items))
	}

	// no filter returns every row.
	_, env = do(t, r, http.MethodGet, "/admin/points/ledger", "")
	items = itemsOf(env)
	if len(items) != 3 {
		t.Fatalf("unfiltered items = %d, want 3", len(items))
	}
}

func TestLedgerCommissionLevelFilterAndOutput(t *testing.T) {
	api, adminStore, _ := newAPI()
	seedAdminRow(adminStore, 1, 1, ledgersvc.BizInviteCommission, "2级分销佣金：来自会员#5消费100积分", "2026-12-17 09:00:00")
	seedAdminRow(adminStore, 2, 1, ledgersvc.BizInviteCommission, "3级分销佣金：来自会员#5消费100积分", "2026-12-17 10:00:00")
	seedAdminRow(adminStore, 3, 1, ledgersvc.BizSignIn, "", "2026-12-17 11:00:00")
	r := newRouter(api)

	_, env := do(t, r, http.MethodGet, "/admin/points/ledger?commission_level=2", "")
	items := itemsOf(env)
	if len(items) != 1 || items[0]["id"].(float64) != 1 {
		t.Fatalf("commission_level=2 items = %v, want [id 1]", items)
	}
	if items[0]["commission_level"].(float64) != 2 {
		t.Fatalf("commission_level output = %v, want 2", items[0]["commission_level"])
	}
}

func TestLedgerInvalidQuery422(t *testing.T) {
	api, _, _ := newAPI()
	r := newRouter(api)
	for _, q := range []string{
		"user_id=0", "user_id=abc", "user_id=1.5",
		"commission_level=0", "commission_level=4",
		"page=0", "per_page=0", "per_page=101",
		"start_date=2026-12-18&end_date=2026-12-17",
		"unknown=1",
	} {
		w, env := do(t, r, http.MethodGet, "/admin/points/ledger?"+q, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("query %q: status = %d, want 422 (body %s)", q, w.Code, w.Body.String())
		}
		if errCode(env) != "validation_failed" {
			t.Fatalf("query %q: code = %q, want validation_failed", q, errCode(env))
		}
	}
}

// ---- V34702 · POST /admin/users/:id/points/adjust -----------------------

func TestAdjustSuccessWritesLedger(t *testing.T) {
	api, _, ledgerStore := newAPI()
	ledgerStore.SeedUser(5, 100, 0)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/users/5/points/adjust",
		`{"delta":50,"remark":"运营调账","idempotency_key":"op-1"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("envelope code = %d, want 0", env.Code)
	}
	data := env.Data
	if data["delta"].(float64) != 50 {
		t.Fatalf("delta = %v, want 50", data["delta"])
	}
	if data["balance_after"].(float64) != 150 {
		t.Fatalf("balance_after = %v, want 150", data["balance_after"])
	}
	if data["biz_type"] != ledgersvc.BizAdminAdjust {
		t.Fatalf("biz_type = %v, want admin_adjust", data["biz_type"])
	}
	if data["biz_id"] != "7" {
		t.Fatalf("biz_id = %v, want admin id 7", data["biz_id"])
	}
	if data["idempotent_replay"] != false {
		t.Fatalf("idempotent_replay = %v, want false", data["idempotent_replay"])
	}

	// The balance was actually changed (落账).
	points, _, ok := ledgerStore.Account(5)
	if !ok || points != 150 {
		t.Fatalf("account points = %d (ok=%v), want 150", points, ok)
	}
	if ledgerStore.RowCount() != 1 {
		t.Fatalf("ledger rows = %d, want 1", ledgerStore.RowCount())
	}
}

func TestAdjustIdempotentReplay(t *testing.T) {
	api, _, ledgerStore := newAPI()
	ledgerStore.SeedUser(5, 100, 0)
	r := newRouter(api)

	body := `{"delta":50,"remark":"运营调账","idempotency_key":"op-1"}`
	do(t, r, http.MethodPost, "/admin/users/5/points/adjust", body)
	w, env := do(t, r, http.MethodPost, "/admin/users/5/points/adjust", body)
	if w.Code != http.StatusOK {
		t.Fatalf("replay status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Data["idempotent_replay"] != true {
		t.Fatalf("idempotent_replay = %v, want true", env.Data["idempotent_replay"])
	}
	if env.Data["balance_after"].(float64) != 150 {
		t.Fatalf("balance_after = %v, want 150 (no double charge)", env.Data["balance_after"])
	}
	if ledgerStore.RowCount() != 1 {
		t.Fatalf("ledger rows = %d, want 1 (replay must not double-write)", ledgerStore.RowCount())
	}
}

func TestAdjustNegativeDelta(t *testing.T) {
	api, _, ledgerStore := newAPI()
	ledgerStore.SeedUser(5, 100, 0)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/users/5/points/adjust",
		`{"delta":-40,"remark":"扣减","idempotency_key":"op-2"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Data["delta"].(float64) != -40 || env.Data["balance_after"].(float64) != 60 {
		t.Fatalf("negative adjust = delta %v balance %v, want -40/60", env.Data["delta"], env.Data["balance_after"])
	}
}

func TestAdjustDeltaZero422(t *testing.T) {
	api, _, ledgerStore := newAPI()
	ledgerStore.SeedUser(5, 100, 0)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/users/5/points/adjust",
		`{"delta":0,"remark":"x","idempotency_key":"op-1"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if errCode(env) != "validation_failed" {
		t.Fatalf("code = %q, want validation_failed", errCode(env))
	}
	if ledgerStore.RowCount() != 0 {
		t.Fatalf("delta=0 wrote a row: %d", ledgerStore.RowCount())
	}
}

func TestAdjustDeltaExceedsMax422(t *testing.T) {
	api, _, ledgerStore := newAPI()
	ledgerStore.SeedUser(5, 100, 0)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/users/5/points/adjust",
		`{"delta":200000,"remark":"x","idempotency_key":"op-1"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	if errCode(env) != "validation_failed" {
		t.Fatalf("code = %q, want validation_failed", errCode(env))
	}
	if ledgerStore.RowCount() != 0 {
		t.Fatalf("over-max delta wrote a row: %d", ledgerStore.RowCount())
	}
}

func TestAdjustTargetNotFound404(t *testing.T) {
	api, _, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/users/999/points/adjust",
		`{"delta":10,"remark":"x","idempotency_key":"op-1"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
	if errCode(env) != "not_found" {
		t.Fatalf("code = %q, want not_found", errCode(env))
	}
}

func TestAdjustRateLimited429(t *testing.T) {
	adminStore := ledgeradminsvc.NewMemoryStore()
	ledgerStore := ledgersvc.NewMemoryStore()
	ledgerStore.SeedUser(5, 100, 0)
	ledgerAdminSvc := ledgeradminsvc.New(adminStore, allowAuthorizer{})
	// A failing limiter makes AdminAdjust return too_many_requests.
	ledgerSvc := ledgersvc.New(ledgerStore, adminConfig, failLimiter{})
	api := NewAdminApi(ledgerAdminSvc, ledgerSvc, fakeActor{id: 7, set: allSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/users/5/points/adjust",
		`{"delta":10,"remark":"x","idempotency_key":"op-1"}`)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", w.Code)
	}
	if errCode(env) != "too_many_requests" {
		t.Fatalf("code = %q, want too_many_requests", errCode(env))
	}
	if ledgerStore.RowCount() != 0 {
		t.Fatalf("rate-limited adjust wrote a row: %d", ledgerStore.RowCount())
	}
}

func TestAdjustValidation422(t *testing.T) {
	api, _, _ := newAPI()
	r := newRouter(api)
	cases := []string{
		`{}`,                                              // missing delta + idempotency_key
		`{"delta":10}`,                                    // missing idempotency_key
		`{"delta":10,"idempotency_key":""}`,               // empty idempotency_key (require)
		`{"delta":"10","idempotency_key":"k"}`,            // delta not an integer
		`{"delta":1.5,"idempotency_key":"k"}`,             // delta fractional
		`{"delta":10,"idempotency_key":"k","foo":1}`,      // unknown key
		`{"delta":10,"idempotency_key":123}`,              // idempotency_key not string
		`{"delta":10,"remark":123,"idempotency_key":"k"}`, // remark not string
		`{"delta":10,"remark":"` + strings.Repeat("长", 101) + `","idempotency_key":"k"}`, // remark >100 chars
		`{"delta":10,"remark":"x","idempotency_key":"` + strings.Repeat("k", 121) + `"}`, // key >120 chars
	}
	for _, body := range cases {
		w, env := do(t, r, http.MethodPost, "/admin/users/5/points/adjust", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q: status = %d, want 422 (resp %s)", body, w.Code, w.Body.String())
		}
		if errCode(env) != "validation_failed" {
			t.Fatalf("body %q: code = %q, want validation_failed", body, errCode(env))
		}
	}
}

// TestAdjustEmptyIdempotencyKeyNoWrite pins the P1 regression: an empty
// idempotency_key must 422 without landing a ledger row (previously it 200'd
// and wrote, because the `require` rule was not enforced).
func TestAdjustEmptyIdempotencyKeyNoWrite(t *testing.T) {
	api, _, ledgerStore := newAPI()
	ledgerStore.SeedUser(5, 100, 0)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/users/5/points/adjust",
		`{"delta":10,"remark":"x","idempotency_key":""}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if errCode(env) != "validation_failed" {
		t.Fatalf("code = %q, want validation_failed", errCode(env))
	}
	if ledgerStore.RowCount() != 0 {
		t.Fatalf("empty idempotency_key wrote %d rows, want 0", ledgerStore.RowCount())
	}
	points, _, ok := ledgerStore.Account(5)
	if !ok || points != 100 {
		t.Fatalf("balance = %d (ok=%v), want 100 unchanged", points, ok)
	}
}

// ---- V34849 · DELETE /admin/points/ledger -------------------------------

func TestDeleteLedgerIDs(t *testing.T) {
	api, adminStore, _ := newAPI()
	for i := int64(1); i <= 4; i++ {
		seedAdminRow(adminStore, i, 1, ledgersvc.BizSignIn, "", "2026-12-17 09:00:00")
	}
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/points/ledger", `{"ids":[1,3,99]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Data["deleted"].(float64) != 2 {
		t.Fatalf("deleted = %v, want 2", env.Data["deleted"])
	}
	if adminStore.RowCount() != 2 {
		t.Fatalf("remaining rows = %d, want 2", adminStore.RowCount())
	}
}

func TestDeleteLedgerAll(t *testing.T) {
	api, adminStore, _ := newAPI()
	for i := int64(1); i <= 5; i++ {
		seedAdminRow(adminStore, i, 1, ledgersvc.BizSignIn, "", "2026-12-17 09:00:00")
	}
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/points/ledger", `{"all":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if env.Data["deleted"].(float64) != 5 {
		t.Fatalf("deleted = %v, want 5", env.Data["deleted"])
	}
	if adminStore.RowCount() != 0 {
		t.Fatalf("remaining rows = %d, want 0", adminStore.RowCount())
	}
}

// TestDeleteLedgerDoesNotTouchBalance demonstrates the 删除流水不改余额
// invariant at the handler boundary: the delete path only reaches the
// points_log store (ledgeradmin.MemoryStore), which has no account state, so a
// member's balance in the ledger store is untouched. The production GORM
// adapter enforces the same invariant in SQL (DeleteLedger never reads or
// writes the user table).
func TestDeleteLedgerDoesNotTouchBalance(t *testing.T) {
	api, adminStore, ledgerStore := newAPI()
	ledgerStore.SeedUser(9, 200, 0)
	for i := int64(1); i <= 3; i++ {
		seedAdminRow(adminStore, i, 9, ledgersvc.BizSignIn, "", "2026-12-17 09:00:00")
	}
	r := newRouter(api)

	do(t, r, http.MethodDelete, "/admin/points/ledger", `{"all":true}`)
	points, _, ok := ledgerStore.Account(9)
	if !ok || points != 200 {
		t.Fatalf("balance after ledger delete = %d (ok=%v), want 200 unchanged", points, ok)
	}
	if adminStore.RowCount() != 0 {
		t.Fatalf("admin ledger rows = %d, want 0", adminStore.RowCount())
	}
}

func TestDeleteLedgerInvalidBody422(t *testing.T) {
	api, _, _ := newAPI()
	r := newRouter(api)
	cases := []string{
		`[1,2]`,                  // not an object
		`{}`,                     // neither ids nor all
		`{"ids":[1],"all":true}`, // both keys
		`{"all":false}`,          // all not true
		`{"ids":[]}`,             // empty ids
		`{"ids":[0]}`,            // non-positive id
		`{"ids":["1"]}`,          // string element
		`{"ids":[1.5]}`,          // fractional element
	}
	for _, body := range cases {
		w, env := do(t, r, http.MethodDelete, "/admin/points/ledger", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q: status = %d, want 422 (resp %s)", body, w.Code, w.Body.String())
		}
		if errCode(env) != "validation_failed" {
			t.Fatalf("body %q: code = %q, want validation_failed", body, errCode(env))
		}
	}
}

// ---- 权限前置 (permission precheck) -------------------------------------

func TestNoPermission403(t *testing.T) {
	api, _, _ := newAPI()
	// An actor with an empty set (no points.* points) is denied 403 before any
	// service access, on every endpoint.
	r := newRouter(NewAdminApi(api.ledger, api.adjust, fakeActor{id: 7, set: permissions.NewSet()}))

	cases := []struct{ method, path, body string }{
		{http.MethodGet, "/admin/users/1/points/ledger", ""},
		{http.MethodPost, "/admin/users/1/points/adjust", `{"delta":10,"idempotency_key":"k"}`},
		{http.MethodGet, "/admin/points/ledger", ""},
		{http.MethodDelete, "/admin/points/ledger", `{"ids":[1]}`},
	}
	for _, tc := range cases {
		w, env := do(t, r, tc.method, tc.path, tc.body)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s %s: status = %d, want 403 (body %s)", tc.method, tc.path, w.Code, w.Body.String())
		}
		if errCode(env) != "forbidden" {
			t.Fatalf("%s %s: code = %q, want forbidden", tc.method, tc.path, errCode(env))
		}
	}
}

func TestNilActor403(t *testing.T) {
	// A nil actor denies every request (default deny).
	api := NewAdminApi(nil, nil, nil)
	r := newRouter(api)
	w, env := do(t, r, http.MethodGet, "/admin/points/ledger", "")
	if w.Code != http.StatusForbidden || errCode(env) != "forbidden" {
		t.Fatalf("nil actor: status=%d code=%q, want 403 forbidden", w.Code, errCode(env))
	}
}

func TestUnauthorized401(t *testing.T) {
	api, _, _ := newAPI()
	r := newRouter(NewAdminApi(api.ledger, api.adjust, fakeActor{err: errors.New("bad token")}))
	w, env := do(t, r, http.MethodGet, "/admin/points/ledger", "")
	if w.Code != http.StatusUnauthorized || errCode(env) != "unauthorized" {
		t.Fatalf("status=%d code=%q, want 401 unauthorized", w.Code, errCode(env))
	}
}

// ---- error mapping / fault injection ------------------------------------

func TestServiceFailure500(t *testing.T) {
	api := NewAdminApi(failingLedgerAdminService{err: errors.New("boom")}, failingAdjustService{err: errors.New("boom")}, fakeActor{id: 7, set: allSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/points/ledger", "")
	if w.Code != http.StatusInternalServerError || errCode(env) != "internal_error" {
		t.Fatalf("ledger failure: status=%d code=%q, want 500 internal_error", w.Code, errCode(env))
	}

	w, env = do(t, r, http.MethodPost, "/admin/users/1/points/adjust", `{"delta":10,"idempotency_key":"k"}`)
	if w.Code != http.StatusInternalServerError || errCode(env) != "internal_error" {
		t.Fatalf("adjust failure: status=%d code=%q, want 500 internal_error", w.Code, errCode(env))
	}
}

func TestPathIDNonNumeric404(t *testing.T) {
	api, _, _ := newAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/users/abc/points/ledger", "")
	if w.Code != http.StatusNotFound || errCode(env) != "not_found" {
		t.Fatalf("GET abc id: status=%d code=%q, want 404 not_found", w.Code, errCode(env))
	}

	w, env = do(t, r, http.MethodPost, "/admin/users/1.5/points/adjust", `{"delta":10,"idempotency_key":"k"}`)
	if w.Code != http.StatusNotFound || errCode(env) != "not_found" {
		t.Fatalf("POST 1.5 id: status=%d code=%q, want 404 not_found", w.Code, errCode(env))
	}
}
