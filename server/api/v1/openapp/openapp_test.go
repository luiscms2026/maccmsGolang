package openapp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapp/credentials"
	"github.com/gin-gonic/gin"
)

// testKey is a synthetic 32-byte AES key for tests only.
func testKey() []byte { return bytes.Repeat([]byte{0x2a}, 32) }

// staticActor is a synthetic ActorResolver returning a fixed permission set.
type staticActor struct {
	id  uint
	set *permissions.Set
}

func (s staticActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return s.id, s.set, nil
}

// countingService wraps an OpenAppService and counts every call, proving
// whether a handler reached the store-backed service.
type countingService struct {
	inner OpenAppService
	mu    sync.Mutex
	calls int
}

func (s *countingService) List(ctx context.Context, q credentials.ListQuery) (credentials.Page, error) {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
	return s.inner.List(ctx, q)
}

func (s *countingService) Create(ctx context.Context, in credentials.CreateInput) (*credentials.OpenApp, error) {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
	return s.inner.Create(ctx, in)
}

func (s *countingService) Detail(ctx context.Context, id uint64) (*credentials.OpenApp, error) {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
	return s.inner.Detail(ctx, id)
}

func (s *countingService) Update(ctx context.Context, id uint64, in credentials.UpdateInput) (*credentials.OpenApp, error) {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
	return s.inner.Update(ctx, id, in)
}

func (s *countingService) UpdateStatus(ctx context.Context, id uint64, status int8) (*credentials.OpenApp, error) {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
	return s.inner.UpdateStatus(ctx, id, status)
}

func (s *countingService) ResetSecret(ctx context.Context, id uint64) (*credentials.OpenApp, error) {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
	return s.inner.ResetSecret(ctx, id)
}

func (s *countingService) Delete(ctx context.Context, id uint64) error {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
	return s.inner.Delete(ctx, id)
}

// fixture aggregates a real MemoryStore-backed service plus the test key
// protector used to reveal the persisted secret.
type fixture struct {
	svc   *credentials.Service
	store *credentials.MemoryStore
	prot  *credentials.AESProtector
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	store := credentials.NewMemoryStore()
	prot, err := credentials.NewAESProtector(testKey())
	if err != nil {
		t.Fatalf("NewAESProtector: %v", err)
	}
	svc := credentials.New(store, credentials.NewMemoryCache(), nil, prot)
	return &fixture{svc: svc, store: store, prot: prot}
}

func newRouter(api *OpenAppApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitOpenAppRouter(r.Group("/admin"), api)
	return r
}

func wildcard() *permissions.Set { return permissions.NewSet(permissions.Wildcard) }

func points(t *testing.T, names ...string) *permissions.Set {
	t.Helper()
	cat, err := permissions.DefaultCatalog()
	if err != nil {
		t.Fatalf("DefaultCatalog: %v", err)
	}
	set, err := cat.Resolve(names)
	if err != nil {
		t.Fatalf("Resolve(%v): %v", names, err)
	}
	return set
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

func dataString(env envelope, key string) string {
	s, _ := env.Data[key].(string)
	return s
}

// TestD17 is the D17 domain entry for the open-app management HTTP slice. It
// runs the acceptance slices this package owns: G01 (create → mask → reset),
// the coarse permission-point matrix, and the two hard security properties
// (permission denial never queries the store; responses/logs never leak the
// plaintext secret).
func TestD17(t *testing.T) {
	t.Run("G01", func(t *testing.T) {
		t.Run("create_then_mask_then_reset", testD17G01CreateMaskReset)
	})
	t.Run("permission", func(t *testing.T) {
		t.Run("denied_does_not_query_store", testD17PermissionDeniedNoQuery)
		t.Run("read_write_delete_point_matrix", testD17PermissionMatrix)
	})
	t.Run("desensitization", func(t *testing.T) {
		t.Run("read_paths_mask_and_errors_never_leak_secret", testD17Desensitization)
		t.Run("logs_never_leak_secret", testD17LogDesensitization)
	})
	t.Run("validation", func(t *testing.T) {
		t.Run("unknown_keys_and_bad_params_rejected", testD17Validation)
		t.Run("status_accepts_digit_string", testD17StatusDigitString)
	})
}

// testD17G01CreateMaskReset verifies the v11 G1 flow over HTTP: POST with the
// open_app.update point returns 201 with a one-shot plaintext app_secret; the
// follow-up GET returns the mask (never the plaintext) and the store holds only
// the protected representation; POST reset-secret returns a new plaintext that
// is different from the old one, and the old secret is no longer recoverable.
func testD17G01CreateMaskReset(t *testing.T) {
	f := newFixture(t)
	api := NewOpenAppApi(f.svc, staticActor{id: 1, set: wildcard()})
	r := newRouter(api)

	// Create → 201 + one-shot plaintext.
	w, env := doRequest(t, r, http.MethodPost, "/admin/open-apps", `{"name":"app-one"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create: status = %d, want 201 (body %s)", w.Code, w.Body.String())
	}
	secret := dataString(env, "app_secret")
	if secret == "" || secret == credentials.SecretMask {
		t.Fatalf("create: app_secret = %q, want one-shot plaintext", secret)
	}
	if dataString(env, "app_key") == "" {
		t.Fatal("create: app_key is empty")
	}

	// The store holds only the protected representation, never the plaintext.
	rows := f.store.Rows()
	if len(rows) != 1 {
		t.Fatalf("stored rows = %d, want 1", len(rows))
	}
	if rows[0].AppSecret == secret {
		t.Fatal("store holds the plaintext secret; protected storage violated")
	}
	revealed, err := f.prot.Reveal(context.Background(), rows[0].AppSecret)
	if err != nil {
		t.Fatalf("Reveal stored secret: %v", err)
	}
	if revealed != secret {
		t.Fatalf("Reveal(stored) = %q, want %q", revealed, secret)
	}

	// Detail → masked secret, not the plaintext.
	w, env = doRequest(t, r, http.MethodGet, "/admin/open-apps/1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("detail: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if got := dataString(env, "app_secret"); got != credentials.SecretMask {
		t.Fatalf("detail: app_secret = %q, want SecretMask", got)
	}
	if dataString(env, "app_secret") == secret {
		t.Fatal("detail leaked the plaintext secret")
	}

	// Reset-secret → new plaintext, different from the old one.
	w, env = doRequest(t, r, http.MethodPost, "/admin/open-apps/1/reset-secret", "")
	if w.Code != http.StatusOK {
		t.Fatalf("reset-secret: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	newSecret := dataString(env, "app_secret")
	if newSecret == "" || newSecret == credentials.SecretMask {
		t.Fatalf("reset-secret: app_secret = %q, want one-shot plaintext", newSecret)
	}
	if newSecret == secret {
		t.Fatalf("reset-secret returned the same secret %q; want a rotated one", newSecret)
	}

	// Old secret is no longer recoverable from storage.
	rows = f.store.Rows()
	revealedNew, err := f.prot.Reveal(context.Background(), rows[0].AppSecret)
	if err != nil {
		t.Fatalf("Reveal after reset: %v", err)
	}
	if revealedNew != newSecret {
		t.Fatalf("stored secret reveals %q, want new %q (old secret invalid)", revealedNew, newSecret)
	}
	if revealedNew == secret {
		t.Fatal("old secret still recoverable after reset")
	}
}

// testD17PermissionDeniedNoQuery proves 权限拒绝不查库: an actor holding only
// an unrelated point (admin.read) is refused 403 on every open-apps route and
// the store-backed service is never invoked.
func testD17PermissionDeniedNoQuery(t *testing.T) {
	f := newFixture(t)
	counting := &countingService{inner: f.svc}
	api := NewOpenAppApi(counting, staticActor{id: 1, set: points(t, "admin.read")})
	r := newRouter(api)

	cases := []struct{ method, path, body string }{
		{http.MethodGet, "/admin/open-apps", ""},
		{http.MethodPost, "/admin/open-apps", `{"name":"x"}`},
		{http.MethodGet, "/admin/open-apps/1", ""},
		{http.MethodPut, "/admin/open-apps/1", `{"name":"x"}`},
		{http.MethodDelete, "/admin/open-apps/1", ""},
		{http.MethodPost, "/admin/open-apps/1/reset-secret", ""},
		{http.MethodPut, "/admin/open-apps/1/status", `{"status":0}`},
	}
	for _, tc := range cases {
		w, env := doRequest(t, r, tc.method, tc.path, tc.body)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s %s: status = %d, want 403 (body %s)", tc.method, tc.path, w.Code, w.Body.String())
		}
		if dataString(env, "error") != "forbidden" {
			t.Fatalf("%s %s: error = %q, want forbidden", tc.method, tc.path, dataString(env, "error"))
		}
	}
	counting.mu.Lock()
	defer counting.mu.Unlock()
	if counting.calls != 0 {
		t.Fatalf("denied requests triggered %d service calls; want 0 (权限拒绝不查库)", counting.calls)
	}
}

// testD17PermissionMatrix pins the coarse point split: read grants only
// list/detail; update grants only create/update/reset/status; delete grants
// only delete; the wildcard grants everything.
func testD17PermissionMatrix(t *testing.T) {
	cases := []struct {
		name   string
		point  string
		method string
		path   string
		body   string
		want   int
	}{
		{"read_lists", "open_app.read", http.MethodGet, "/admin/open-apps", "", http.StatusOK},
		{"read_detail", "open_app.read", http.MethodGet, "/admin/open-apps/1", "", http.StatusOK},
		{"read_cannot_create", "open_app.read", http.MethodPost, "/admin/open-apps", `{"name":"x"}`, http.StatusForbidden},
		{"read_cannot_delete", "open_app.read", http.MethodDelete, "/admin/open-apps/1", "", http.StatusForbidden},

		{"update_creates", "open_app.update", http.MethodPost, "/admin/open-apps", `{"name":"x"}`, http.StatusCreated},
		{"update_patches", "open_app.update", http.MethodPut, "/admin/open-apps/1", `{"name":"y"}`, http.StatusOK},
		{"update_resets", "open_app.update", http.MethodPost, "/admin/open-apps/1/reset-secret", "", http.StatusOK},
		{"update_status", "open_app.update", http.MethodPut, "/admin/open-apps/1/status", `{"status":0}`, http.StatusOK},
		{"update_cannot_read", "open_app.update", http.MethodGet, "/admin/open-apps", "", http.StatusForbidden},
		{"update_cannot_delete", "open_app.update", http.MethodDelete, "/admin/open-apps/1", "", http.StatusForbidden},

		{"delete_deletes", "open_app.delete", http.MethodDelete, "/admin/open-apps/1", "", http.StatusOK},
		{"delete_cannot_read", "open_app.delete", http.MethodGet, "/admin/open-apps", "", http.StatusForbidden},
		{"delete_cannot_create", "open_app.delete", http.MethodPost, "/admin/open-apps", `{"name":"x"}`, http.StatusForbidden},

		{"wildcard_reads", "*", http.MethodGet, "/admin/open-apps", "", http.StatusOK},
		{"wildcard_creates", "*", http.MethodPost, "/admin/open-apps", `{"name":"x"}`, http.StatusCreated},
		{"wildcard_deletes", "*", http.MethodDelete, "/admin/open-apps/1", "", http.StatusOK},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			var set *permissions.Set
			if tc.point == "*" {
				set = wildcard()
			} else {
				set = points(t, tc.point)
			}
			api := NewOpenAppApi(f.svc, staticActor{id: 1, set: set})
			r := newRouter(api)

			// Seed an app id=1 for the routes that need an existing row.
			if _, err := f.svc.Create(context.Background(), credentials.CreateInput{Name: "seed"}); err != nil {
				t.Fatalf("seed: %v", err)
			}

			w, _ := doRequest(t, r, tc.method, tc.path, tc.body)
			if w.Code != tc.want {
				t.Fatalf("%s %s: status = %d, want %d (body %s)", tc.method, tc.path, w.Code, tc.want, w.Body.String())
			}
		})
	}
}

// testD17Desensitization verifies 响应与日志脱敏: list/detail/update/status
// return the mask, never the plaintext; every failure response carries only a
// fixed machine code and a generic message (no secret, no internal detail).
func testD17Desensitization(t *testing.T) {
	f := newFixture(t)
	api := NewOpenAppApi(f.svc, staticActor{id: 1, set: wildcard()})
	r := newRouter(api)

	// Create and capture the one-shot plaintext.
	_, env := doRequest(t, r, http.MethodPost, "/admin/open-apps", `{"name":"app-one","remark":"seed-remark"}`)
	secret := dataString(env, "app_secret")

	// Every read path must mask and must never echo the plaintext.
	readPaths := []struct{ method, path, body string }{
		{http.MethodGet, "/admin/open-apps", ""},
		{http.MethodGet, "/admin/open-apps/1", ""},
		{http.MethodPut, "/admin/open-apps/1", `{"name":"renamed"}`},
		{http.MethodPut, "/admin/open-apps/1/status", `{"status":0}`},
	}
	for _, tc := range readPaths {
		w, _ := doRequest(t, r, tc.method, tc.path, tc.body)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s: status = %d, want 200 (body %s)", tc.method, tc.path, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), secret) {
			t.Fatalf("%s %s: response leaked the plaintext secret", tc.method, tc.path)
		}
	}

	// Failure responses must be machine-code + generic message only.
	failPaths := []struct{ method, path, body string }{
		{http.MethodPost, "/admin/open-apps", `{"name":"x","bogus":1}`}, // unknown key
		{http.MethodGet, "/admin/open-apps/999999", ""},                 // not found
		{http.MethodPut, "/admin/open-apps/abc/status", `{"status":0}`}, // bad id
		{http.MethodPut, "/admin/open-apps/1/status", `{"status":9}`},   // bad status
	}
	for _, tc := range failPaths {
		w, env := doRequest(t, r, tc.method, tc.path, tc.body)
		if w.Code < 400 {
			t.Fatalf("%s %s: status = %d, want >=400 (body %s)", tc.method, tc.path, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), secret) {
			t.Fatalf("%s %s: error response leaked the plaintext secret", tc.method, tc.path)
		}
		if env.Code != 7 || env.Msg == "" || dataString(env, "error") == "" {
			t.Fatalf("%s %s: unexpected envelope %+v", tc.method, tc.path, env)
		}
	}
}

// testD17Validation verifies the v11 whitelist-key and parameter strictness:
// unknown body/query keys, a bad :id and an invalid status all map to 422
// validation_failed; a missing row maps to 404 not_found; delete is a hard
// delete (a follow-up detail is 404).
func testD17Validation(t *testing.T) {
	f := newFixture(t)
	api := NewOpenAppApi(f.svc, staticActor{id: 1, set: wildcard()})
	r := newRouter(api)

	// Unknown create key.
	w, env := doRequest(t, r, http.MethodPost, "/admin/open-apps", `{"name":"x","evil":true}`)
	if w.Code != http.StatusUnprocessableEntity || dataString(env, "error") != "validation_failed" {
		t.Fatalf("unknown create key: status=%d error=%q, want 422 validation_failed", w.Code, dataString(env, "error"))
	}

	// Unknown list query key.
	w, env = doRequest(t, r, http.MethodGet, "/admin/open-apps?bogus=1", "")
	if w.Code != http.StatusUnprocessableEntity || dataString(env, "error") != "validation_failed" {
		t.Fatalf("unknown query key: status=%d error=%q, want 422 validation_failed", w.Code, dataString(env, "error"))
	}

	// Bad per_page.
	w, _ = doRequest(t, r, http.MethodGet, "/admin/open-apps?per_page=0", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("per_page=0: status = %d, want 422", w.Code)
	}

	// Bad id.
	w, _ = doRequest(t, r, http.MethodGet, "/admin/open-apps/not-a-number", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad id: status = %d, want 422", w.Code)
	}

	// Missing row → 404 not_found.
	w, env = doRequest(t, r, http.MethodGet, "/admin/open-apps/999999", "")
	if w.Code != http.StatusNotFound || dataString(env, "error") != "not_found" {
		t.Fatalf("missing row: status=%d error=%q, want 404 not_found", w.Code, dataString(env, "error"))
	}

	// Explicit JSON null is rejected (v11 array_key_exists + strict type checks).
	w, _ = doRequest(t, r, http.MethodPost, "/admin/open-apps", `{"name":"x","scope":null}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("create scope=null: status = %d, want 422", w.Code)
	}
	w, _ = doRequest(t, r, http.MethodPost, "/admin/open-apps", `{"name":"x","daily_quota":null,"remark":null}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("create daily_quota/remark=null: status = %d, want 422", w.Code)
	}
	w, _ = doRequest(t, r, http.MethodPut, "/admin/open-apps/1", `{"name":null}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("update name=null: status = %d, want 422", w.Code)
	}

	// page upper bound (v11 Pagination::PAGE_MAX = 1e9): at the bound is OK;
	// one past it and a huge page are both 422 and must not panic.
	w, _ = doRequest(t, r, http.MethodGet, "/admin/open-apps?page=1000000000", "")
	if w.Code != http.StatusOK {
		t.Fatalf("page=1e9: status = %d, want 200", w.Code)
	}
	w, _ = doRequest(t, r, http.MethodGet, "/admin/open-apps?page=1000000001", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("page=1e9+1: status = %d, want 422", w.Code)
	}
	w, _ = doRequest(t, r, http.MethodGet, "/admin/open-apps?page=100000000000000000&per_page=100", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("huge page: status = %d, want 422 (no panic)", w.Code)
	}

	// Hard delete: create then delete then detail → 404.
	if _, err := f.svc.Create(context.Background(), credentials.CreateInput{Name: "gone"}); err != nil {
		t.Fatalf("create: %v", err)
	}
	w, _ = doRequest(t, r, http.MethodDelete, "/admin/open-apps/1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("delete: status = %d, want 200", w.Code)
	}
	w, _ = doRequest(t, r, http.MethodGet, "/admin/open-apps/1", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("detail after delete: status = %d, want 404 (hard delete)", w.Code)
	}
}

// testD17StatusDigitString verifies v11 assertStatus accepts a digit-only JSON
// string ("0"/"1") for PUT /status, not just a JSON integer, while rejecting
// out-of-range integers, booleans, floats, null and an absent status.
func testD17StatusDigitString(t *testing.T) {
	f := newFixture(t)
	api := NewOpenAppApi(f.svc, staticActor{id: 1, set: wildcard()})
	r := newRouter(api)

	if _, err := f.svc.Create(context.Background(), credentials.CreateInput{Name: "app-one"}); err != nil {
		t.Fatalf("create: %v", err)
	}

	for _, body := range []string{`{"status":"0"}`, `{"status":"1"}`, `{"status":0}`, `{"status":1}`} {
		w, _ := doRequest(t, r, http.MethodPut, "/admin/open-apps/1/status", body)
		if w.Code != http.StatusOK {
			t.Fatalf("PUT status body=%s: status = %d, want 200 (body %s)", body, w.Code, w.Body.String())
		}
	}
	for _, body := range []string{`{"status":"2"}`, `{"status":2}`, `{"status":true}`, `{"status":1.0}`, `{"status":null}`, `{}`} {
		w, _ := doRequest(t, r, http.MethodPut, "/admin/open-apps/1/status", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("PUT status body=%s: status = %d, want 422 (body %s)", body, w.Code, w.Body.String())
		}
	}
}

// testD17LogDesensitization proves 日志脱敏: with gin's request logger enabled
// (writing to a buffer), the one-shot plaintext secret — present in Create and
// ResetSecret response bodies — never appears in the log output. The logger is
// asserted non-empty so the check cannot pass vacuously.
func testD17LogDesensitization(t *testing.T) {
	f := newFixture(t)
	api := NewOpenAppApi(f.svc, staticActor{id: 1, set: wildcard()})

	gin.SetMode(gin.TestMode)
	r := gin.New()
	var buf bytes.Buffer
	r.Use(gin.LoggerWithWriter(&buf))
	InitOpenAppRouter(r.Group("/admin"), api)

	_, env := doRequest(t, r, http.MethodPost, "/admin/open-apps", `{"name":"app-one"}`)
	secret := dataString(env, "app_secret")
	if secret == "" || secret == credentials.SecretMask {
		t.Fatalf("create: app_secret = %q, want one-shot plaintext", secret)
	}

	// The secret is present on multiple response bodies; exercise those paths.
	doRequest(t, r, http.MethodGet, "/admin/open-apps", "")
	doRequest(t, r, http.MethodPost, "/admin/open-apps/1/reset-secret", "")

	if buf.Len() == 0 {
		t.Fatal("logger captured no output; log-desensitization assertion is vacuous")
	}
	if strings.Contains(buf.String(), secret) {
		t.Fatal("log output leaked the plaintext secret")
	}
}
