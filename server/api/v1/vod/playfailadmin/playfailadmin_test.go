package playfailadmin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	playfailadminsvc "github.com/flipped-aurora/gin-vue-admin/server/service/vod/playfailadmin"
	"github.com/gin-gonic/gin"
)

// stubAuthorizer is a deterministic playfailadminsvc.Authorizer for the HTTP
// tests: it grants only the permissions listed for a given admin id.
type stubAuthorizer struct {
	allowed map[int64]map[playfailadminsvc.Permission]bool
}

func newStubAuthorizer(adminID int64, perms ...playfailadminsvc.Permission) *stubAuthorizer {
	a := &stubAuthorizer{allowed: map[int64]map[playfailadminsvc.Permission]bool{adminID: {}}}
	for _, p := range perms {
		a.allowed[adminID][p] = true
	}
	return a
}

func (a *stubAuthorizer) Assert(_ context.Context, adminID int64, perm playfailadminsvc.Permission) error {
	if a.allowed[adminID] != nil && a.allowed[adminID][perm] {
		return nil
	}
	return errors.New("denied")
}

// staticActor is a synthetic ActorResolver returning a fixed admin id (or error).
type staticActor struct {
	id  int64
	err error
}

func (s staticActor) ResolveAdminID(*gin.Context) (int64, error) { return s.id, s.err }

func strp(s string) *string { return &s }

// newFixture wires a fresh adapter over a MemoryStore-backed service (synthetic
// values only; no DB/network), a stub authorizer and a static actor, then mounts
// the router. perms are granted to admin id 1; empty perms means default deny.
func newFixture(perms []playfailadminsvc.Permission, seeds ...playfailadminsvc.Seed) (*gin.Engine, *playfailadminsvc.MemoryStore) {
	store := playfailadminsvc.NewMemoryStore(seeds...)
	return newFixtureWithStore(perms, store), store
}

// newFixtureWithStore wires the adapter over a specific Store (the cleanup
// TOCTOU test injects a decorator around MemoryStore).
func newFixtureWithStore(perms []playfailadminsvc.Permission, store playfailadminsvc.Store) *gin.Engine {
	svc := playfailadminsvc.New(store, newStubAuthorizer(1, perms...))
	api := NewApi(svc, staticActor{id: 1})
	gin.SetMode(gin.TestMode)
	eng := gin.New()
	InitPlayFailAdminRouter(eng.Group("/admin"), api)
	return eng
}

// revertStore decorates MemoryStore to simulate a concurrent status revert: its
// DeleteIfStatus flips a specific row back to status 0 (the PUT .../status
// racing cleanup between the candidate SELECT and the conditional DELETE) and
// reports "no row deleted", so the service records status_changed and the row
// survives. All other methods delegate unchanged.
type revertStore struct {
	*playfailadminsvc.MemoryStore
	revertID uint32
}

func (s *revertStore) DeleteIfStatus(ctx context.Context, id uint32, status uint8) (bool, error) {
	if id == s.revertID {
		_ = s.MemoryStore.UpdateStatus(ctx, id, playfailadminsvc.StatusUnhandled)
		return false, nil
	}
	return s.MemoryStore.DeleteIfStatus(ctx, id, status)
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

func doRequest(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope) {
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
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode response %q: %v", w.Body.String(), err)
		}
	}
	return w, env
}

func dataError(env envelope) string {
	s, _ := env.Data["error"].(string)
	return s
}

// TestD02 is the domain-02 HTTP entry for this slice, grouping the five admin
// endpoints under their trace V ids so `go test -run '^TestD02$'` selects them
// instead of silently matching zero tests. The issue #2054 batch endpoints
// (V13943/V13988/V14033/V14078) are a separate slice and deliberately absent.
func TestD02(t *testing.T) {
	t.Run("V13698", func(t *testing.T) {
		t.Run("list_paginates_and_returns_items", testListPaginates)
		t.Run("list_order_time_sorts_by_last_fail_at", testListOrderTime)
		t.Run("list_unknown_key_422", testListUnknownKey)
		t.Run("list_no_permission_403", testListNoPermission)
	})
	t.Run("V13777", func(t *testing.T) {
		t.Run("batch_delete_by_ids", testBatchDelete)
		t.Run("batch_delete_strict_uint_rejections", testBatchDeleteStrictUint)
		t.Run("batch_delete_no_permission_403", testBatchDeleteNoPermission)
	})
	t.Run("V13819", func(t *testing.T) {
		t.Run("update_status_0_to_1_preserves_count_columns", testUpdateStatus)
		t.Run("update_status_strict_uint_rejections", testUpdateStatusStrictUint)
		t.Run("update_status_missing_404", testUpdateStatusMissing)
		t.Run("update_status_non_digit_id_404", testUpdateStatusNonDigitID)
		t.Run("update_status_no_permission_403", testUpdateStatusNoPermission)
	})
	t.Run("V13862", func(t *testing.T) {
		t.Run("clear_all_deletes_every_row", testClearAll)
		t.Run("clear_non_empty_body_422", testClearNonEmptyBody)
		t.Run("clear_all_no_permission_403", testClearAllNoPermission)
	})
	t.Run("V13900", func(t *testing.T) {
		t.Run("cleanup_deletes_only_handled_aged", testCleanup)
		t.Run("cleanup_before_required_422", testCleanupBeforeRequired)
		t.Run("cleanup_concurrent_status_revert_not_deleted", testCleanupStatusChanged)
		t.Run("cleanup_no_permission_403", testCleanupNoPermission)
	})
}

// testListPaginates asserts GET /admin/play-fails returns the GVA envelope with
// items + pagination and applies the filter.
func testListPaginates(t *testing.T) {
	eng, _ := newFixture([]playfailadminsvc.Permission{playfailadminsvc.PermRead},
		playfailadminsvc.Seed{VodID: 10, SID: 1, Status: playfailadminsvc.StatusUnhandled, VodName: "片A", FailCount: 1},
		playfailadminsvc.Seed{VodID: 10, SID: 2, Status: playfailadminsvc.StatusHandled, VodName: "片B", FailCount: 2},
		playfailadminsvc.Seed{VodID: 20, SID: 1, Status: playfailadminsvc.StatusUnhandled, VodName: "片C", FailCount: 3},
	)

	w, env := doRequest(t, eng, http.MethodGet, "/admin/play-fails?vod_id=10&page=1&per_page=20", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	items, ok := env.Data["items"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("items = %#v, want 2 rows", env.Data["items"])
	}
	pag, ok := env.Data["pagination"].(map[string]any)
	if !ok {
		t.Fatalf("pagination missing: %#v", env.Data)
	}
	if got := pag["total"]; got != float64(2) {
		t.Fatalf("pagination.total = %v, want 2", got)
	}
}

// testListOrderTime asserts order=time returns rows sorted by last_fail_at
// descending (the acceptance "列表按 last_fail_at 排序").
func testListOrderTime(t *testing.T) {
	eng, _ := newFixture([]playfailadminsvc.Permission{playfailadminsvc.PermRead},
		playfailadminsvc.Seed{VodID: 1, SID: 1, FailCount: 5, LastFailAt: strp("2026-01-10 00:00:00"), VodName: "早"},
		playfailadminsvc.Seed{VodID: 2, SID: 1, FailCount: 5, LastFailAt: strp("2026-03-10 00:00:00"), VodName: "最晚"},
		playfailadminsvc.Seed{VodID: 3, SID: 1, FailCount: 5, LastFailAt: strp("2026-02-10 00:00:00"), VodName: "晚"},
	)

	w, env := doRequest(t, eng, http.MethodGet, "/admin/play-fails?order=time", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	items := env.Data["items"].([]any)
	want := []float64{2, 3, 1} // vod_id order: 最晚(03-10) → 晚(02-10) → 早(01-10)
	for i, wv := range want {
		got := items[i].(map[string]any)["vod_id"]
		if got != wv {
			t.Fatalf("items[%d].vod_id = %v, want %v (order=time must sort last_fail_at DESC)", i, got, wv)
		}
	}
}

// testListUnknownKey asserts an unknown query key is 422 validation_failed.
func testListUnknownKey(t *testing.T) {
	eng, _ := newFixture([]playfailadminsvc.Permission{playfailadminsvc.PermRead})
	w, env := doRequest(t, eng, http.MethodGet, "/admin/play-fails?bogus=1", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if got := dataError(env); got != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", got)
	}
}

// testListNoPermission asserts a caller without playfail.read gets 403.
func testListNoPermission(t *testing.T) {
	eng, _ := newFixture(nil)
	w, env := doRequest(t, eng, http.MethodGet, "/admin/play-fails", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if got := dataError(env); got != "forbidden" {
		t.Fatalf("error = %q, want forbidden", got)
	}
}

// testBatchDelete asserts DELETE /admin/play-fails {ids:[...]} deletes rows
// regardless of status and returns {deleted:n}.
func testBatchDelete(t *testing.T) {
	eng, store := newFixture([]playfailadminsvc.Permission{playfailadminsvc.PermUpdate},
		playfailadminsvc.Seed{ID: 31, VodID: 1, SID: 1, Status: playfailadminsvc.StatusUnhandled},
		playfailadminsvc.Seed{ID: 32, VodID: 2, SID: 1, Status: playfailadminsvc.StatusHandled},
		playfailadminsvc.Seed{ID: 33, VodID: 3, SID: 1, Status: playfailadminsvc.StatusUnhandled},
	)

	w, env := doRequest(t, eng, http.MethodDelete, "/admin/play-fails", `{"ids":[31,32,999]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if got := env.Data["deleted"]; got != float64(2) {
		t.Fatalf("deleted = %v, want 2", got)
	}
	if store.StatusOf(31) != -1 || store.StatusOf(32) != -1 || store.StatusOf(33) == -1 {
		t.Fatal("ids 31/32 must be deleted, 33 must remain")
	}
}

// testBatchDeleteStrictUint asserts the wire-level strict-uint rejections:
// non-list ids, empty list, zero, float, leading-zero string, exponent and
// unknown keys all map to 422 and delete nothing.
func testBatchDeleteStrictUint(t *testing.T) {
	eng, store := newFixture([]playfailadminsvc.Permission{playfailadminsvc.PermUpdate},
		playfailadminsvc.Seed{ID: 1, VodID: 1, SID: 1},
	)
	for _, body := range []string{
		`{"ids":[1.5]}`,
		`{"ids":["01"]}`,
		`{"ids":[0]}`,
		`{"ids":[]}`,
		`{"ids":1}`,
		`{"ids":{"a":1}}`,
		`{"ids":[1],"extra":1}`,
		`{}`,
	} {
		w, _ := doRequest(t, eng, http.MethodDelete, "/admin/play-fails", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q status = %d, want 422 (body %s)", body, w.Code, w.Body.String())
		}
	}
	if store.Count() != 1 {
		t.Fatalf("store count = %d, want 1 (rejected requests must not delete)", store.Count())
	}
}

// testBatchDeleteNoPermission asserts a caller without playfail.update gets 403.
func testBatchDeleteNoPermission(t *testing.T) {
	eng, _ := newFixture(nil)
	w, env := doRequest(t, eng, http.MethodDelete, "/admin/play-fails", `{"ids":[1]}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if got := dataError(env); got != "forbidden" {
		t.Fatalf("error = %q, want forbidden", got)
	}
}

// testUpdateStatus asserts PUT /admin/play-fails/:id/status flips the status and
// leaves the read-only count columns untouched.
func testUpdateStatus(t *testing.T) {
	eng, store := newFixture([]playfailadminsvc.Permission{playfailadminsvc.PermUpdate},
		playfailadminsvc.Seed{ID: 10, VodID: 1, SID: 1, Status: playfailadminsvc.StatusUnhandled, FailCount: 7},
	)

	w, env := doRequest(t, eng, http.MethodPut, "/admin/play-fails/10/status", `{"status":1}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if got := env.Data["status"]; got != float64(1) {
		t.Fatalf("status = %v, want 1", got)
	}
	if got := env.Data["fail_count"]; got != float64(7) {
		t.Fatalf("fail_count = %v, want 7 (count columns must not change)", got)
	}
	if store.StatusOf(10) != int(playfailadminsvc.StatusHandled) {
		t.Fatalf("store status = %d, want 1", store.StatusOf(10))
	}
}

// testUpdateStatusStrictUint asserts the strict-uint rejections for status:
// float, exponent, leading-zero string, out-of-range, null, bool, negative,
// unknown key and missing key all map to 422 with no write.
func testUpdateStatusStrictUint(t *testing.T) {
	eng, store := newFixture([]playfailadminsvc.Permission{playfailadminsvc.PermUpdate},
		playfailadminsvc.Seed{ID: 10, VodID: 1, SID: 1, Status: playfailadminsvc.StatusUnhandled},
	)
	for _, body := range []string{
		`{"status":"01"}`,
		`{"status":1.5}`,
		`{"status":1e3}`,
		`{"status":2}`,
		`{"status":256}`,
		`{"status":null}`,
		`{"status":true}`,
		`{"status":-1}`,
		`{"status":1,"extra":1}`,
		`{}`,
	} {
		w, _ := doRequest(t, eng, http.MethodPut, "/admin/play-fails/10/status", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q status = %d, want 422 (body %s)", body, w.Code, w.Body.String())
		}
	}
	if store.StatusOf(10) != int(playfailadminsvc.StatusUnhandled) {
		t.Fatal("rejected status updates must not write")
	}
}

// testUpdateStatusMissing asserts a valid status on a missing id is 404 not_found.
func testUpdateStatusMissing(t *testing.T) {
	eng, _ := newFixture([]playfailadminsvc.Permission{playfailadminsvc.PermUpdate})
	w, env := doRequest(t, eng, http.MethodPut, "/admin/play-fails/999/status", `{"status":1}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if got := dataError(env); got != "not_found" {
		t.Fatalf("error = %q, want not_found", got)
	}
}

// testUpdateStatusNonDigitID asserts a non-digit :id segment is a route miss (404).
func testUpdateStatusNonDigitID(t *testing.T) {
	eng, _ := newFixture([]playfailadminsvc.Permission{playfailadminsvc.PermUpdate})
	w, env := doRequest(t, eng, http.MethodPut, "/admin/play-fails/abc/status", `{"status":1}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if got := dataError(env); got != "not_found" {
		t.Fatalf("error = %q, want not_found", got)
	}
}

// testUpdateStatusNoPermission asserts a caller without playfail.update gets 403.
func testUpdateStatusNoPermission(t *testing.T) {
	eng, _ := newFixture(nil)
	w, env := doRequest(t, eng, http.MethodPut, "/admin/play-fails/1/status", `{"status":1}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if got := dataError(env); got != "forbidden" {
		t.Fatalf("error = %q, want forbidden", got)
	}
}

// testClearAll asserts POST /admin/play-fails/clear with an empty body deletes
// every row regardless of status.
func testClearAll(t *testing.T) {
	eng, store := newFixture([]playfailadminsvc.Permission{playfailadminsvc.PermUpdate},
		playfailadminsvc.Seed{VodID: 1, SID: 1, Status: playfailadminsvc.StatusUnhandled},
		playfailadminsvc.Seed{VodID: 2, SID: 1, Status: playfailadminsvc.StatusHandled},
	)

	w, env := doRequest(t, eng, http.MethodPost, "/admin/play-fails/clear", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if got := env.Data["deleted"]; got != float64(2) {
		t.Fatalf("deleted = %v, want 2", got)
	}
	if store.Count() != 0 {
		t.Fatalf("store count = %d, want 0", store.Count())
	}
}

// testClearNonEmptyBody asserts a non-empty clear body is 422 (v11 clear guard).
func testClearNonEmptyBody(t *testing.T) {
	eng, _ := newFixture([]playfailadminsvc.Permission{playfailadminsvc.PermUpdate})
	w, env := doRequest(t, eng, http.MethodPost, "/admin/play-fails/clear", `{"a":1}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if got := dataError(env); got != "validation_failed" {
		t.Fatalf("error = %q, want validation_failed", got)
	}
}

// testClearAllNoPermission asserts a caller without playfail.update gets 403.
func testClearAllNoPermission(t *testing.T) {
	eng, _ := newFixture(nil)
	w, env := doRequest(t, eng, http.MethodPost, "/admin/play-fails/clear", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if got := dataError(env); got != "forbidden" {
		t.Fatalf("error = %q, want forbidden", got)
	}
}

// testCleanup asserts POST /admin/play-fails/cleanup deletes only handled+aged
// rows and reports deleted/failed (the acceptance "cleanup 只删 status=1 且
// last_fail_at<before").
func testCleanup(t *testing.T) {
	old := strp("2020-01-01 00:00:00")
	recent := strp("2026-01-10 00:00:00")
	eng, store := newFixture([]playfailadminsvc.Permission{playfailadminsvc.PermUpdate},
		playfailadminsvc.Seed{ID: 1, VodID: 1, SID: 1, Status: playfailadminsvc.StatusHandled, LastFailAt: old},
		playfailadminsvc.Seed{ID: 2, VodID: 2, SID: 1, Status: playfailadminsvc.StatusHandled, LastFailAt: recent},
		playfailadminsvc.Seed{ID: 3, VodID: 3, SID: 1, Status: playfailadminsvc.StatusUnhandled, LastFailAt: old},
	)

	w, env := doRequest(t, eng, http.MethodPost, "/admin/play-fails/cleanup", `{"before":"2021-01-01 00:00:00"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if got := env.Data["deleted"]; got != float64(1) {
		t.Fatalf("deleted = %v, want 1", got)
	}
	if store.StatusOf(1) != -1 {
		t.Fatal("handled+aged row must be deleted")
	}
	if store.StatusOf(2) != int(playfailadminsvc.StatusHandled) {
		t.Fatal("handled+recent row must remain")
	}
	if store.StatusOf(3) != int(playfailadminsvc.StatusUnhandled) {
		t.Fatal("unhandled+aged row must remain")
	}
}

// testCleanupBeforeRequired asserts a missing/empty/non-string before is 422.
func testCleanupBeforeRequired(t *testing.T) {
	eng, _ := newFixture([]playfailadminsvc.Permission{playfailadminsvc.PermUpdate})
	for _, body := range []string{`{}`, `{"before":""}`, `{"before":123}`, `{"before":"不是日期"}`} {
		w, _ := doRequest(t, eng, http.MethodPost, "/admin/play-fails/cleanup", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q status = %d, want 422 (body %s)", body, w.Code, w.Body.String())
		}
	}
}

// testCleanupStatusChanged asserts the HTTP response surfaces the status_changed
// reason when a concurrent status revert lands between the candidate SELECT and
// the conditional DELETE (the acceptance "并发改回 status=0 不误删"): the row is
// not deleted and is reported in failed[] with reason status_changed.
func testCleanupStatusChanged(t *testing.T) {
	old := strp("2020-01-01 00:00:00")
	base := playfailadminsvc.NewMemoryStore(
		playfailadminsvc.Seed{ID: 11, VodID: 1, SID: 1, Status: playfailadminsvc.StatusHandled, LastFailAt: old},
		playfailadminsvc.Seed{ID: 12, VodID: 2, SID: 1, Status: playfailadminsvc.StatusHandled, LastFailAt: old},
	)
	store := &revertStore{MemoryStore: base, revertID: 12}
	eng := newFixtureWithStore([]playfailadminsvc.Permission{playfailadminsvc.PermUpdate}, store)

	w, env := doRequest(t, eng, http.MethodPost, "/admin/play-fails/cleanup", `{"before":"2021-01-01 00:00:00"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if got := env.Data["deleted"]; got != float64(1) {
		t.Fatalf("deleted = %v, want 1", got)
	}
	failed, ok := env.Data["failed"].([]any)
	if !ok || len(failed) != 1 {
		t.Fatalf("failed = %#v, want exactly one entry", env.Data["failed"])
	}
	entry := failed[0].(map[string]any)
	if entry["id"] != float64(12) || entry["reason"] != "status_changed" {
		t.Fatalf("failed[0] = %#v, want {id:12, reason:status_changed}", entry)
	}
	if store.StatusOf(12) != int(playfailadminsvc.StatusUnhandled) {
		t.Fatal("concurrently-reverted row must not be deleted (status flipped to 0)")
	}
}

// testCleanupNoPermission asserts a caller without playfail.update gets 403.
func testCleanupNoPermission(t *testing.T) {
	eng, _ := newFixture(nil)
	w, env := doRequest(t, eng, http.MethodPost, "/admin/play-fails/cleanup", `{"before":"2021-01-01 00:00:00"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if got := dataError(env); got != "forbidden" {
		t.Fatalf("error = %q, want forbidden", got)
	}
}

// TestPlayFailAdminActorUnauthorized asserts an actor Resolve error maps to 401
// unauthorized (the trace 401 column).
func TestPlayFailAdminActorUnauthorized(t *testing.T) {
	store := playfailadminsvc.NewMemoryStore()
	svc := playfailadminsvc.New(store, newStubAuthorizer(1, playfailadminsvc.PermRead))
	api := NewApi(svc, staticActor{err: errors.New("token expired")})
	gin.SetMode(gin.TestMode)
	eng := gin.New()
	InitPlayFailAdminRouter(eng.Group("/admin"), api)

	w, env := doRequest(t, eng, http.MethodGet, "/admin/play-fails", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if got := dataError(env); got != "unauthorized" {
		t.Fatalf("error = %q, want unauthorized", got)
	}
}
