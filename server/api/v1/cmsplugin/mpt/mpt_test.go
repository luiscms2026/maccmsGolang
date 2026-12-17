package mpt

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	mptsvc "github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/mpt"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/gin-gonic/gin"
)

// fakeAdmin is an in-memory AdminService with the v11 admin semantics: create
// rejects a duplicate (scope_type, scope_id), update only mutates points/status,
// show/update/delete reject a missing id. It is synthetic-only and not shared
// across processes.
type fakeAdmin struct {
	mu      sync.Mutex
	nextID  int64
	rules   map[int64]RuleView
	unlocks []UnlockView
	// scopeTargets holds the ids the createRule scope target check would accept
	// (type/topic rows). An id absent here yields ErrNotFound.
	scopeTargets map[string]map[int64]bool
}

func newFakeAdmin() *fakeAdmin {
	return &fakeAdmin{
		nextID:       1,
		rules:        make(map[int64]RuleView),
		scopeTargets: map[string]map[int64]bool{"type": {}, "topic": {}},
	}
}

func (f *fakeAdmin) addTarget(scopeType string, id int64) {
	f.scopeTargets[scopeType][id] = true
}

func (f *fakeAdmin) seed(r RuleView) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.ID >= f.nextID {
		f.nextID = r.ID + 1
	}
	f.rules[r.ID] = r
}

func (f *fakeAdmin) seedUnlock(u UnlockView) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unlocks = append(f.unlocks, u)
}

func (f *fakeAdmin) ListRules(_ context.Context, page, perPage int, scopeType string, status *int) (RulePage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []RuleView
	for id := int64(1); id < f.nextID; id++ {
		r, ok := f.rules[id]
		if !ok {
			continue
		}
		if scopeType != "" && r.ScopeType != scopeType {
			continue
		}
		if status != nil && int(r.Status) != *status {
			continue
		}
		out = append(out, r)
	}
	// v11 listRules orders id DESC.
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	total := int64(len(out))
	start := (page - 1) * perPage
	if start >= len(out) {
		return RulePage{Items: []RuleView{}, Total: total}, nil
	}
	end := start + perPage
	if end > len(out) {
		end = len(out)
	}
	return RulePage{Items: out[start:end], Total: total}, nil
}

func (f *fakeAdmin) ShowRule(_ context.Context, id int64) (RuleView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.rules[id]
	if !ok {
		return RuleView{}, ErrRuleNotFound
	}
	return r, nil
}

func (f *fakeAdmin) CreateRule(_ context.Context, scopeType string, scopeID, points int64) (RuleView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.scopeTargets[scopeType][scopeID] {
		return RuleView{}, ErrNotFound
	}
	if points <= 0 {
		return RuleView{}, ErrValidation
	}
	for _, r := range f.rules {
		if r.ScopeType == scopeType && r.ScopeID == scopeID {
			return RuleView{}, ErrScopeDuplicate
		}
	}
	id := f.nextID
	f.nextID++
	r := RuleView{ID: id, ScopeType: scopeType, ScopeID: scopeID, Points: points, Status: 1, CreatedAt: "2026-01-01 00:00:00", UpdatedAt: "2026-01-01 00:00:00"}
	f.rules[id] = r
	return r, nil
}

func (f *fakeAdmin) UpdateRule(_ context.Context, id int64, points *int64, status *int) (RuleView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.rules[id]
	if !ok {
		return RuleView{}, ErrRuleNotFound
	}
	if points != nil {
		if *points <= 0 {
			return RuleView{}, ErrValidation
		}
		r.Points = *points
	}
	if status != nil {
		if *status != 0 && *status != 1 {
			return RuleView{}, ErrValidation
		}
		r.Status = int8(*status)
	}
	r.UpdatedAt = "2026-01-02 00:00:00"
	f.rules[id] = r
	return r, nil
}

func (f *fakeAdmin) DeleteRule(_ context.Context, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.rules[id]; !ok {
		return ErrRuleNotFound
	}
	delete(f.rules, id)
	return nil
}

func (f *fakeAdmin) ListUnlocks(_ context.Context, page, perPage int, userID, ruleID, scopeID *int64, scopeType string) (UnlockPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []UnlockView
	for i := len(f.unlocks) - 1; i >= 0; i-- { // id DESC (append order == id asc)
		u := f.unlocks[i]
		if userID != nil && u.UserID != *userID {
			continue
		}
		if ruleID != nil && u.RuleID != *ruleID {
			continue
		}
		if scopeID != nil && u.ScopeID != *scopeID {
			continue
		}
		if scopeType != "" && u.ScopeType != scopeType {
			continue
		}
		out = append(out, u)
	}
	total := int64(len(out))
	start := (page - 1) * perPage
	if start >= len(out) {
		return UnlockPage{Items: []UnlockView{}, Total: total}, nil
	}
	end := start + perPage
	if end > len(out) {
		end = len(out)
	}
	return UnlockPage{Items: out[start:end], Total: total}, nil
}

// fakeUser is a synthetic UserResolver. ok=false simulates an absent/invalid
// token (mapped to 401).
type fakeUser struct {
	id int64
	ok bool
}

func (f fakeUser) ResolveUser(*gin.Context) (int64, bool) { return f.id, f.ok }

// newAdminRouter mounts the admin route family under /admin.
func newAdminRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitAdminRouter(r.Group("/admin"), api)
	return r
}

// newUnlockRouter mounts the public unlock route under /api.
func newUnlockRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitUnlockRouter(r.Group("/api"), api)
	return r
}

// gvaEnv is the GVA code/data/msg envelope for decoding admin responses.
type gvaEnv struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

// statusEnv is the frontend status/error/message/trace_id envelope.
type statusEnv struct {
	Status  string         `json:"status"`
	Error   string         `json:"error"`
	Message string         `json:"message"`
	TraceID string         `json:"trace_id"`
	Data    map[string]any `json:"data"`
}

func do(t *testing.T, r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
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
	return w
}

func decodeGVA(t *testing.T, w *httptest.ResponseRecorder) gvaEnv {
	t.Helper()
	var env gvaEnv
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode GVA response %q: %v", w.Body.String(), err)
	}
	return env
}

func decodeStatus(t *testing.T, w *httptest.ResponseRecorder) statusEnv {
	t.Helper()
	var env statusEnv
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode status response %q: %v", w.Body.String(), err)
	}
	return env
}

func gvaErr(env gvaEnv) string {
	if env.Data == nil {
		return ""
	}
	s, _ := env.Data["error"].(string)
	return s
}

func statusErr(env statusEnv) string { return env.Error }

// newUnlockSvc builds a real mpt.Service over an in-memory repo with the plugin
// enabled and one enabled type rule seeded.
func newUnlockSvc() (*mptsvc.Service, *mptsvc.MemoryRepo) {
	repo := mptsvc.NewMemoryRepo()
	repo.SetEnabled(true)
	repo.AddRule(mptsvc.Rule{ID: 1, ScopeType: mptsvc.ScopeType, ScopeID: 10, Points: 50, Status: mptsvc.RuleEnabled})
	return mptsvc.New(repo), repo
}

// ---- admin authorization ----

func TestListRulesForbiddenWithoutPoint(t *testing.T) {
	api := NewApi(newFakeAdmin(), newUnlockSvcFor(t), nil, nil)
	r := newAdminRouter(api)
	w := do(t, r, http.MethodGet, "/admin/plugins/mpt/rules", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without authorizer, got %d", w.Code)
	}
	env := decodeGVA(t, w)
	if env.Code != 7 || gvaErr(env) != "forbidden" {
		t.Fatalf("expected forbidden envelope, got %#v", env)
	}
}

func TestCreateRuleForbiddenWithoutPoint(t *testing.T) {
	// plugin.read does not authorize the write endpoint.
	api := NewApi(newFakeAdmin(), newUnlockSvcFor(t), NewPointAuthorizer(PointRead), nil)
	r := newAdminRouter(api)
	w := do(t, r, http.MethodPost, "/admin/plugins/mpt/rules", `{"scope_type":"type","scope_id":1,"points":10}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without plugin.update, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeGVA(t, w)
	if env.Code != 7 || gvaErr(env) != "forbidden" {
		t.Fatalf("expected forbidden envelope, got %#v", env)
	}
}

// TestAdminEndpointsAllRequirePoint asserts every admin endpoint is gated by its
// permission point (plugin.read for GET, plugin.update for writes): a request
// without the point is 403 forbidden and never reaches the service (no side
// effect). This is the permission counter-example for V49425/V49542/V49650
// (read) and V49477/V49575/V49619 (write).
func TestAdminEndpointsAllRequirePoint(t *testing.T) {
	cases := []struct {
		name   string
		method string
		path   string
		body   string
		auth   Authorizer
	}{
		{"list rules read", http.MethodGet, "/admin/plugins/mpt/rules", "", NewPointAuthorizer(PointUpdate)},
		{"show rule read", http.MethodGet, "/admin/plugins/mpt/rules/1", "", NewPointAuthorizer(PointUpdate)},
		{"list unlocks read", http.MethodGet, "/admin/plugins/mpt/unlocks", "", NewPointAuthorizer(PointUpdate)},
		{"create write", http.MethodPost, "/admin/plugins/mpt/rules", `{"scope_type":"type","scope_id":1,"points":10}`, NewPointAuthorizer(PointRead)},
		{"update write", http.MethodPut, "/admin/plugins/mpt/rules/1", `{"points":20}`, NewPointAuthorizer(PointRead)},
		{"delete write", http.MethodDelete, "/admin/plugins/mpt/rules/1", "", NewPointAuthorizer(PointRead)},
	}
	for _, tc := range cases {
		f := newFakeAdmin()
		f.addTarget("type", 1)
		api := NewApi(f, newUnlockSvcFor(t), tc.auth, nil)
		r := newAdminRouter(api)
		w := do(t, r, tc.method, tc.path, tc.body)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s: expected 403, got %d (body %s)", tc.name, w.Code, w.Body.String())
		}
		if gvaErr(decodeGVA(t, w)) != "forbidden" {
			t.Fatalf("%s: expected forbidden envelope, got %#v", tc.name, decodeGVA(t, w))
		}
	}
}

// newUnlockSvcFor returns a *mptsvc.Service bound to an in-memory repo (the
// unlock service is only exercised by the public route; admin tests just need a
// non-nil value).
func newUnlockSvcFor(t *testing.T) UnlockService {
	t.Helper()
	svc, _ := newUnlockSvc()
	return svc
}

// ---- V49425 GET /admin/plugins/mpt/rules ----

func TestListRulesPaginatedAndFiltered(t *testing.T) {
	f := newFakeAdmin()
	f.addTarget("type", 10)
	f.addTarget("topic", 20)
	f.seed(RuleView{ID: 1, ScopeType: "type", ScopeID: 10, Points: 50, Status: 1, CreatedAt: "2026-01-01 00:00:00", UpdatedAt: "2026-01-01 00:00:00"})
	f.seed(RuleView{ID: 2, ScopeType: "topic", ScopeID: 20, Points: 80, Status: 0, CreatedAt: "2026-01-02 00:00:00", UpdatedAt: "2026-01-02 00:00:00"})
	api := NewApi(f, newUnlockSvcFor(t), NewPointAuthorizer(PointRead), nil)
	r := newAdminRouter(api)

	w := do(t, r, http.MethodGet, "/admin/plugins/mpt/rules", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeGVA(t, w)
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
	items, ok := env.Data["items"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("expected 2 items, got %#v", env.Data["items"])
	}
	pag, _ := env.Data["pagination"].(map[string]any)
	if pag["total"] != float64(2) || pag["page"] != float64(1) {
		t.Fatalf("pagination = %#v", pag)
	}

	// filter scope_type=topic
	w = do(t, r, http.MethodGet, "/admin/plugins/mpt/rules?scope_type=topic", "")
	env = decodeGVA(t, w)
	items, _ = env.Data["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("scope_type=topic should yield 1 item, got %d", len(items))
	}
	first := items[0].(map[string]any)
	if first["scope_type"] != "topic" || first["scope_id"] != float64(20) {
		t.Fatalf("unexpected item %#v", first)
	}
}

func TestListRulesRejectsUnknownQueryKey(t *testing.T) {
	api := NewApi(newFakeAdmin(), newUnlockSvcFor(t), NewPointAuthorizer(PointRead), nil)
	r := newAdminRouter(api)
	for _, q := range []string{"?bogus=1", "?scope_type=bad", "?status=5", "?page=0", "?per_page=101"} {
		w := do(t, r, http.MethodGet, "/admin/plugins/mpt/rules"+q, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("query %q: expected 422, got %d", q, w.Code)
		}
		env := decodeGVA(t, w)
		if gvaErr(env) != "validation_failed" {
			t.Fatalf("query %q: expected validation_failed, got %#v", q, env)
		}
	}
}

// ---- V49477 POST /admin/plugins/mpt/rules ----

func TestCreateRuleSuccess(t *testing.T) {
	f := newFakeAdmin()
	f.addTarget("type", 10)
	api := NewApi(f, newUnlockSvcFor(t), NewPointAuthorizer(PointUpdate), nil)
	r := newAdminRouter(api)
	w := do(t, r, http.MethodPost, "/admin/plugins/mpt/rules", `{"scope_type":"type","scope_id":10,"points":50}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeGVA(t, w)
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
	rule, _ := env.Data["id"]
	if rule == nil || rule.(float64) != 1 {
		t.Fatalf("created rule id = %#v, want 1", env.Data["id"])
	}
	if env.Data["points"] != float64(50) || env.Data["status"] != float64(1) {
		t.Fatalf("created rule = %#v", env.Data)
	}
}

func TestCreateRuleRejectsUnknownKey(t *testing.T) {
	f := newFakeAdmin()
	f.addTarget("type", 10)
	api := NewApi(f, newUnlockSvcFor(t), NewPointAuthorizer(PointUpdate), nil)
	r := newAdminRouter(api)
	w := do(t, r, http.MethodPost, "/admin/plugins/mpt/rules", `{"scope_type":"type","scope_id":10,"points":50,"extra":1}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for unknown key, got %d", w.Code)
	}
	if gvaErr(decodeGVA(t, w)) != "validation_failed" {
		t.Fatalf("expected validation_failed, got %#v", decodeGVA(t, w))
	}
	// no side effect: nothing was created
	if _, err := f.ShowRule(context.Background(), 1); err == nil {
		t.Fatalf("unknown-key request must not create a rule")
	}
}

func TestCreateRuleRejectsInvalidBody(t *testing.T) {
	f := newFakeAdmin()
	f.addTarget("type", 10)
	api := NewApi(f, newUnlockSvcFor(t), NewPointAuthorizer(PointUpdate), nil)
	r := newAdminRouter(api)
	for _, body := range []string{
		`{}`,
		`{"scope_type":"bad","scope_id":10,"points":50}`,
		`{"scope_type":"type","scope_id":0,"points":50}`,
		`{"scope_type":"type","scope_id":10,"points":0}`,
		`{"scope_type":"type","scope_id":10,"points":-5}`,
	} {
		w := do(t, r, http.MethodPost, "/admin/plugins/mpt/rules", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q: expected 422, got %d", body, w.Code)
		}
		if gvaErr(decodeGVA(t, w)) != "validation_failed" {
			t.Fatalf("body %q: expected validation_failed, got %#v", body, decodeGVA(t, w))
		}
	}
}

func TestCreateRuleDuplicateScope422(t *testing.T) {
	f := newFakeAdmin()
	f.addTarget("type", 10)
	api := NewApi(f, newUnlockSvcFor(t), NewPointAuthorizer(PointUpdate), nil)
	r := newAdminRouter(api)
	body := `{"scope_type":"type","scope_id":10,"points":50}`
	if w := do(t, r, http.MethodPost, "/admin/plugins/mpt/rules", body); w.Code != http.StatusOK {
		t.Fatalf("first create: expected 200, got %d", w.Code)
	}
	w := do(t, r, http.MethodPost, "/admin/plugins/mpt/rules", body)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("duplicate create: expected 422, got %d", w.Code)
	}
	if gvaErr(decodeGVA(t, w)) != "mpt_rule_scope_duplicate" {
		t.Fatalf("expected mpt_rule_scope_duplicate, got %#v", decodeGVA(t, w))
	}
}

func TestCreateRuleMissingScopeTarget404(t *testing.T) {
	f := newFakeAdmin()
	api := NewApi(f, newUnlockSvcFor(t), NewPointAuthorizer(PointUpdate), nil)
	r := newAdminRouter(api)
	w := do(t, r, http.MethodPost, "/admin/plugins/mpt/rules", `{"scope_type":"type","scope_id":999,"points":50}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing scope target, got %d", w.Code)
	}
	if gvaErr(decodeGVA(t, w)) != "not_found" {
		t.Fatalf("expected not_found, got %#v", decodeGVA(t, w))
	}
}

// ---- V49542 GET /admin/plugins/mpt/rules/:id ----

func TestShowRule(t *testing.T) {
	f := newFakeAdmin()
	f.seed(RuleView{ID: 7, ScopeType: "type", ScopeID: 10, Points: 50, Status: 1, CreatedAt: "2026-01-01 00:00:00", UpdatedAt: "2026-01-01 00:00:00"})
	api := NewApi(f, newUnlockSvcFor(t), NewPointAuthorizer(PointRead), nil)
	r := newAdminRouter(api)

	w := do(t, r, http.MethodGet, "/admin/plugins/mpt/rules/7", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeGVA(t, w)
	if env.Data["id"] != float64(7) || env.Data["points"] != float64(50) {
		t.Fatalf("rule = %#v", env.Data)
	}

	w = do(t, r, http.MethodGet, "/admin/plugins/mpt/rules/999", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", w.Code)
	}
	if gvaErr(decodeGVA(t, w)) != "mpt_rule_not_found" {
		t.Fatalf("expected mpt_rule_not_found, got %#v", decodeGVA(t, w))
	}
}

func TestShowRuleInvalidID422(t *testing.T) {
	api := NewApi(newFakeAdmin(), newUnlockSvcFor(t), NewPointAuthorizer(PointRead), nil)
	r := newAdminRouter(api)
	w := do(t, r, http.MethodGet, "/admin/plugins/mpt/rules/abc", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d", w.Code)
	}
	if gvaErr(decodeGVA(t, w)) != "validation_failed" {
		t.Fatalf("expected validation_failed, got %#v", decodeGVA(t, w))
	}
}

// ---- V49575 PUT /admin/plugins/mpt/rules/:id ----

func TestUpdateRulePointsAndStatusOnly(t *testing.T) {
	f := newFakeAdmin()
	f.seed(RuleView{ID: 7, ScopeType: "type", ScopeID: 10, Points: 50, Status: 1, CreatedAt: "2026-01-01 00:00:00", UpdatedAt: "2026-01-01 00:00:00"})
	api := NewApi(f, newUnlockSvcFor(t), NewPointAuthorizer(PointUpdate), nil)
	r := newAdminRouter(api)

	w := do(t, r, http.MethodPut, "/admin/plugins/mpt/rules/7", `{"points":80,"status":0}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeGVA(t, w)
	if env.Data["points"] != float64(80) || env.Data["status"] != float64(0) {
		t.Fatalf("updated rule = %#v", env.Data)
	}
	// scope unchanged
	if env.Data["scope_type"] != "type" || env.Data["scope_id"] != float64(10) {
		t.Fatalf("scope must not change: %#v", env.Data)
	}
}

func TestUpdateRuleRejectsScopeMutation422(t *testing.T) {
	f := newFakeAdmin()
	f.seed(RuleView{ID: 7, ScopeType: "type", ScopeID: 10, Points: 50, Status: 1, CreatedAt: "2026-01-01 00:00:00", UpdatedAt: "2026-01-01 00:00:00"})
	api := NewApi(f, newUnlockSvcFor(t), NewPointAuthorizer(PointUpdate), nil)
	r := newAdminRouter(api)

	// scope_type/scope_id in the body are unknown keys → 422, and the row is
	// left untouched (no side effect).
	for _, body := range []string{
		`{"scope_type":"topic"}`,
		`{"scope_id":99}`,
		`{"scope_type":"topic","scope_id":99,"points":80}`,
	} {
		w := do(t, r, http.MethodPut, "/admin/plugins/mpt/rules/7", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q: expected 422, got %d", body, w.Code)
		}
		if gvaErr(decodeGVA(t, w)) != "validation_failed" {
			t.Fatalf("body %q: expected validation_failed, got %#v", body, decodeGVA(t, w))
		}
	}
	got, err := f.ShowRule(context.Background(), 7)
	if err != nil || got.ScopeType != "type" || got.ScopeID != 10 || got.Points != 50 {
		t.Fatalf("scope-mutation request must not change the rule: %#v err=%v", got, err)
	}
}

func TestUpdateRuleInvalidStatus422(t *testing.T) {
	f := newFakeAdmin()
	f.seed(RuleView{ID: 7, ScopeType: "type", ScopeID: 10, Points: 50, Status: 1, CreatedAt: "2026-01-01 00:00:00", UpdatedAt: "2026-01-01 00:00:00"})
	api := NewApi(f, newUnlockSvcFor(t), NewPointAuthorizer(PointUpdate), nil)
	r := newAdminRouter(api)
	for _, body := range []string{`{"status":2}`, `{"points":0}`} {
		w := do(t, r, http.MethodPut, "/admin/plugins/mpt/rules/7", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q: expected 422, got %d", body, w.Code)
		}
		if gvaErr(decodeGVA(t, w)) != "validation_failed" {
			t.Fatalf("body %q: expected validation_failed, got %#v", body, decodeGVA(t, w))
		}
	}
}

// ---- V49619 DELETE /admin/plugins/mpt/rules/:id ----

func TestDeleteRule(t *testing.T) {
	f := newFakeAdmin()
	f.seed(RuleView{ID: 7, ScopeType: "type", ScopeID: 10, Points: 50, Status: 1, CreatedAt: "2026-01-01 00:00:00", UpdatedAt: "2026-01-01 00:00:00"})
	api := NewApi(f, newUnlockSvcFor(t), NewPointAuthorizer(PointUpdate), nil)
	r := newAdminRouter(api)

	w := do(t, r, http.MethodDelete, "/admin/plugins/mpt/rules/7", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if _, err := f.ShowRule(context.Background(), 7); err == nil {
		t.Fatalf("rule must be deleted")
	}
	w = do(t, r, http.MethodDelete, "/admin/plugins/mpt/rules/7", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("second delete: expected 404, got %d", w.Code)
	}
	if gvaErr(decodeGVA(t, w)) != "mpt_rule_not_found" {
		t.Fatalf("expected mpt_rule_not_found, got %#v", decodeGVA(t, w))
	}
}

// ---- V49650 GET /admin/plugins/mpt/unlocks ----

func TestListUnlocksPaginatedAndFiltered(t *testing.T) {
	f := newFakeAdmin()
	f.seedUnlock(UnlockView{ID: 1, UserID: 11, ScopeType: "type", ScopeID: 10, RuleID: 1, Points: 50, CreatedAt: "2026-01-01 00:00:00"})
	f.seedUnlock(UnlockView{ID: 2, UserID: 22, ScopeType: "topic", ScopeID: 20, RuleID: 2, Points: 80, CreatedAt: "2026-01-02 00:00:00"})
	api := NewApi(f, newUnlockSvcFor(t), NewPointAuthorizer(PointRead), nil)
	r := newAdminRouter(api)

	w := do(t, r, http.MethodGet, "/admin/plugins/mpt/unlocks", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeGVA(t, w)
	items, _ := env.Data["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("expected 2 items, got %#v", env.Data["items"])
	}
	pag, _ := env.Data["pagination"].(map[string]any)
	if pag["total"] != float64(2) {
		t.Fatalf("pagination = %#v", pag)
	}

	// filter user_id=11
	w = do(t, r, http.MethodGet, "/admin/plugins/mpt/unlocks?user_id=11", "")
	env = decodeGVA(t, w)
	items, _ = env.Data["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("user_id=11 should yield 1 item, got %d", len(items))
	}
}

func TestListUnlocksRejectsUnknownQueryKey(t *testing.T) {
	api := NewApi(newFakeAdmin(), newUnlockSvcFor(t), NewPointAuthorizer(PointRead), nil)
	r := newAdminRouter(api)
	for _, q := range []string{"?bogus=1", "?user_id=0", "?scope_type=bad", "?per_page=101"} {
		w := do(t, r, http.MethodGet, "/admin/plugins/mpt/unlocks"+q, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("query %q: expected 422, got %d", q, w.Code)
		}
		if gvaErr(decodeGVA(t, w)) != "validation_failed" {
			t.Fatalf("query %q: expected validation_failed, got %#v", q, decodeGVA(t, w))
		}
	}
}

// ---- V51296 POST /api/mpt/rules/unlock ----

func TestUnlockRequiresMemberAuth(t *testing.T) {
	svc, _ := newUnlockSvc()
	api := NewApi(newFakeAdmin(), svc, nil, nil)
	r := newUnlockRouter(api)
	w := do(t, r, http.MethodPost, "/api/mpt/rules/unlock", `{"rule_id":1}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without resolver, got %d", w.Code)
	}
	env := decodeStatus(t, w)
	if env.Status != "error" || statusErr(env) != "unauthenticated" {
		t.Fatalf("expected unauthenticated envelope, got %#v", env)
	}
}

func TestUnlockRejectsInvalidBody(t *testing.T) {
	svc, _ := newUnlockSvc()
	api := NewApi(newFakeAdmin(), svc, nil, fakeUser{id: 5, ok: true})
	r := newUnlockRouter(api)
	for _, body := range []string{`{}`, `{"rule_id":0}`, `{"rule_id":-1}`, `{"rule_id":"x"}`, `{"rule_id":1.5}`} {
		w := do(t, r, http.MethodPost, "/api/mpt/rules/unlock", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q: expected 422, got %d", body, w.Code)
		}
		env := decodeStatus(t, w)
		if statusErr(env) != "validation_failed" {
			t.Fatalf("body %q: expected validation_failed, got %#v", body, env)
		}
	}
}

func TestUnlockSuccessAndIdempotentReplay(t *testing.T) {
	svc, repo := newUnlockSvc()
	api := NewApi(newFakeAdmin(), svc, nil, fakeUser{id: 5, ok: true})
	r := newUnlockRouter(api)

	w := do(t, r, http.MethodPost, "/api/mpt/rules/unlock", `{"rule_id":1}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeStatus(t, w)
	if env.Status != "ok" {
		t.Fatalf("expected ok envelope, got %#v", env)
	}
	if env.Data["unlocked"] != true || env.Data["points"] != float64(50) || env.Data["already"] != false {
		t.Fatalf("unlock result = %#v", env.Data)
	}
	if repo.Debits() != 1 {
		t.Fatalf("debits = %d, want 1", repo.Debits())
	}

	// Replay: already unlocked, no second debit.
	w = do(t, r, http.MethodPost, "/api/mpt/rules/unlock", `{"rule_id":1}`)
	if w.Code != http.StatusOK {
		t.Fatalf("replay: expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	env = decodeStatus(t, w)
	if env.Data["unlocked"] != true || env.Data["points"] != float64(0) || env.Data["already"] != true {
		t.Fatalf("replay result = %#v", env.Data)
	}
	if repo.Debits() != 1 {
		t.Fatalf("replay must not double-debit: debits = %d, want 1", repo.Debits())
	}
}

func TestUnlockRuleNotFound404(t *testing.T) {
	svc, _ := newUnlockSvc()
	api := NewApi(newFakeAdmin(), svc, nil, fakeUser{id: 5, ok: true})
	r := newUnlockRouter(api)
	w := do(t, r, http.MethodPost, "/api/mpt/rules/unlock", `{"rule_id":999}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d (body %s)", w.Code, w.Body.String())
	}
	env := decodeStatus(t, w)
	if statusErr(env) != "mpt_rule_not_found" {
		t.Fatalf("expected mpt_rule_not_found, got %#v", env)
	}
}

func TestUnlockDisabledRule422(t *testing.T) {
	repo := mptsvc.NewMemoryRepo()
	repo.SetEnabled(true)
	repo.AddRule(mptsvc.Rule{ID: 1, ScopeType: mptsvc.ScopeType, ScopeID: 10, Points: 50, Status: mptsvc.RuleDisabled})
	api := NewApi(newFakeAdmin(), mptsvc.New(repo), nil, fakeUser{id: 5, ok: true})
	r := newUnlockRouter(api)
	w := do(t, r, http.MethodPost, "/api/mpt/rules/unlock", `{"rule_id":1}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d (body %s)", w.Code, w.Body.String())
	}
	if statusErr(decodeStatus(t, w)) != "mpt_rule_disabled" {
		t.Fatalf("expected mpt_rule_disabled, got %#v", decodeStatus(t, w))
	}
}

func TestUnlockPluginDisabled422(t *testing.T) {
	repo := mptsvc.NewMemoryRepo()
	repo.SetEnabled(false)
	repo.AddRule(mptsvc.Rule{ID: 1, ScopeType: mptsvc.ScopeType, ScopeID: 10, Points: 50, Status: mptsvc.RuleEnabled})
	api := NewApi(newFakeAdmin(), mptsvc.New(repo), nil, fakeUser{id: 5, ok: true})
	r := newUnlockRouter(api)
	w := do(t, r, http.MethodPost, "/api/mpt/rules/unlock", `{"rule_id":1}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d (body %s)", w.Code, w.Body.String())
	}
	if statusErr(decodeStatus(t, w)) != "plugin_not_enabled" {
		t.Fatalf("expected plugin_not_enabled, got %#v", decodeStatus(t, w))
	}
}

func TestUnlockInsufficientBalance422(t *testing.T) {
	svc, repo := newUnlockSvc()
	repo.SetUnlockErr(ledger.ErrInsufficientBalance)
	api := NewApi(newFakeAdmin(), svc, nil, fakeUser{id: 5, ok: true})
	r := newUnlockRouter(api)
	w := do(t, r, http.MethodPost, "/api/mpt/rules/unlock", `{"rule_id":1}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d (body %s)", w.Code, w.Body.String())
	}
	if statusErr(decodeStatus(t, w)) != "points_insufficient_balance" {
		t.Fatalf("expected points_insufficient_balance, got %#v", decodeStatus(t, w))
	}
}

func TestPointAuthorizerWildcard(t *testing.T) {
	a := NewPointAuthorizer("*")
	if !a.Authorize(nil, ActionRead) || !a.Authorize(nil, ActionUpdate) {
		t.Fatal("wildcard must authorize read and update")
	}
	var nilA *PointAuthorizer
	if nilA.Authorize(nil, ActionRead) {
		t.Fatal("nil authorizer must deny")
	}
}
