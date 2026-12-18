package usage

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/quota"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapp/credentials"
	"github.com/gin-gonic/gin"
)

// fixedNow pins the day boundary to 2026-12-19 Asia/Shanghai, so the seeded
// quota counters below use the deterministic Ymd keys 20261219 … 20261213.
var fixedNow = time.Date(2026, 12, 19, 12, 0, 0, 0, time.FixedZone("Asia/Shanghai", 8*3600))

// fakeQuotaStore is a quota.Store backed by a pre-seeded map. UsageReport only
// reads via Peek, so the fake just returns the seeded counter values. peekErr
// injects a read failure for the store-error mapping test.
type fakeQuotaStore struct {
	counts  map[string]int64
	peekErr error
}

func (f *fakeQuotaStore) IncrementFixedWindow(_ context.Context, key string, _ time.Duration) (int64, error) {
	f.counts[key]++
	return f.counts[key], nil
}

func (f *fakeQuotaStore) Peek(_ context.Context, key string) (int64, error) {
	if f.peekErr != nil {
		return 0, f.peekErr
	}
	return f.counts[key], nil
}

func (f *fakeQuotaStore) TTL(_ context.Context, _ string) (time.Duration, error) {
	return 0, nil
}

// staticActor is a synthetic ActorResolver returning a fixed permission set.
type staticActor struct {
	id  uint
	set *permissions.Set
	err error
}

func (s staticActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return s.id, s.set, s.err
}

// countingApps wraps AppDetailReader and counts calls, proving whether a
// handler reached the existence check.
type countingApps struct {
	inner AppDetailReader
	calls int
}

func (c *countingApps) Detail(ctx context.Context, id uint64) (*credentials.OpenApp, error) {
	c.calls++
	return c.inner.Detail(ctx, id)
}

// countingQuota wraps QuotaReader and counts calls, proving whether a handler
// reached the usage read.
type countingQuota struct {
	inner QuotaReader
	calls int
}

func (c *countingQuota) UsageReport(ctx context.Context, appID uint64, days int) ([]quota.UsageSnapshot, error) {
	c.calls++
	return c.inner.UsageReport(ctx, appID, days)
}

// fixture wires a real quota service (fake store + pinned clock) and a real
// credentials service (MemoryStore) behind the HTTP adapter.
type fixture struct {
	credSvc  *credentials.Service
	quotaSvc *quota.OpenApiQuotaService
	qstore   *fakeQuotaStore
}

func newFixture(t *testing.T, seedApp bool) *fixture {
	t.Helper()
	prot, err := credentials.NewAESProtector(bytes.Repeat([]byte{0x2a}, 32))
	if err != nil {
		t.Fatalf("NewAESProtector: %v", err)
	}
	credSvc := credentials.New(credentials.NewMemoryStore(), credentials.NewMemoryCache(), nil, prot)
	if seedApp {
		if _, err := credSvc.Create(context.Background(), credentials.CreateInput{Name: "app-one"}); err != nil {
			t.Fatalf("seed create: %v", err)
		}
	}
	qstore := &fakeQuotaStore{counts: map[string]int64{
		"ratelimit:openapi_quota:1:20261219":          10,
		"ratelimit:openapi_quota_rejected:1:20261219": 3,
	}}
	quotaSvc := quota.New(qstore, quota.WithClock(func() time.Time { return fixedNow }))
	return &fixture{credSvc: credSvc, quotaSvc: quotaSvc, qstore: qstore}
}

func newRouter(api *UsageApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitUsageRouter(r.Group("/admin"), api)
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

// envelope is the GVA code/data/msg body for error decoding.
type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

// usageItem is the v11 wire shape {date, used, rejected}.
type usageItem struct {
	Date     string `json:"date"`
	Used     int64  `json:"used"`
	Rejected int64  `json:"rejected"`
}

// usageEnvelope decodes the success body {code, data:{items:[…]}, msg}.
type usageEnvelope struct {
	Code int `json:"code"`
	Data struct {
		Items []usageItem `json:"items"`
	} `json:"data"`
	Msg string `json:"msg"`
}

func doRequest(t *testing.T, r *gin.Engine, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func dataError(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode error body %q: %v", w.Body.String(), err)
	}
	s, _ := env.Data["error"].(string)
	return s
}

// TestD17 is the D17 domain entry for the open-app usage HTTP slice (trace
// V43220). It runs the acceptance slices this package owns: the v11 success
// shape, the days boundary/whitelist validation, the coarse permission-point
// matrix, and the two hard security properties (permission denial never
// queries the store; a missing app is 404 not an empty report).
func TestD17(t *testing.T) {
	t.Run("V43220", func(t *testing.T) {
		t.Run("success_shape_and_mapping", testV43220SuccessShape)
		t.Run("days_default_seven", testV43220DaysDefault)
		t.Run("days_bounds", testV43220DaysBounds)
		t.Run("unknown_key_rejected", testV43220UnknownKey)
	})
	t.Run("permission", func(t *testing.T) {
		t.Run("denied_does_not_query_store", testPermissionDeniedNoQuery)
		t.Run("read_point_matrix", testPermissionMatrix)
	})
	t.Run("not_found", func(t *testing.T) {
		t.Run("missing_app_is_404_before_days", testMissingApp404BeforeDays)
	})
}

// testV43220SuccessShape verifies the v11 success contract: GET
// /admin/open-apps/1/usage?days=1 returns 200 with {items:[{date,used,rejected}]}
// where used/rejected come from the live Valkey counters (today).
func testV43220SuccessShape(t *testing.T) {
	f := newFixture(t, true)
	api := NewUsageApi(f.quotaSvc, f.credSvc, staticActor{id: 1, set: wildcard()})
	r := newRouter(api)

	w := doRequest(t, r, http.MethodGet, "/admin/open-apps/1/usage?days=1")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var env usageEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode success body %q: %v", w.Body.String(), err)
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0 (success)", env.Code)
	}
	if len(env.Data.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(env.Data.Items))
	}
	got := env.Data.Items[0]
	if got.Date != "20261219" || got.Used != 10 || got.Rejected != 3 {
		t.Fatalf("item = %+v, want {date:20261219 used:10 rejected:3}", got)
	}
}

// testV43220DaysDefault verifies an absent `days` key defaults to
// UsageDefaultDays (7): seven items, newest first, from 20261219 down to
// 20261213, with today's live counters and zero-filled older days.
func testV43220DaysDefault(t *testing.T) {
	f := newFixture(t, true)
	api := NewUsageApi(f.quotaSvc, f.credSvc, staticActor{id: 1, set: wildcard()})
	r := newRouter(api)

	w := doRequest(t, r, http.MethodGet, "/admin/open-apps/1/usage")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var env usageEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(env.Data.Items) != 7 {
		t.Fatalf("items = %d, want 7 (default days)", len(env.Data.Items))
	}
	if env.Data.Items[0].Date != "20261219" || env.Data.Items[6].Date != "20261213" {
		t.Fatalf("date span = %q..%q, want 20261219..20261213", env.Data.Items[0].Date, env.Data.Items[6].Date)
	}
	if env.Data.Items[0].Used != 10 || env.Data.Items[0].Rejected != 3 {
		t.Fatalf("today = %+v, want used=10 rejected=3", env.Data.Items[0])
	}
}

// testV43220DaysBounds verifies the days boundary validation (v11 assertDays):
// days=1 and days=90 are accepted; 0, negative, >90, non-digit, decimal and
// overflow strings are all 422 validation_failed.
func testV43220DaysBounds(t *testing.T) {
	f := newFixture(t, true)
	api := NewUsageApi(f.quotaSvc, f.credSvc, staticActor{id: 1, set: wildcard()})
	r := newRouter(api)

	// Valid bounds.
	for _, q := range []string{"days=1", "days=90"} {
		w := doRequest(t, r, http.MethodGet, "/admin/open-apps/1/usage?"+q)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200 (body %s)", q, w.Code, w.Body.String())
		}
	}

	// Invalid bounds: out of range and non-digit/overflow strings.
	for _, q := range []string{
		"days=0", "days=-1", "days=91", "days=99999999999999999999",
		"days=abc", "days=1.5", "days=+7", "days=%207", "days=",
	} {
		w := doRequest(t, r, http.MethodGet, "/admin/open-apps/1/usage?"+q)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: status = %d, want 422 (body %s)", q, w.Code, w.Body.String())
		}
		if got := dataError(t, w); got != "validation_failed" {
			t.Fatalf("%s: error = %q, want validation_failed", q, got)
		}
	}
}

// testV43220UnknownKey verifies the days whitelist (v11 assertNoUnknownKeys):
// any query key other than `days` is 422 validation_failed.
func testV43220UnknownKey(t *testing.T) {
	f := newFixture(t, true)
	api := NewUsageApi(f.quotaSvc, f.credSvc, staticActor{id: 1, set: wildcard()})
	r := newRouter(api)

	w := doRequest(t, r, http.MethodGet, "/admin/open-apps/1/usage?bogus=1")
	if w.Code != http.StatusUnprocessableEntity || dataError(t, w) != "validation_failed" {
		t.Fatalf("unknown key: status=%d error=%q, want 422 validation_failed", w.Code, dataError(t, w))
	}
}

// testPermissionDeniedNoQuery proves 权限拒绝不查库: an actor holding only an
// unrelated point (admin.read) is refused 403 and neither the existence check
// nor the usage read is invoked.
func testPermissionDeniedNoQuery(t *testing.T) {
	f := newFixture(t, true)
	apps := &countingApps{inner: f.credSvc}
	qr := &countingQuota{inner: f.quotaSvc}
	api := NewUsageApi(qr, apps, staticActor{id: 1, set: points(t, "admin.read")})
	r := newRouter(api)

	w := doRequest(t, r, http.MethodGet, "/admin/open-apps/1/usage")
	if w.Code != http.StatusForbidden || dataError(t, w) != "forbidden" {
		t.Fatalf("denied: status=%d error=%q, want 403 forbidden", w.Code, dataError(t, w))
	}
	if apps.calls != 0 || qr.calls != 0 {
		t.Fatalf("denied request reached services: apps=%d quota=%d; want 0/0 (权限拒绝不查库)", apps.calls, qr.calls)
	}
}

// testPermissionMatrix pins the coarse point split for the usage endpoint:
// open_app.read and the wildcard grant the route; an unrelated point and an
// unauthenticated resolver (Resolve error) are refused.
func testPermissionMatrix(t *testing.T) {
	cases := []struct {
		name  string
		actor ActorResolver
		want  int
	}{
		{"read_point_allows", staticActor{id: 1, set: points(t, "open_app.read")}, http.StatusOK},
		{"wildcard_allows", staticActor{id: 1, set: wildcard()}, http.StatusOK},
		{"update_point_denied", staticActor{id: 1, set: points(t, "open_app.update")}, http.StatusForbidden},
		{"delete_point_denied", staticActor{id: 1, set: points(t, "open_app.delete")}, http.StatusForbidden},
		{"resolve_error_unauthorized", staticActor{id: 1, err: errBoom}, http.StatusUnauthorized},
		{"nil_set_denied", staticActor{id: 1, set: nil}, http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, true)
			api := NewUsageApi(f.quotaSvc, f.credSvc, tc.actor)
			r := newRouter(api)
			w := doRequest(t, r, http.MethodGet, "/admin/open-apps/1/usage")
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, tc.want, w.Body.String())
			}
		})
	}
}

// errBoom is a synthetic Resolve failure for the unauthorized case.
var errBoom = &resolveError{}

type resolveError struct{}

func (*resolveError) Error() string { return "resolve: boom" }

// testMissingApp404BeforeDays verifies v11 OpenApp::usage order: the app is
// resolved first, so a missing app is 404 even when the days query is also
// invalid (detail before days validation).
func testMissingApp404BeforeDays(t *testing.T) {
	f := newFixture(t, false) // no app seeded → id 1 does not exist
	api := NewUsageApi(f.quotaSvc, f.credSvc, staticActor{id: 1, set: wildcard()})
	r := newRouter(api)

	// Missing app with a valid days query → 404 not_found.
	w := doRequest(t, r, http.MethodGet, "/admin/open-apps/1/usage?days=1")
	if w.Code != http.StatusNotFound || dataError(t, w) != "not_found" {
		t.Fatalf("missing app: status=%d error=%q, want 404 not_found", w.Code, dataError(t, w))
	}

	// Missing app with an INVALID days query still 404 (detail runs first), not 422.
	w = doRequest(t, r, http.MethodGet, "/admin/open-apps/1/usage?days=0")
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing app + days=0: status = %d, want 404 (detail before days)", w.Code)
	}

	// A non-numeric id is 422 validation_failed (path shape, before the store).
	w = doRequest(t, r, http.MethodGet, "/admin/open-apps/not-a-number/usage")
	if w.Code != http.StatusUnprocessableEntity || dataError(t, w) != "validation_failed" {
		t.Fatalf("bad id: status=%d error=%q, want 422 validation_failed", w.Code, dataError(t, w))
	}
	w = doRequest(t, r, http.MethodGet, "/admin/open-apps/0/usage")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("id=0: status = %d, want 422", w.Code)
	}
}

// TestUsageStoreErrorMapsToInternalError verifies a quota Store read failure
// maps to 500 internal_error with a generic message, never echoing the
// underlying error text (v11 不降级: the raw Valkey error surfaces as 500, but
// the response stays machine-code + generic message).
func TestUsageStoreErrorMapsToInternalError(t *testing.T) {
	f := newFixture(t, true)
	f.qstore.peekErr = &sentinelStoreError{detail: "valkey connection reset secret-leak-vector"}
	api := NewUsageApi(f.quotaSvc, f.credSvc, staticActor{id: 1, set: wildcard()})
	r := newRouter(api)

	w := doRequest(t, r, http.MethodGet, "/admin/open-apps/1/usage?days=1")
	if w.Code != http.StatusInternalServerError || dataError(t, w) != "internal_error" {
		t.Fatalf("store error: status=%d error=%q, want 500 internal_error", w.Code, dataError(t, w))
	}
	if strings.Contains(w.Body.String(), "secret-leak-vector") || strings.Contains(w.Body.String(), "valkey") {
		t.Fatal("store-error response leaked the underlying error detail")
	}
}

type sentinelStoreError struct{ detail string }

func (e *sentinelStoreError) Error() string { return e.detail }
