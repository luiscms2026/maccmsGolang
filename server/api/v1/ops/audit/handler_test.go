package audit

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	auditsvc "github.com/flipped-aurora/gin-vue-admin/server/service/ops/audit"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// schemaDDL is the minimal synthetic admin_audit schema for the handler tests,
// mirroring the Go admin_audit DDL (service/schema/adminbootstrap, structurally
// identical to v11 20260921000101_create_admin_audit_table.php). SQLite has no
// JSON type, so request_summary is TEXT here — the same treatment as the
// service's own GormStore tests.
var schemaDDL = []string{
	`CREATE TABLE admin_audit (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		admin_id INTEGER NOT NULL DEFAULT 0,
		admin_username TEXT NOT NULL DEFAULT '',
		action TEXT NOT NULL DEFAULT '',
		target_mid INTEGER,
		target_rid INTEGER,
		target_resource TEXT,
		target_id INTEGER,
		request_summary TEXT,
		success INTEGER NOT NULL DEFAULT 1,
		error_code TEXT,
		ip_truncated TEXT NOT NULL DEFAULT '',
		ua_category TEXT NOT NULL DEFAULT 'unknown',
		created_at TEXT NOT NULL
	)`,
}

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "audit.db")
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, s := range schemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

// auditSet is the permission set holding the audit.read actions.
func auditSet() *permissions.Set {
	return permissions.NewSet(auditListAction, auditShowAction)
}

// fixedActor resolves a fixed identity + permission set (or a fixed error).
type fixedActor struct {
	set *permissions.Set
	err error
}

func (a fixedActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	if a.err != nil {
		return 0, nil, a.err
	}
	return 1, a.set, nil
}

// spyService is a controllable AdminAuditService fake for the error path.
type spyService struct {
	err error
}

func (s *spyService) List(context.Context, auditsvc.ListFilter, int, int) (auditsvc.ListResult, error) {
	if s.err != nil {
		return auditsvc.ListResult{}, s.err
	}
	return auditsvc.ListResult{Items: []auditsvc.Entry{{ID: 1, AdminUsername: "x"}}, Total: 1}, nil
}
func (s *spyService) Show(context.Context, int64) (auditsvc.Entry, error) {
	if s.err != nil {
		return auditsvc.Entry{}, s.err
	}
	return auditsvc.Entry{ID: 1}, nil
}

// newRealAPI builds a full adapter over the real Service + GormStore + Recorder
// (write→read end-to-end through the delivered service), backed by SQLite.
func newRealAPI(t *testing.T) (*AuditApi, *auditsvc.Recorder, *gorm.DB) {
	t.Helper()
	db := openTestDB(t)
	store := auditsvc.NewGormStore(db)
	config := auditsvc.NewMemoryConfigStore()
	config.Seed(auditsvc.SecurityScope, auditsvc.KeyAdminAuditEnabled, true)
	rec := auditsvc.NewRecorder(config, store)
	svc := auditsvc.NewService(config, store)
	return NewAuditApi(svc, fixedActor{set: auditSet()}), rec, db
}

func newRouter(api *AuditApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitAuditRouter(r.Group("/admin"), api)
	return r
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

func do(t *testing.T, r *gin.Engine, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w
}

func decodeEnv(t *testing.T, w *httptest.ResponseRecorder) envelope {
	t.Helper()
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return env
}

// decodeData decodes the envelope data into the given target.
func decodeData(t *testing.T, env envelope, target any) {
	t.Helper()
	if err := json.Unmarshal(env.Data, target); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
}

// ——— 验收入口（TestD15） ———

// TestD15 is the domain-15 entry owned by this package: the admin audit HTTP
// endpoints (V45396 list / V45474 detail) over the real service/ops/audit
// AdminAuditService against a real SQL database (SQLite).
func TestD15(t *testing.T) {
	t.Run("V45396", testV45396List)
	t.Run("V45474", testV45474Show)
}

func testV45396List(t *testing.T) {
	t.Run("write_then_list_observable", testListObservable)
	t.Run("filters", testListFilters)
	t.Run("admin_id_zero_system_row", testListAdminIDZero)
	t.Run("unknown_key_422", testListUnknownKey)
	t.Run("per_page_over_422", testListPerPageOver)
	t.Run("admin_id_negative_422", testListAdminIDNegative)
	t.Run("bad_date_422", testListBadDate)
	t.Run("unauthenticated_401", func(t *testing.T) {
		testNoToken401(t, http.MethodGet, "/admin/audits")
	})
	t.Run("no_permission_403", func(t *testing.T) {
		testNoPermission403(t, http.MethodGet, "/admin/audits")
	})
	t.Run("get_request_not_recorded", testListGetNotRecorded)
}

func testV45474Show(t *testing.T) {
	t.Run("show_success", testShowSuccess)
	t.Run("missing_404", testShowMissing)
	t.Run("non_numeric_404", testShowNonNumeric)
	t.Run("unauthenticated_401", func(t *testing.T) {
		testNoToken401(t, http.MethodGet, "/admin/audits/1")
	})
	t.Run("no_permission_403", func(t *testing.T) {
		testNoPermission403(t, http.MethodGet, "/admin/audits/1")
	})
}

// testListObservable is the V45396 positive acceptance at the HTTP layer: an
// identified admin POSTing a write endpoint (recorded by the delivered
// Recorder) appears in GET /admin/audits with action=<controller>/<action>,
// success by http status, truncated IP and sensitive params masked.
func testListObservable(t *testing.T) {
	api, rec, _ := newRealAPI(t)
	r := newRouter(api)

	req := auditsvc.RecordRequest{
		Admin:      &auditsvc.AdminIdentity{ID: 7, Username: "alice"},
		Method:     "POST",
		Controller: "Vod",
		Action:     "update",
		Body:       map[string]any{"name": "ok", "password": "super-secret"},
		ClientIP:   "203.0.113.199",
		UserAgent:  "Mozilla/5.0 (Windows NT 10.0; Win64; x64)",
		HTTPStatus: 200,
	}
	if err := rec.RecordFromRequest(context.Background(), req); err != nil {
		t.Fatalf("RecordFromRequest: %v", err)
	}

	w := do(t, r, http.MethodGet, "/admin/audits")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	var data struct {
		Items []struct {
			AdminUsername  string         `json:"admin_username"`
			Action         string         `json:"action"`
			RequestSummary map[string]any `json:"request_summary"`
			Success        bool           `json:"success"`
			IPTruncated    string         `json:"ip_truncated"`
		} `json:"items"`
		Pagination struct {
			Page       int   `json:"page"`
			PerPage    int   `json:"per_page"`
			Total      int64 `json:"total"`
			TotalPages int64 `json:"total_pages"`
		} `json:"pagination"`
	}
	decodeData(t, env, &data)
	if len(data.Items) != 1 || data.Pagination.Total != 1 {
		t.Fatalf("items = %d, total = %d, want 1", len(data.Items), data.Pagination.Total)
	}
	if data.Pagination.Page != 1 || data.Pagination.PerPage != 20 || data.Pagination.TotalPages != 1 {
		t.Fatalf("pagination = %+v, want page 1 / per_page 20 / total_pages 1", data.Pagination)
	}
	it := data.Items[0]
	if it.Action != "Vod/update" {
		t.Errorf("action = %q, want Vod/update", it.Action)
	}
	if it.AdminUsername != "alice" {
		t.Errorf("admin_username = %q, want alice", it.AdminUsername)
	}
	if !it.Success {
		t.Errorf("success = %v, want true (http 200 < 400)", it.Success)
	}
	if it.IPTruncated != "203.0.113.0" {
		t.Errorf("ip_truncated = %q, want 203.0.113.0", it.IPTruncated)
	}
	if it.RequestSummary["name"] != "ok" {
		t.Errorf("summary[name] = %v, want ok", it.RequestSummary["name"])
	}
	if it.RequestSummary["password"] != auditsvc.SecretMask {
		t.Errorf("summary[password] = %v, want masked", it.RequestSummary["password"])
	}
}

// testListFilters mirrors the v11 AdminAuditHttpTest "按 admin_id/action/
// success/target_resource/from/to 筛选" over the real GormStore.
func testListFilters(t *testing.T) {
	api, _, db := newRealAPI(t)
	r := newRouter(api)

	seedRow(t, db, 1, auditsvc.Row{
		AdminID: 501, AdminUsername: "a501", Action: "Vod/update", Success: 1,
		TargetResource: strPtr("Vod"), RequestSummary: `{}`, IPTruncated: "203.0.113.0",
		UACategory: "desktop", CreatedAt: "2026-06-01 10:00:00",
	})
	seedRow(t, db, 2, auditsvc.Row{
		AdminID: 502, AdminUsername: "a502", Action: "Type/store", Success: 0,
		ErrorCode: strPtr("forbidden"), TargetResource: strPtr("Type"),
		RequestSummary: `{}`, IPTruncated: "203.0.113.0", UACategory: "desktop",
		CreatedAt: "2026-06-02 10:00:00",
	})

	cases := []struct {
		name  string
		query string
		want  int64
	}{
		{"admin_id", "admin_id=501", 1},
		{"action", "action=" + urlEnc("Type/store"), 1},
		{"success", "success=0", 1},
		{"target_resource", "target_resource=Vod", 1},
		{"from_to", "from=2026-06-02&to=2026-06-03", 1},
		{"keyword", "keyword=a502", 1},
		{"empty_scope", "action=Type%2Fstore&success=0", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := do(t, r, http.MethodGet, "/admin/audits?"+tc.query)
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
			}
			env := decodeEnv(t, w)
			var data struct {
				Items      []map[string]any `json:"items"`
				Pagination struct {
					Total int64 `json:"total"`
				} `json:"pagination"`
			}
			decodeData(t, env, &data)
			if data.Pagination.Total != tc.want {
				t.Fatalf("total = %d, want %d (items=%v)", data.Pagination.Total, tc.want, data.Items)
			}
			if len(data.Items) != int(tc.want) {
				t.Fatalf("items = %d, want %d", len(data.Items), tc.want)
			}
		})
	}

	// success=0 returns only the Type/store row with success=false.
	w := do(t, r, http.MethodGet, "/admin/audits?success=0")
	env := decodeEnv(t, w)
	var data struct {
		Items []struct {
			Action  string `json:"action"`
			Success bool   `json:"success"`
		} `json:"items"`
	}
	decodeData(t, env, &data)
	if len(data.Items) != 1 || data.Items[0].Action != "Type/store" || data.Items[0].Success {
		t.Fatalf("success=0 items = %+v, want single Type/store with success=false", data.Items)
	}

	// action filter returns the row with admin_id=502.
	w = do(t, r, http.MethodGet, "/admin/audits?action="+urlEnc("Type/store"))
	env = decodeEnv(t, w)
	var data2 struct {
		Items []struct {
			AdminID uint64 `json:"admin_id"`
		} `json:"items"`
	}
	decodeData(t, env, &data2)
	if len(data2.Items) != 1 || data2.Items[0].AdminID != 502 {
		t.Fatalf("action filter items = %+v, want single admin_id=502", data2.Items)
	}
}

// testListAdminIDZero mirrors the v11 P1-4-3 counter-example: admin_id=0 is the
// system cleanup record (audit:prune), and is filterable (lower bound 0).
func testListAdminIDZero(t *testing.T) {
	api, _, db := newRealAPI(t)
	r := newRouter(api)

	seedRow(t, db, 1, auditsvc.Row{
		AdminID: 0, AdminUsername: "system", Action: "audit:prune", Success: 1,
		TargetResource: strPtr("admin_audit"), RequestSummary: `{}`, IPTruncated: "203.0.113.0",
		UACategory: "desktop", CreatedAt: "2026-06-03 10:00:00",
	})
	seedRow(t, db, 2, auditsvc.Row{
		AdminID: 9, AdminUsername: "human", Action: "Vod/update", Success: 1,
		RequestSummary: `{}`, IPTruncated: "203.0.113.0", UACategory: "desktop",
		CreatedAt: "2026-06-03 11:00:00",
	})

	w := do(t, r, http.MethodGet, "/admin/audits?admin_id=0")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	var data struct {
		Items []struct {
			AdminUsername string `json:"admin_username"`
			Action        string `json:"action"`
		} `json:"items"`
	}
	decodeData(t, env, &data)
	if len(data.Items) != 1 || data.Items[0].AdminUsername != "system" || data.Items[0].Action != "audit:prune" {
		t.Fatalf("admin_id=0 items = %+v, want single system audit:prune row", data.Items)
	}
}

func testListUnknownKey(t *testing.T) {
	api := NewAuditApi(&spyService{}, fixedActor{set: auditSet()})
	r := newRouter(api)
	w := do(t, r, http.MethodGet, "/admin/audits?unknown_key=1")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	env := decodeEnv(t, w)
	if !strings.Contains(string(env.Data), "validation_failed") {
		t.Fatalf("data = %s, want validation_failed", env.Data)
	}
}

func testListPerPageOver(t *testing.T) {
	api := NewAuditApi(&spyService{}, fixedActor{set: auditSet()})
	r := newRouter(api)
	w := do(t, r, http.MethodGet, "/admin/audits?per_page=101")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
}

func testListAdminIDNegative(t *testing.T) {
	api := NewAuditApi(&spyService{}, fixedActor{set: auditSet()})
	r := newRouter(api)
	w := do(t, r, http.MethodGet, "/admin/audits?admin_id=-1")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	// admin_id=0 is valid (lower bound 0, not 1).
	w = do(t, r, http.MethodGet, "/admin/audits?admin_id=0")
	if w.Code != http.StatusOK {
		t.Fatalf("admin_id=0 status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
}

func testListBadDate(t *testing.T) {
	api := NewAuditApi(&spyService{}, fixedActor{set: auditSet()})
	r := newRouter(api)
	for _, q := range []string{"from=not-a-date", "to=2026-13-45", "from=2026-06-02&to=bad"} {
		w := do(t, r, http.MethodGet, "/admin/audits?"+q)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 for %q", w.Code, q)
		}
	}
	// Valid date literals pass (the datetime form must be URL-encoded).
	for _, q := range []string{"from=2026-06-02", "to=" + url.QueryEscape("2026-06-02 10:00:00")} {
		w := do(t, r, http.MethodGet, "/admin/audits?"+q)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 for %q", w.Code, q)
		}
	}
}

// testListGetNotRecorded proves the HTTP read layer performs no write: a GET on
// an empty store leaves the store empty (the recorder is never invoked).
func testListGetNotRecorded(t *testing.T) {
	api, _, db := newRealAPI(t)
	r := newRouter(api)

	w := do(t, r, http.MethodGet, "/admin/audits")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var n int64
	if err := db.Table("admin_audit").Count(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 0 {
		t.Fatalf("GET /admin/audits wrote %d rows, want 0 (read layer never writes)", n)
	}
}

// testShowSuccess mirrors the v11 详情 positive case: the full DTO is returned
// and request_summary is the decoded object (sensitive value already masked).
func testShowSuccess(t *testing.T) {
	api, _, db := newRealAPI(t)
	r := newRouter(api)

	const id = 42
	seedRow(t, db, id, auditsvc.Row{
		AdminID: 1, AdminUsername: "s17a-seed-admin", Action: "Vod/update", Success: 1,
		TargetResource: strPtr("Vod"), TargetID: int64Ptr(5),
		RequestSummary: `{"password":"` + auditsvc.SecretMask + `"}`, IPTruncated: "203.0.113.0",
		UACategory: "desktop", CreatedAt: "2026-06-02 10:00:00",
	})

	w := do(t, r, http.MethodGet, "/admin/audits/"+strconv.FormatInt(id, 10))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	var data struct {
		ID                      uint64         `json:"id"`
		AdminID                 uint64         `json:"admin_id"`
		AdminUsername           string         `json:"admin_username"`
		Action                  string         `json:"action"`
		TargetResource          *string        `json:"target_resource"`
		TargetID                *int64         `json:"target_id"`
		RequestSummary          map[string]any `json:"request_summary"`
		RequestSummaryEncrypted bool           `json:"request_summary_encrypted"`
		Success                 bool           `json:"success"`
		IPTruncated             string         `json:"ip_truncated"`
		UACategory              string         `json:"ua_category"`
		CreatedAt               string         `json:"created_at"`
	}
	decodeData(t, env, &data)
	if data.ID != id {
		t.Errorf("id = %d, want %d", data.ID, id)
	}
	if data.AdminID != 1 || data.AdminUsername != "s17a-seed-admin" || data.Action != "Vod/update" {
		t.Errorf("admin_id/username/action = %d/%q/%q", data.AdminID, data.AdminUsername, data.Action)
	}
	if !data.Success || data.IPTruncated != "203.0.113.0" || data.UACategory != "desktop" {
		t.Errorf("success/ip/ua = %v/%q/%q", data.Success, data.IPTruncated, data.UACategory)
	}
	if data.TargetResource == nil || *data.TargetResource != "Vod" || data.TargetID == nil || *data.TargetID != 5 {
		t.Errorf("target_resource/target_id = %v/%v, want Vod/5", data.TargetResource, data.TargetID)
	}
	if data.RequestSummary["password"] != auditsvc.SecretMask {
		t.Errorf("request_summary.password = %v, want masked", data.RequestSummary["password"])
	}
	if data.RequestSummaryEncrypted {
		t.Error("request_summary_encrypted = true, want false (plain summary)")
	}
}

func testShowMissing(t *testing.T) {
	api, _, _ := newRealAPI(t)
	r := newRouter(api)
	w := do(t, r, http.MethodGet, "/admin/audits/999999999")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	env := decodeEnv(t, w)
	if !strings.Contains(string(env.Data), "not_found") {
		t.Fatalf("data = %s, want not_found", env.Data)
	}
}

func testShowNonNumeric(t *testing.T) {
	api := NewAuditApi(&spyService{}, fixedActor{set: auditSet()})
	r := newRouter(api)
	w := do(t, r, http.MethodGet, "/admin/audits/abc")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (route :id is \\d+)", w.Code)
	}
}

// testNoToken401 drives an endpoint with a failing actor resolver (the 401
// path) and asserts 401 unauthorized without touching the service.
func testNoToken401(t *testing.T, method, path string) {
	api := NewAuditApi(&spyService{}, fixedActor{err: errors.New("expired")})
	r := newRouter(api)
	w := do(t, r, method, path)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("%s %s status = %d, want 401", method, path, w.Code)
	}
	env := decodeEnv(t, w)
	if !strings.Contains(string(env.Data), "unauthorized") {
		t.Fatalf("data = %s, want unauthorized", env.Data)
	}
}

// testNoPermission403 drives an endpoint with an actor lacking audit.read and
// asserts 403 forbidden without touching the service.
func testNoPermission403(t *testing.T, method, path string) {
	api := NewAuditApi(&spyService{}, fixedActor{set: permissions.NewSet()})
	r := newRouter(api)
	w := do(t, r, method, path)
	if w.Code != http.StatusForbidden {
		t.Fatalf("%s %s status = %d, want 403", method, path, w.Code)
	}
	env := decodeEnv(t, w)
	if !strings.Contains(string(env.Data), "forbidden") {
		t.Fatalf("data = %s, want forbidden", env.Data)
	}
}

// ——— 权限分离 / 错误路径 ———

// TestAuditPermissionSeparation pins the coarse audit.read point: it authorizes
// list and show, and nothing else; a wildcard super-admin authorizes both.
func TestAuditPermissionSeparation(t *testing.T) {
	readOnly := auditSet()
	wildcard := permissions.NewSet(permissions.Wildcard)

	cases := []struct {
		name string
		path string
		set  *permissions.Set
		want int
	}{
		{"read_allows_list", "/admin/audits", readOnly, http.StatusOK},
		{"read_allows_show", "/admin/audits/1", readOnly, http.StatusOK},
		{"empty_denies_list", "/admin/audits", permissions.NewSet(), http.StatusForbidden},
		{"empty_denies_show", "/admin/audits/1", permissions.NewSet(), http.StatusForbidden},
		{"wildcard_allows_list", "/admin/audits", wildcard, http.StatusOK},
		{"wildcard_allows_show", "/admin/audits/1", wildcard, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := NewAuditApi(&spyService{}, fixedActor{set: tc.set})
			r := newRouter(api)
			w := do(t, r, http.MethodGet, tc.path)
			if w.Code != tc.want {
				t.Fatalf("GET %s status = %d, want %d", tc.path, w.Code, tc.want)
			}
		})
	}
}

// TestAuditServiceErrorMapsInternalError proves a service failure maps to 500
// internal_error without leaking the underlying error text.
func TestAuditServiceErrorMapsInternalError(t *testing.T) {
	api := NewAuditApi(&spyService{err: errors.New("boom")}, fixedActor{set: auditSet()})
	r := newRouter(api)

	for _, path := range []string{"/admin/audits", "/admin/audits/1"} {
		w := do(t, r, http.MethodGet, path)
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("GET %s status = %d, want 500", path, w.Code)
		}
		env := decodeEnv(t, w)
		if !strings.Contains(string(env.Data), "internal_error") {
			t.Fatalf("data = %s, want internal_error", env.Data)
		}
		if strings.Contains(w.Body.String(), "boom") {
			t.Fatalf("internal detail leaked: %s", w.Body.String())
		}
	}
}

// ——— 测试辅助 ———

// seedRow inserts one audit row with an explicit id (SQLite INTEGER PRIMARY KEY
// accepts explicit ids) so tests can assert on deterministic ids.
func seedRow(t *testing.T, db *gorm.DB, id int64, row auditsvc.Row) {
	t.Helper()
	const seedSQL = `INSERT INTO admin_audit (id, admin_id, admin_username, action, target_mid, target_rid, target_resource, target_id, request_summary, success, error_code, ip_truncated, ua_category, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	if err := db.Exec(seedSQL, id, row.AdminID, row.AdminUsername, row.Action, row.TargetMID, row.TargetRID, row.TargetResource, row.TargetID, row.RequestSummary, row.Success, row.ErrorCode, row.IPTruncated, row.UACategory, row.CreatedAt).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
}

func strPtr(s string) *string { return &s }
func int64Ptr(n int64) *int64 { return &n }
func urlEnc(s string) string  { return strings.ReplaceAll(s, "/", "%2F") }
