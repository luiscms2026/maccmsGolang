package accesslog

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	accesslogsvc "github.com/flipped-aurora/gin-vue-admin/server/service/ops/accesslog"
	"github.com/gin-gonic/gin"
)

// grantAll / denyAll are service-level Authorizer stubs: the handler's coarse
// Casbin check is a separate layer, so these control the service's own
// fail-closed boundary independently.
type grantAll struct{}

func (grantAll) Assert(context.Context, accesslogsvc.Permission) error { return nil }

type denyAll struct{}

func (denyAll) Assert(context.Context, accesslogsvc.Permission) error {
	return accesslogsvc.ErrForbidden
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

// Permission points, one Set per v11 point, for the separation tests.
func accessLogReadPoint() *permissions.Set { return permissions.NewSet(accessLogListAction) }
func securityReadPoint() *permissions.Set  { return permissions.NewSet(userAccessLogListAction) }
func securityUpdatePoint() *permissions.Set {
	return permissions.NewSet(userAccessLogDeleteAction)
}
func visitReadPoint() *permissions.Set   { return permissions.NewSet(visitListAction) }
func visitDeletePoint() *permissions.Set { return permissions.NewSet(visitDeleteAction) }

func fullSet() *permissions.Set {
	return permissions.NewSet(
		accessLogListAction,
		userAccessLogListAction,
		userAccessLogDeleteAction,
		visitListAction,
		visitDeleteAction,
	)
}

// newRealAPI builds a full adapter over the real services + MemoryStore (the
// handler→service→store wiring) with every permission granted.
func newRealAPI() (*AccessLogApi, *accesslogsvc.MemoryStore) {
	store := accesslogsvc.NewMemoryStore()
	api := NewAccessLogApi(
		accesslogsvc.NewAccessLogService(store, grantAll{}),
		accesslogsvc.NewUserAccessLogService(store, grantAll{}, nil),
		accesslogsvc.NewVisitService(store, grantAll{}, nil),
		fixedActor{set: fullSet()},
	)
	return api, store
}

func newRouter(api *AccessLogApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitAccessLogRouter(r.Group("/admin"), api)
	return r
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

func do(t *testing.T, r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	r.ServeHTTP(w, req)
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

func decodeData(t *testing.T, env envelope, target any) {
	t.Helper()
	if err := json.Unmarshal(env.Data, target); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
}

func assertErrorCode(t *testing.T, w *httptest.ResponseRecorder, wantStatus int, wantCode string) {
	t.Helper()
	if w.Code != wantStatus {
		t.Fatalf("status = %d, want %d (body %s)", w.Code, wantStatus, w.Body.String())
	}
	env := decodeEnv(t, w)
	if !strings.Contains(string(env.Data), wantCode) {
		t.Fatalf("data = %s, want code %q", env.Data, wantCode)
	}
}

// ——— 验收入口（TestD15） ———

// TestD15 is the domain-15 entry owned by this package: the access-log /
// user-access-log / visit admin HTTP endpoints over the real service/ops/
// accesslog services.
func TestD15(t *testing.T) {
	t.Run("V45326", testV45326AccessLogList)
	t.Run("V24962", testV24962UserAccessLogList)
	t.Run("V25023", testV25023UserAccessLogDelete)
	t.Run("V31745", testV31745VisitList)
	t.Run("V31800", testV31800VisitDelete)
}

// ——— V45326 GET /admin/access-logs ———

func seedAccessLogs(store *accesslogsvc.MemoryStore) {
	store.SeedAccessLog(accesslogsvc.AccessLogRow{ID: 1, Method: "GET", Path: "/api/pv", StatusCode: 200, IP: "10.0.0.1", IsAdmin: false, CreatedAt: "2026-12-01 08:00:00"})
	store.SeedAccessLog(accesslogsvc.AccessLogRow{ID: 2, Method: "POST", Path: "/admin/config", StatusCode: 403, IP: "10.0.0.2", IsAdmin: true, CreatedAt: "2026-12-02 09:00:00"})
	store.SeedAccessLog(accesslogsvc.AccessLogRow{ID: 3, Method: "GET", Path: "/admin/admins", StatusCode: 500, IP: "10.0.0.3", IsAdmin: true, CreatedAt: "2026-12-03 10:00:00"})
}

func testV45326AccessLogList(t *testing.T) {
	t.Run("list_success_dto", func(t *testing.T) {
		api, store := newRealAPI()
		r := newRouter(api)
		seedAccessLogs(store)

		w := do(t, r, http.MethodGet, "/admin/access-logs", "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		env := decodeEnv(t, w)
		var data struct {
			Items []struct {
				ID         int64  `json:"id"`
				Method     string `json:"method"`
				Path       string `json:"path"`
				StatusCode int    `json:"status_code"`
				IP         string `json:"ip"`
				IsAdmin    bool   `json:"is_admin"`
				CreatedAt  string `json:"created_at"`
			} `json:"items"`
			Pagination struct {
				Page       int `json:"page"`
				PerPage    int `json:"per_page"`
				Total      int `json:"total"`
				TotalPages int `json:"total_pages"`
			} `json:"pagination"`
		}
		decodeData(t, env, &data)
		if len(data.Items) != 3 || data.Pagination.Total != 3 {
			t.Fatalf("items=%d total=%d, want 3/3", len(data.Items), data.Pagination.Total)
		}
		if data.Pagination.Page != 1 || data.Pagination.PerPage != 20 || data.Pagination.TotalPages != 1 {
			t.Fatalf("pagination = %+v", data.Pagination)
		}
		// Newest first: id 3, 2, 1.
		if data.Items[0].ID != 3 || data.Items[1].ID != 2 || data.Items[2].ID != 1 {
			t.Fatalf("order = %+v, want id DESC", data.Items)
		}
		if data.Items[0].IsAdmin != true || data.Items[2].IsAdmin != false {
			t.Fatalf("is_admin mapping wrong: %+v", data.Items)
		}
		if data.Items[2].Method != "GET" || data.Items[2].StatusCode != 200 || data.Items[2].IP != "10.0.0.1" {
			t.Fatalf("row fields wrong: %+v", data.Items[2])
		}
	})

	t.Run("filters_and_unknown_key_422", func(t *testing.T) {
		api, store := newRealAPI()
		r := newRouter(api)
		seedAccessLogs(store)

		w := do(t, r, http.MethodGet, "/admin/access-logs?method=POST", "")
		if w.Code != http.StatusOK {
			t.Fatalf("method filter status = %d, want 200", w.Code)
		}
		env := decodeEnv(t, w)
		var data struct {
			Pagination struct {
				Total int `json:"total"`
			} `json:"pagination"`
		}
		decodeData(t, env, &data)
		if data.Pagination.Total != 1 {
			t.Fatalf("method=POST total = %d, want 1", data.Pagination.Total)
		}

		// unknown key → 422 validation_failed
		w = do(t, r, http.MethodGet, "/admin/access-logs?bogus=1", "")
		assertErrorCode(t, w, http.StatusUnprocessableEntity, "validation_failed")

		// unpaired from → 422 (cross-field rule lives in the service)
		w = do(t, r, http.MethodGet, "/admin/access-logs?from=2026-12-01", "")
		assertErrorCode(t, w, http.StatusUnprocessableEntity, "validation_failed")

		// status_code out of range → 422
		w = do(t, r, http.MethodGet, "/admin/access-logs?status_code=999", "")
		assertErrorCode(t, w, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("no_update_or_delete_route", func(t *testing.T) {
		api, _ := newRealAPI()
		r := newRouter(api)
		// access_log is sampled + read-only: no PUT/POST/DELETE route exists, so
		// any write verb falls through to gin's 404, never a write.
		for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
			w := do(t, r, m, "/admin/access-logs", `{}`)
			if w.Code != http.StatusNotFound {
				t.Fatalf("%s /admin/access-logs status = %d, want 404 (read-only)", m, w.Code)
			}
		}
	})

	t.Run("unauthenticated_401", func(t *testing.T) {
		api := NewAccessLogApi(nil, nil, nil, fixedActor{err: errors.New("expired")})
		r := newRouter(api)
		w := do(t, r, http.MethodGet, "/admin/access-logs", "")
		assertErrorCode(t, w, http.StatusUnauthorized, "unauthorized")
	})

	t.Run("no_permission_403", func(t *testing.T) {
		api := NewAccessLogApi(nil, nil, nil, fixedActor{set: permissions.NewSet()})
		r := newRouter(api)
		w := do(t, r, http.MethodGet, "/admin/access-logs", "")
		assertErrorCode(t, w, http.StatusForbidden, "forbidden")
	})
}

// ——— V24962 GET /admin/user-access-logs ———

func seedUserAccessLogs(store *accesslogsvc.MemoryStore) {
	store.SeedUserAccessLog(accesslogsvc.UserAccessLogRow{ID: 1, UserID: 0, UserName: "", Action: "login_fail", IP: "1.2.3.4", UA: "ua1", Anonymized: 0, CreatedAt: strptr("2026-12-01 08:00:00")})
	store.SeedUserAccessLog(accesslogsvc.UserAccessLogRow{ID: 2, UserID: 7, UserName: "alice", Action: "login", IP: "5.6.7.8", UA: "ua2", Anonymized: 0, CreatedAt: strptr("2026-12-02 09:00:00")})
	store.SeedUserAccessLog(accesslogsvc.UserAccessLogRow{ID: 3, UserID: 8, UserName: "bob", Action: "play", IP: "9.10.11.12", UA: "ua3", Anonymized: 1, CreatedAt: nil})
}

func testV24962UserAccessLogList(t *testing.T) {
	t.Run("list_success_dto", func(t *testing.T) {
		api, store := newRealAPI()
		r := newRouter(api)
		seedUserAccessLogs(store)

		w := do(t, r, http.MethodGet, "/admin/user-access-logs", "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		env := decodeEnv(t, w)
		var data struct {
			Items []struct {
				ID         int64   `json:"id"`
				UserID     int64   `json:"user_id"`
				UserName   string  `json:"user_name"`
				Action     string  `json:"action"`
				Anonymized int     `json:"anonymized"`
				CreatedAt  *string `json:"created_at"`
				IsBanned   bool    `json:"is_banned"`
				IPBlockID  *int64  `json:"ip_block_id"`
			} `json:"items"`
			Pagination struct {
				Total int `json:"total"`
			} `json:"pagination"`
		}
		decodeData(t, env, &data)
		if len(data.Items) != 3 || data.Pagination.Total != 3 {
			t.Fatalf("items=%d total=%d, want 3/3", len(data.Items), data.Pagination.Total)
		}
		if data.Items[0].ID != 3 {
			t.Fatalf("order: first id = %d, want 3 (id DESC)", data.Items[0].ID)
		}
		if data.Items[2].ID != 1 || data.Items[2].UserName != "" || data.Items[2].Action != "login_fail" {
			t.Fatalf("row fields wrong: %+v", data.Items[2])
		}
		if data.Items[0].CreatedAt != nil {
			t.Fatalf("null created_at should serialize null, got %v", *data.Items[0].CreatedAt)
		}
	})

	t.Run("unknown_key_and_bad_action_422", func(t *testing.T) {
		api, store := newRealAPI()
		r := newRouter(api)
		seedUserAccessLogs(store)

		w := do(t, r, http.MethodGet, "/admin/user-access-logs?bogus=1", "")
		assertErrorCode(t, w, http.StatusUnprocessableEntity, "validation_failed")

		w = do(t, r, http.MethodGet, "/admin/user-access-logs?action=hack", "")
		assertErrorCode(t, w, http.StatusUnprocessableEntity, "validation_failed")

		w = do(t, r, http.MethodGet, "/admin/user-access-logs?user_id=-1", "")
		assertErrorCode(t, w, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("unauthenticated_401", func(t *testing.T) {
		api := NewAccessLogApi(nil, nil, nil, fixedActor{err: errors.New("expired")})
		r := newRouter(api)
		w := do(t, r, http.MethodGet, "/admin/user-access-logs", "")
		assertErrorCode(t, w, http.StatusUnauthorized, "unauthorized")
	})

	t.Run("no_permission_403", func(t *testing.T) {
		api := NewAccessLogApi(nil, nil, nil, fixedActor{set: permissions.NewSet()})
		r := newRouter(api)
		w := do(t, r, http.MethodGet, "/admin/user-access-logs", "")
		assertErrorCode(t, w, http.StatusForbidden, "forbidden")
	})
}

// ——— V25023 DELETE /admin/user-access-logs ———

func testV25023UserAccessLogDelete(t *testing.T) {
	t.Run("delete_by_ids", func(t *testing.T) {
		api, store := newRealAPI()
		r := newRouter(api)
		seedUserAccessLogs(store)

		w := do(t, r, http.MethodDelete, "/admin/user-access-logs", `{"ids":[1,2]}`)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		env := decodeEnv(t, w)
		var data struct {
			Deleted int `json:"deleted"`
		}
		decodeData(t, env, &data)
		if data.Deleted != 2 {
			t.Fatalf("deleted = %d, want 2", data.Deleted)
		}
		// Only id 3 remains.
		remaining := listUserAccessLogCount(store)
		if remaining != 1 {
			t.Fatalf("remaining = %d, want 1", remaining)
		}
	})

	t.Run("delete_all", func(t *testing.T) {
		api, store := newRealAPI()
		r := newRouter(api)
		seedUserAccessLogs(store)

		w := do(t, r, http.MethodDelete, "/admin/user-access-logs", `{"all":true}`)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		var data struct {
			Deleted int `json:"deleted"`
		}
		decodeData(t, decodeEnv(t, w), &data)
		if data.Deleted != 3 {
			t.Fatalf("deleted = %d, want 3", data.Deleted)
		}
		if listUserAccessLogCount(store) != 0 {
			t.Fatal("store not empty after delete-all")
		}
	})

	t.Run("denied_delete_does_not_write", func(t *testing.T) {
		// Actor WITHOUT security.update: the coarse check rejects before the
		// service runs; nothing is deleted.
		store := accesslogsvc.NewMemoryStore()
		seedUserAccessLogs(store)
		api := NewAccessLogApi(nil,
			accesslogsvc.NewUserAccessLogService(store, grantAll{}, nil),
			nil,
			fixedActor{set: securityReadPoint()}) // security.read only, no security.update
		r := newRouter(api)

		w := do(t, r, http.MethodDelete, "/admin/user-access-logs", `{"ids":[1]}`)
		assertErrorCode(t, w, http.StatusForbidden, "forbidden")
		if listUserAccessLogCount(store) != 3 {
			t.Fatalf("denied delete mutated the store: remaining = %d, want 3", listUserAccessLogCount(store))
		}
	})

	t.Run("service_deny_propagates_403_no_write", func(t *testing.T) {
		// Actor HAS the point, but the service's own Authorizer denies: the
		// handler maps ErrForbidden → 403 and the store is untouched.
		store := accesslogsvc.NewMemoryStore()
		seedUserAccessLogs(store)
		api := NewAccessLogApi(nil,
			accesslogsvc.NewUserAccessLogService(store, denyAll{}, nil),
			nil,
			fixedActor{set: securityUpdatePoint()})
		r := newRouter(api)

		w := do(t, r, http.MethodDelete, "/admin/user-access-logs", `{"ids":[1]}`)
		assertErrorCode(t, w, http.StatusForbidden, "forbidden")
		if listUserAccessLogCount(store) != 3 {
			t.Fatalf("service-denied delete mutated the store: remaining = %d, want 3", listUserAccessLogCount(store))
		}
	})

	t.Run("bad_body_422", func(t *testing.T) {
		api, store := newRealAPI()
		r := newRouter(api)
		seedUserAccessLogs(store)

		for _, body := range []string{
			``, `[]`, `{}`, `{"ids":[],"all":true}`, `{"ids":[0]}`, `{"all":false}`,
			`{"ids":["1"]}`, `{"foo":1}`,
		} {
			w := do(t, r, http.MethodDelete, "/admin/user-access-logs", body)
			assertErrorCode(t, w, http.StatusUnprocessableEntity, "validation_failed")
		}
		if listUserAccessLogCount(store) != 3 {
			t.Fatalf("rejected bodies mutated the store: remaining = %d, want 3", listUserAccessLogCount(store))
		}
	})
}

// ——— V31745 GET /admin/visits ———

func seedVisits(store *accesslogsvc.MemoryStore) {
	store.SeedVisit(accesslogsvc.VisitRow{ID: 1, UserID: 0, IP: "10.0.0.1", Referer: "http://a.example/x", CreatedAt: "2026-12-01 08:00:00"})
	store.SeedVisit(accesslogsvc.VisitRow{ID: 2, UserID: 5, IP: "10.0.0.2", Referer: "https://b.example/y", CreatedAt: "2026-12-03 09:00:00"})
	store.SeedVisit(accesslogsvc.VisitRow{ID: 3, UserID: 0, IP: "10.0.0.3", Referer: "", CreatedAt: "2026-12-05 10:00:00"})
}

func testV31745VisitList(t *testing.T) {
	t.Run("list_success_dto_visit_mid", func(t *testing.T) {
		api, store := newRealAPI()
		r := newRouter(api)
		seedVisits(store)

		w := do(t, r, http.MethodGet, "/admin/visits", "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		env := decodeEnv(t, w)
		var data struct {
			Items []struct {
				ID        int64  `json:"id"`
				UserID    int64  `json:"user_id"`
				Referer   string `json:"referer"`
				CreatedAt string `json:"created_at"`
				VisitMid  int    `json:"visit_mid"`
			} `json:"items"`
			Pagination struct {
				Total int `json:"total"`
			} `json:"pagination"`
		}
		decodeData(t, env, &data)
		if len(data.Items) != 3 || data.Pagination.Total != 3 {
			t.Fatalf("items=%d total=%d, want 3/3", len(data.Items), data.Pagination.Total)
		}
		byID := map[int64]int{}
		for _, it := range data.Items {
			byID[it.ID] = it.VisitMid
		}
		if byID[1] != 11 || byID[3] != 11 {
			t.Fatalf("guest visit_mid = %d/%d, want 11/11", byID[1], byID[3])
		}
		if byID[2] != 6 {
			t.Fatalf("member visit_mid = %d, want 6", byID[2])
		}
	})

	t.Run("filters", func(t *testing.T) {
		api, store := newRealAPI()
		r := newRouter(api)
		seedVisits(store)

		w := do(t, r, http.MethodGet, "/admin/visits?user_id=5", "")
		if w.Code != http.StatusOK {
			t.Fatalf("user_id filter status = %d", w.Code)
		}
		var data struct {
			Pagination struct {
				Total int `json:"total"`
			} `json:"pagination"`
		}
		decodeData(t, decodeEnv(t, w), &data)
		if data.Pagination.Total != 1 {
			t.Fatalf("user_id=5 total = %d, want 1", data.Pagination.Total)
		}
	})

	t.Run("unknown_key_and_bad_days_422", func(t *testing.T) {
		api, store := newRealAPI()
		r := newRouter(api)
		seedVisits(store)

		w := do(t, r, http.MethodGet, "/admin/visits?bogus=1", "")
		assertErrorCode(t, w, http.StatusUnprocessableEntity, "validation_failed")

		w = do(t, r, http.MethodGet, "/admin/visits?days=-1", "")
		assertErrorCode(t, w, http.StatusUnprocessableEntity, "validation_failed")

		w = do(t, r, http.MethodGet, "/admin/visits?user_id=0", "")
		assertErrorCode(t, w, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("unauthenticated_401", func(t *testing.T) {
		api := NewAccessLogApi(nil, nil, nil, fixedActor{err: errors.New("expired")})
		r := newRouter(api)
		w := do(t, r, http.MethodGet, "/admin/visits", "")
		assertErrorCode(t, w, http.StatusUnauthorized, "unauthorized")
	})

	t.Run("no_permission_403", func(t *testing.T) {
		api := NewAccessLogApi(nil, nil, nil, fixedActor{set: permissions.NewSet()})
		r := newRouter(api)
		w := do(t, r, http.MethodGet, "/admin/visits", "")
		assertErrorCode(t, w, http.StatusForbidden, "forbidden")
	})
}

// ——— V31800 DELETE /admin/visits ———

func testV31800VisitDelete(t *testing.T) {
	t.Run("delete_by_ids", func(t *testing.T) {
		api, store := newRealAPI()
		r := newRouter(api)
		seedVisits(store)

		w := do(t, r, http.MethodDelete, "/admin/visits", `{"ids":[1]}`)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		var data struct {
			Deleted int `json:"deleted"`
		}
		decodeData(t, decodeEnv(t, w), &data)
		if data.Deleted != 1 {
			t.Fatalf("deleted = %d, want 1", data.Deleted)
		}
		if listVisitCount(store) != 2 {
			t.Fatalf("remaining = %d, want 2", listVisitCount(store))
		}
	})

	t.Run("denied_delete_does_not_write", func(t *testing.T) {
		store := accesslogsvc.NewMemoryStore()
		seedVisits(store)
		api := NewAccessLogApi(nil, nil,
			accesslogsvc.NewVisitService(store, grantAll{}, nil),
			fixedActor{set: visitReadPoint()}) // visit.read only, no visit.delete
		r := newRouter(api)

		w := do(t, r, http.MethodDelete, "/admin/visits", `{"ids":[1]}`)
		assertErrorCode(t, w, http.StatusForbidden, "forbidden")
		if listVisitCount(store) != 3 {
			t.Fatalf("denied delete mutated the store: remaining = %d, want 3", listVisitCount(store))
		}
	})

	t.Run("bad_body_422", func(t *testing.T) {
		api, store := newRealAPI()
		r := newRouter(api)
		seedVisits(store)

		for _, body := range []string{``, `{}`, `{"ids":[]}`, `{"all":"true"}`} {
			w := do(t, r, http.MethodDelete, "/admin/visits", body)
			assertErrorCode(t, w, http.StatusUnprocessableEntity, "validation_failed")
		}
		if listVisitCount(store) != 3 {
			t.Fatalf("rejected bodies mutated the store: remaining = %d, want 3", listVisitCount(store))
		}
	})
}

// ——— 权限分离（越权不读） / 错误映射 ———

// spyOK* return a successful empty result, so the handler can prove a
// permission gate opened (200) without touching a real store.
type spyOKAccessLog struct{}

func (spyOKAccessLog) List(context.Context, accesslogsvc.AccessLogQuery) (accesslogsvc.Page[accesslogsvc.AccessLogRow], error) {
	return accesslogsvc.Page[accesslogsvc.AccessLogRow]{Items: []accesslogsvc.AccessLogRow{}, Total: 0, Page: 1, PerPage: 20}, nil
}

type spyOKUserAccessLog struct{}

func (spyOKUserAccessLog) List(context.Context, accesslogsvc.UserAccessLogQuery) (accesslogsvc.Page[accesslogsvc.UserAccessLogRow], error) {
	return accesslogsvc.Page[accesslogsvc.UserAccessLogRow]{Items: []accesslogsvc.UserAccessLogRow{}, Total: 0, Page: 1, PerPage: 20}, nil
}
func (spyOKUserAccessLog) Delete(context.Context, accesslogsvc.DeleteTarget) (int, error) {
	return 0, nil
}

type spyOKVisit struct{}

func (spyOKVisit) List(context.Context, accesslogsvc.VisitQuery) (accesslogsvc.Page[accesslogsvc.VisitRow], error) {
	return accesslogsvc.Page[accesslogsvc.VisitRow]{Items: []accesslogsvc.VisitRow{}, Total: 0, Page: 1, PerPage: 20}, nil
}
func (spyOKVisit) Delete(context.Context, accesslogsvc.DeleteTarget) (int, error) { return 0, nil }

// spyOKAPI builds an adapter whose services all succeed, so the permission
// gate is the only thing under test.
func spyOKAPI(set *permissions.Set) *AccessLogApi {
	return NewAccessLogApi(spyOKAccessLog{}, spyOKUserAccessLog{}, spyOKVisit{}, fixedActor{set: set})
}

// TestAccessLogPermissionSeparation pins the coarse points: each point
// authorizes exactly its own endpoint family and nothing else, so a role
// holding one point cannot read another family's logs (越权不读).
func TestAccessLogPermissionSeparation(t *testing.T) {
	cases := []struct {
		name string
		set  *permissions.Set
		ok   []string // paths allowed for this set
	}{
		{
			name: "access_log_read",
			set:  accessLogReadPoint(),
			ok:   []string{"/admin/access-logs"},
		},
		{
			name: "security_read",
			set:  securityReadPoint(),
			ok:   []string{"/admin/user-access-logs"},
		},
		{
			name: "visit_read",
			set:  visitReadPoint(),
			ok:   []string{"/admin/visits"},
		},
	}
	allReads := []struct {
		path string
	}{
		{"/admin/access-logs"},
		{"/admin/user-access-logs"},
		{"/admin/visits"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			allowed := make(map[string]bool, len(tc.ok))
			for _, p := range tc.ok {
				allowed[p] = true
			}
			api := spyOKAPI(tc.set)
			r := newRouter(api)
			for _, rd := range allReads {
				w := do(t, r, http.MethodGet, rd.path, "")
				if allowed[rd.path] {
					if w.Code != http.StatusOK {
						t.Fatalf("GET %s status = %d, want 200 (point gate opened)", rd.path, w.Code)
					}
				} else {
					assertErrorCode(t, w, http.StatusForbidden, "forbidden")
				}
			}
		})
	}
}

// TestAccessLogWildcardAuthorizesAll pins the super-admin Wildcard marker.
func TestAccessLogWildcardAuthorizesAll(t *testing.T) {
	api := spyOKAPI(permissions.NewSet(permissions.Wildcard))
	r := newRouter(api)
	for _, rd := range []struct{ method, path, body string }{
		{http.MethodGet, "/admin/access-logs", ""},
		{http.MethodGet, "/admin/user-access-logs", ""},
		{http.MethodDelete, "/admin/user-access-logs", `{"ids":[1]}`},
		{http.MethodGet, "/admin/visits", ""},
		{http.MethodDelete, "/admin/visits", `{"ids":[1]}`},
	} {
		w := do(t, r, rd.method, rd.path, rd.body)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s status = %d, wildcard must authorize (200)", rd.method, rd.path, w.Code)
		}
	}
}

// spyErrorService fails every call with err, for the internal-error mapping.
type spyAccessLogErr struct{}

func (spyAccessLogErr) List(context.Context, accesslogsvc.AccessLogQuery) (accesslogsvc.Page[accesslogsvc.AccessLogRow], error) {
	return accesslogsvc.Page[accesslogsvc.AccessLogRow]{}, errors.New("boom")
}

// TestAccessLogServiceErrorMapsInternalError proves a service failure maps to
// 500 internal_error without leaking the underlying error text.
func TestAccessLogServiceErrorMapsInternalError(t *testing.T) {
	api := NewAccessLogApi(spyAccessLogErr{}, nil, nil, fixedActor{set: fullSet()})
	r := newRouter(api)
	w := do(t, r, http.MethodGet, "/admin/access-logs", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	assertErrorCode(t, w, http.StatusInternalServerError, "internal_error")
	if strings.Contains(w.Body.String(), "boom") {
		t.Fatalf("internal detail leaked: %s", w.Body.String())
	}
}

// ——— 测试辅助 ———

// listUserAccessLogCount reads the current user_access_log row count through a
// freshly-authorized real service over the same MemoryStore.
func listUserAccessLogCount(store *accesslogsvc.MemoryStore) int {
	pg, err := accesslogsvc.NewUserAccessLogService(store, grantAll{}, nil).List(context.Background(), accesslogsvc.UserAccessLogQuery{})
	if err != nil {
		panic(err)
	}
	return pg.Total
}

func listVisitCount(store *accesslogsvc.MemoryStore) int {
	pg, err := accesslogsvc.NewVisitService(store, grantAll{}, nil).List(context.Background(), accesslogsvc.VisitQuery{})
	if err != nil {
		panic(err)
	}
	return pg.Total
}

func strptr(s string) *string { return &s }
