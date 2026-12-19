package market

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	marketsvc "github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/market"
	"github.com/gin-gonic/gin"
)

// ---- fakes --------------------------------------------------------------

// fakeActor is a synthetic ActorResolver. A nil set denies everything; err
// simulates an unresolved/invalid identity (mapped to 401).
type fakeActor struct {
	id  int64
	set *permissions.Set
	err error
}

func (f fakeActor) Resolve(*gin.Context) (int64, *permissions.Set, error) {
	return f.id, f.set, f.err
}

// fakeSvc records calls and returns canned values so the adapter's HTTP
// mapping, permission gate and request parsing can be tested without the real
// service.
type fakeSvc struct {
	catalog     marketsvc.CatalogResult
	catalogErr  error
	refresh     marketsvc.RefreshResult
	refreshErr  error
	install     marketsvc.InstallResult
	installErr  error
	versions    marketsvc.VersionsResult
	versionsErr error
	rollback    marketsvc.SwitchResult
	rollbackErr error

	catalogCalls  int
	refreshCalls  int
	installCalls  int
	versionsCalls int
	rollbackCalls int

	catalogSearch string
	refreshAdmin  int64
	refreshIP     string
	installID     string
	installAdmin  int64
	installIP     string
	versionsSlug  string
	rollbackSlug  string
	rollbackVer   string
	rollbackAdmin int64
	rollbackMay   bool
}

func (f *fakeSvc) Catalog(_ context.Context, search string) (marketsvc.CatalogResult, error) {
	f.catalogCalls++
	f.catalogSearch = search
	return f.catalog, f.catalogErr
}

func (f *fakeSvc) Refresh(_ context.Context, adminID int64, ip string) (marketsvc.RefreshResult, error) {
	f.refreshCalls++
	f.refreshAdmin = adminID
	f.refreshIP = ip
	return f.refresh, f.refreshErr
}

func (f *fakeSvc) Install(_ context.Context, id string, adminID int64, ip string) (marketsvc.InstallResult, error) {
	f.installCalls++
	f.installID = id
	f.installAdmin = adminID
	f.installIP = ip
	return f.install, f.installErr
}

func (f *fakeSvc) Versions(_ context.Context, slug string) (marketsvc.VersionsResult, error) {
	f.versionsCalls++
	f.versionsSlug = slug
	return f.versions, f.versionsErr
}

func (f *fakeSvc) Rollback(_ context.Context, slug, version string, adminID int64, may bool) (marketsvc.SwitchResult, error) {
	f.rollbackCalls++
	f.rollbackSlug = slug
	f.rollbackVer = version
	f.rollbackAdmin = adminID
	f.rollbackMay = may
	return f.rollback, f.rollbackErr
}

// ---- real-service fixture ------------------------------------------------

// mockItems is a synthetic mock catalog (v11 plugin-catalog.mock.json shape).
func mockItems() []marketsvc.CatalogItem {
	return []marketsvc.CatalogItem{
		{"id": "mock-1", "slug": "myplug", "title": "My Plug", "name": "My Plug", "version": "1.0.0", "intro": "demo plug", "status": "approved", "package_url": "https://pkg.example.test/x.zip", "package_hash": "sha256:" + strings.Repeat("a", 64), "signature": "sensitive"},
	}
}

// newService builds a real marketsvc.Service over in-memory doubles with
// synthetic data only (no database, network or credential). source may be nil
// when the mode under test never fetches (mock/disabled).
func newService(cfg marketsvc.Config, source marketsvc.CatalogSource) (*marketsvc.Service, *marketsvc.MemoryVersionStore, *marketsvc.MemoryHistory) {
	store := marketsvc.NewMemoryVersionStore(nil)
	history := marketsvc.NewMemoryHistory(nil)
	svc := marketsvc.New(marketsvc.Deps{
		Config:   marketsvc.ConfigFunc(func() marketsvc.Config { return cfg }),
		Source:   source,
		Limiter:  marketsvc.NewMemoryRateLimiter(nil),
		Versions: store,
		History:  history,
		Mock:     marketsvc.MockCatalogFunc(mockItems),
		Builtin:  marketsvc.BuiltinSet{"mpt": {}},
		Install:  nil, // B04: no package materialization in this slice
		AppVer:   nil,
	})
	return svc, store, history
}

// seedSwitch seeds a market plugin row with two retained (signed) versions,
// current at v2, so rollback/versions have real data.
func seedSwitch(store *marketsvc.MemoryVersionStore) (v1, v2 string) {
	v1 = "20261001000001"
	v2 = "20261001000002"
	store.SeedVersion("myplug", v1, &marketsvc.VersionManifest{Slug: "myplug", Name: "One", Version: "1.0", Author: "a", EntryClass: "e1", PackageHash: "sha256:" + strings.Repeat("a", 64)}, &marketsvc.Provenance{SignatureVerified: true, Source: "catalog"})
	store.SeedVersion("myplug", v2, &marketsvc.VersionManifest{Slug: "myplug", Name: "Two", Version: "1.1", Author: "a", EntryClass: "e2", PackageHash: "sha256:" + strings.Repeat("b", 64)}, &marketsvc.Provenance{SignatureVerified: true, Source: "catalog"})
	store.SeedRow(marketsvc.PluginRow{Slug: "myplug", Source: "market", Status: 2, MarketVersion: v2, Version: "1.1", Name: "Two"})
	return v1, v2
}

// ---- helpers ------------------------------------------------------------

var (
	catalogReadSet  = permissions.NewSet(pluginMarketCatalogAction)
	refreshReadSet  = permissions.NewSet(pluginMarketRefreshAction)
	installSet      = permissions.NewSet(pluginMarketInstallAction)
	versionsReadSet = permissions.NewSet(pluginMarketVersionsAction)
	rollbackSet     = permissions.NewSet(pluginMarketRollbackAction)
	allPointsSet    = permissions.NewSet(
		pluginMarketCatalogAction,
		pluginMarketRefreshAction,
		pluginMarketInstallAction,
		pluginMarketVersionsAction,
		pluginMarketRollbackAction,
		pluginMarketUnsignedAction,
	)
)

func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitAdminRouter(r.Group("/admin"), api)
	return r
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

type errBody struct {
	Error string `json:"error"`
}

func doJSON(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.RemoteAddr = "203.0.113.9:1234" // TEST-NET-3, deterministic source IP
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

func decodeErr(t *testing.T, raw json.RawMessage) errBody {
	t.Helper()
	var b errBody
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatalf("decode error body %q: %v", raw, err)
	}
	return b
}

func assertErrorEnvelope(t *testing.T, w *httptest.ResponseRecorder, env envelope, wantStatus int, wantCode string) {
	t.Helper()
	if w.Code != wantStatus {
		t.Fatalf("status = %d, want %d (body %s)", w.Code, wantStatus, w.Body.String())
	}
	if env.Code != 7 {
		t.Fatalf("envelope code = %d, want 7 (body %s)", env.Code, w.Body.String())
	}
	if got := decodeErr(t, env.Data).Error; got != wantCode {
		t.Fatalf("data.error = %q, want %q (body %s)", got, wantCode, w.Body.String())
	}
}

// ---- TestD07 domain entry ------------------------------------------------

// TestD07 is the domain-07 plugin entry for the HTTP layer of the plugin
// market (trace.tsv V47440/V47506/V47575/V47639/V47674). The service-level
// failure chain, signature verification, mock no-install and rate limit are
// covered in service/cmsplugin/market; these subtests assert the HTTP mapping:
// the GVA code/data/msg envelope, the permission gate (before any service
// call), the v11 error-code → status mapping, and the acceptance properties
// observable at the HTTP layer — mock refresh/install → 422 with zero outbound,
// rollback switches to a retained version, versions returns the switch events,
// and an unreachable catalog surfaces as 502 without leaking the internal host.
func TestD07(t *testing.T) {
	t.Run("V47440", func(t *testing.T) {
		t.Run("catalog_strips_sensitive", testCatalogStripSensitive)
		t.Run("search_filter_passed", testCatalogSearchPassed)
		t.Run("permission_denied_no_side_effect", testCatalogPermissionDenied)
		t.Run("unauthorized", testCatalogUnauthorized)
		t.Run("nil_actor_default_deny", testCatalogNilActorDeny)
	})
	t.Run("V47639", func(t *testing.T) {
		t.Run("mock_no_install_zero_outbound", testRefreshMockZeroOutbound)
		t.Run("rate_limited_429", testRefreshRateLimited)
		t.Run("disabled_422", testRefreshDisabled)
		t.Run("permission_denied", testRefreshPermissionDenied)
	})
	t.Run("V47674", func(t *testing.T) {
		t.Run("mock_no_install_zero_outbound", testInstallMockZeroOutbound)
		t.Run("catalog_unavailable_502_no_host_leak", testInstallCatalogUnavailable)
		t.Run("bad_body_422", testInstallBadBody)
		t.Run("permission_denied", testInstallPermissionDenied)
		t.Run("admin_and_ip_passed", testInstallAdminIPPassed)
	})
	t.Run("V47506", func(t *testing.T) {
		t.Run("versions_return_switch_events", testVersionsReturnEvents)
		t.Run("not_found_404", testVersionsNotFound)
		t.Run("permission_denied", testVersionsPermissionDenied)
	})
	t.Run("V47575", func(t *testing.T) {
		t.Run("rollback_switches_retained_version", testRollbackSwitch)
		t.Run("bad_body_422", testRollbackBadBody)
		t.Run("version_already_current_422", testRollbackAlreadyCurrent)
		t.Run("version_not_found_404", testRollbackVersionNotFound)
		t.Run("not_installed_422", testRollbackNotInstalled)
		t.Run("unsigned_forbidden_without_permission", testRollbackUnsignedForbidden)
		t.Run("permission_denied", testRollbackPermissionDenied)
	})
	t.Run("error_mapping", testErrorMapping)
}

// ---- V47440 catalog ------------------------------------------------------

func testCatalogStripSensitive(t *testing.T) {
	source := marketsvc.NewStaticCatalogSource(nil, marketsvc.FetchNetwork)
	svc, _, _ := newService(marketsvc.Config{Enabled: true, Mock: true}, source)
	api := NewApi(svc, fakeActor{id: 7, set: catalogReadSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/admin/plugin-market", "")
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("status/code = %d/%d, want 200/0 (body %s)", w.Code, env.Code, w.Body.String())
	}
	var res marketsvc.CatalogResult
	if err := json.Unmarshal(env.Data, &res); err != nil {
		t.Fatalf("decode catalog result %q: %v", env.Data, err)
	}
	if len(res.Items) != 1 {
		t.Fatalf("catalog items = %d, want 1 (body %s)", len(res.Items), w.Body.String())
	}
	for _, forbidden := range []string{"package_url", "package_hash", "signature"} {
		if _, ok := res.Items[0][forbidden]; ok {
			t.Fatalf("catalog response leaks %q: %s", forbidden, w.Body.String())
		}
	}
	if !res.Mock || res.Items[0]["slug"] != "myplug" {
		t.Fatalf("catalog result missing expected fields: %s", w.Body.String())
	}
	if source.Calls() != 0 {
		t.Fatalf("mock catalog fetched %d times, want 0", source.Calls())
	}
}

func testCatalogSearchPassed(t *testing.T) {
	svc := &fakeSvc{}
	api := NewApi(svc, fakeActor{set: catalogReadSet})
	r := newRouter(api)

	w, _ := doJSON(t, r, http.MethodGet, "/admin/plugin-market?search=myplug", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if svc.catalogCalls != 1 || svc.catalogSearch != "myplug" {
		t.Fatalf("catalog search = %q (calls %d), want myplug (1)", svc.catalogSearch, svc.catalogCalls)
	}
}

func testCatalogPermissionDenied(t *testing.T) {
	svc := &fakeSvc{}
	api := NewApi(svc, fakeActor{id: 7, set: permissions.NewSet()}) // empty set: no points
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/admin/plugin-market", "")
	assertErrorEnvelope(t, w, env, http.StatusForbidden, marketsvc.CodeForbidden)
	if svc.catalogCalls != 0 {
		t.Fatalf("service called %d times after denial, want 0", svc.catalogCalls)
	}
}

func testCatalogUnauthorized(t *testing.T) {
	svc := &fakeSvc{}
	api := NewApi(svc, fakeActor{err: errors.New("bad token")})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/admin/plugin-market", "")
	assertErrorEnvelope(t, w, env, http.StatusUnauthorized, "unauthorized")
}

func testCatalogNilActorDeny(t *testing.T) {
	svc := &fakeSvc{}
	api := NewApi(svc, nil)
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/admin/plugin-market", "")
	assertErrorEnvelope(t, w, env, http.StatusForbidden, marketsvc.CodeForbidden)
}

// ---- V47639 refresh ------------------------------------------------------

func testRefreshMockZeroOutbound(t *testing.T) {
	source := marketsvc.NewStaticCatalogSource(nil, marketsvc.FetchNetwork)
	svc, _, _ := newService(marketsvc.Config{Enabled: true, Mock: true}, source)
	api := NewApi(svc, fakeActor{id: 7, set: refreshReadSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/plugin-market/refresh", "")
	assertErrorEnvelope(t, w, env, http.StatusUnprocessableEntity, marketsvc.CodeMarketMockNoInstall)
	if source.Calls() != 0 {
		t.Fatalf("mock refresh fetched %d times, want 0 (zero outbound)", source.Calls())
	}
}

func testRefreshRateLimited(t *testing.T) {
	source := marketsvc.NewStaticCatalogSource(nil, marketsvc.FetchNetwork)
	svc, _, _ := newService(marketsvc.Config{Enabled: true, Mock: false, RateLimit: 1, CatalogURL: "https://catalog.example.test"}, source)
	api := NewApi(svc, fakeActor{id: 7, set: refreshReadSet})
	r := newRouter(api)

	// First request consumes the only token for admin 7 + this IP; the fetch
	// failure is reported in the body (count 0), not as an HTTP error.
	w, env := doJSON(t, r, http.MethodPost, "/admin/plugin-market/refresh", "")
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("first refresh status/code = %d/%d, want 200/0 (body %s)", w.Code, env.Code, w.Body.String())
	}
	// Second request from the same admin+IP is rate limited.
	w, env = doJSON(t, r, http.MethodPost, "/admin/plugin-market/refresh", "")
	assertErrorEnvelope(t, w, env, http.StatusTooManyRequests, marketsvc.CodeMarketRateLimited)
}

func testRefreshDisabled(t *testing.T) {
	svc, _, _ := newService(marketsvc.Config{Enabled: false}, nil)
	api := NewApi(svc, fakeActor{id: 7, set: refreshReadSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/plugin-market/refresh", "")
	assertErrorEnvelope(t, w, env, http.StatusUnprocessableEntity, marketsvc.CodeMarketDisabled)
}

func testRefreshPermissionDenied(t *testing.T) {
	svc := &fakeSvc{}
	api := NewApi(svc, fakeActor{id: 7, set: catalogReadSet}) // read, not refresh point
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/plugin-market/refresh", "")
	assertErrorEnvelope(t, w, env, http.StatusForbidden, marketsvc.CodeForbidden)
	if svc.refreshCalls != 0 {
		t.Fatalf("service called %d times after denial, want 0", svc.refreshCalls)
	}
}

// ---- V47674 install ------------------------------------------------------

func testInstallMockZeroOutbound(t *testing.T) {
	source := marketsvc.NewStaticCatalogSource(nil, marketsvc.FetchNetwork)
	svc, _, _ := newService(marketsvc.Config{Enabled: true, Mock: true}, source)
	api := NewApi(svc, fakeActor{id: 7, set: installSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/plugin-market/install", `{"id":"mock-1"}`)
	assertErrorEnvelope(t, w, env, http.StatusUnprocessableEntity, marketsvc.CodeMarketMockNoInstall)
	if source.Calls() != 0 {
		t.Fatalf("mock install fetched %d times, want 0 (zero outbound)", source.Calls())
	}
}

func testInstallCatalogUnavailable(t *testing.T) {
	source := marketsvc.NewStaticCatalogSource(nil, marketsvc.FetchNetwork)
	svc, _, _ := newService(marketsvc.Config{Enabled: true, Mock: false, RateLimit: 10, CatalogURL: "https://catalog.internal.example.test"}, source)
	api := NewApi(svc, fakeActor{id: 7, set: installSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/plugin-market/install", `{"id":"cat-1"}`)
	assertErrorEnvelope(t, w, env, http.StatusBadGateway, marketsvc.CodeMarketCatalogUnavailable)
	if strings.Contains(w.Body.String(), "catalog.internal.example.test") {
		t.Fatalf("502 response leaks internal host: %s", w.Body.String())
	}
}

func testInstallBadBody(t *testing.T) {
	svc := &fakeSvc{}
	api := NewApi(svc, fakeActor{id: 7, set: installSet})
	r := newRouter(api)

	cases := []string{
		`{}`,                   // id absent
		`{"id":null}`,          // id null
		`{"id":123}`,           // id non-string
		`{"id":""}`,            // id empty
		`{"id":"x","extra":1}`, // unknown key
		`{"ID":"x"}`,           // wrong key case
		`[]`,                   // not an object
		`not-json`,             // malformed
	}
	for _, body := range cases {
		w, env := doJSON(t, r, http.MethodPost, "/admin/plugin-market/install", body)
		assertErrorEnvelope(t, w, env, http.StatusUnprocessableEntity, marketsvc.CodeValidation)
	}
	if svc.installCalls != 0 {
		t.Fatalf("service called %d times on bad bodies, want 0", svc.installCalls)
	}
}

func testInstallPermissionDenied(t *testing.T) {
	svc := &fakeSvc{}
	api := NewApi(svc, fakeActor{id: 7, set: refreshReadSet}) // read point only
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/plugin-market/install", `{"id":"cat-1"}`)
	assertErrorEnvelope(t, w, env, http.StatusForbidden, marketsvc.CodeForbidden)
	if svc.installCalls != 0 {
		t.Fatalf("service called %d times after denial, want 0", svc.installCalls)
	}
}

func testInstallAdminIPPassed(t *testing.T) {
	svc := &fakeSvc{install: marketsvc.InstallResult{Slug: "myplug", Version: "20261001000001", PackageHash: "sha256:" + strings.Repeat("a", 64), CatalogItemID: "cat-1", SignatureVerified: true}}
	api := NewApi(svc, fakeActor{id: 42, set: installSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/plugin-market/install", `{"id":"cat-1"}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("status/code = %d/%d, want 200/0 (body %s)", w.Code, env.Code, w.Body.String())
	}
	if svc.installID != "cat-1" {
		t.Fatalf("install id = %q, want cat-1", svc.installID)
	}
	if svc.installAdmin != 42 {
		t.Fatalf("install admin = %d, want 42", svc.installAdmin)
	}
	if svc.installIP != "203.0.113.9" {
		t.Fatalf("install ip = %q, want 203.0.113.9 (connection-level RemoteIP)", svc.installIP)
	}
}

// ---- V47506 versions -----------------------------------------------------

func testVersionsReturnEvents(t *testing.T) {
	svc, store, _ := newService(marketsvc.Config{Enabled: true, Mock: true}, nil)
	seedSwitch(store)
	api := NewApi(svc, fakeActor{id: 7, set: allPointsSet})
	r := newRouter(api)

	// Rollback v2 → v1 first, then read versions to see the retained history.
	w, env := doJSON(t, r, http.MethodPost, "/admin/plugin-market/myplug/rollback", `{"version":"20261001000001"}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("rollback status/code = %d/%d, want 200/0 (body %s)", w.Code, env.Code, w.Body.String())
	}
	body := string(env.Data)
	if !strings.Contains(body, `"to_version":"20261001000001"`) || !strings.Contains(body, `"direction":"rollback"`) {
		t.Fatalf("rollback result missing switch fields: %s", body)
	}

	w, env = doJSON(t, r, http.MethodGet, "/admin/plugin-market/myplug/versions", "")
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("versions status/code = %d/%d, want 200/0 (body %s)", w.Code, env.Code, w.Body.String())
	}
	body = string(env.Data)
	if !strings.Contains(body, `"current_version":"20261001000001"`) {
		t.Fatalf("versions current_version not switched: %s", body)
	}
	if !strings.Contains(body, `"version":"20261001000002"`) {
		t.Fatalf("versions missing retained v2: %s", body)
	}
	if !strings.Contains(body, `"action":"rollback"`) {
		t.Fatalf("versions missing switch event: %s", body)
	}
}

func testVersionsNotFound(t *testing.T) {
	svc, _, _ := newService(marketsvc.Config{Enabled: true, Mock: true}, nil)
	api := NewApi(svc, fakeActor{id: 7, set: versionsReadSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/admin/plugin-market/unknown/versions", "")
	assertErrorEnvelope(t, w, env, http.StatusNotFound, marketsvc.CodeNotFound)
}

func testVersionsPermissionDenied(t *testing.T) {
	svc := &fakeSvc{}
	api := NewApi(svc, fakeActor{id: 7, set: installSet}) // install, not read
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/admin/plugin-market/myplug/versions", "")
	assertErrorEnvelope(t, w, env, http.StatusForbidden, marketsvc.CodeForbidden)
	if svc.versionsCalls != 0 {
		t.Fatalf("service called %d times after denial, want 0", svc.versionsCalls)
	}
}

// ---- V47575 rollback -----------------------------------------------------

func testRollbackSwitch(t *testing.T) {
	svc, store, _ := newService(marketsvc.Config{Enabled: true, Mock: true}, nil)
	seedSwitch(store)
	api := NewApi(svc, fakeActor{id: 7, set: rollbackSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/plugin-market/myplug/rollback", `{"version":"20261001000001"}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("status/code = %d/%d, want 200/0 (body %s)", w.Code, env.Code, w.Body.String())
	}
	body := string(env.Data)
	for _, want := range []string{`"slug":"myplug"`, `"from_version":"20261001000002"`, `"to_version":"20261001000001"`, `"direction":"rollback"`, `"status":1`} {
		if !strings.Contains(body, want) {
			t.Fatalf("rollback result missing %q: %s", want, body)
		}
	}
	row, err := store.Row(context.Background(), "myplug")
	if err != nil || row == nil {
		t.Fatalf("row read = %v, %v", row, err)
	}
	if row.MarketVersion != "20261001000001" {
		t.Fatalf("market_version = %q, want 20261001000001", row.MarketVersion)
	}
	if row.Status != 1 {
		t.Fatalf("status = %d, want 1 (enabled→installed)", row.Status)
	}
}

func testRollbackBadBody(t *testing.T) {
	svc := &fakeSvc{}
	api := NewApi(svc, fakeActor{id: 7, set: rollbackSet})
	r := newRouter(api)

	cases := []string{
		`{}`,                    // version absent
		`{"version":null}`,      // version null
		`{"version":123}`,       // version non-string
		`{"version":"x","y":1}`, // unknown key
	}
	for _, body := range cases {
		w, env := doJSON(t, r, http.MethodPost, "/admin/plugin-market/myplug/rollback", body)
		assertErrorEnvelope(t, w, env, http.StatusUnprocessableEntity, marketsvc.CodeValidation)
	}
	if svc.rollbackCalls != 0 {
		t.Fatalf("service called %d times on bad bodies, want 0", svc.rollbackCalls)
	}
}

func testRollbackAlreadyCurrent(t *testing.T) {
	svc, store, _ := newService(marketsvc.Config{Enabled: true, Mock: true}, nil)
	seedSwitch(store)
	api := NewApi(svc, fakeActor{id: 7, set: rollbackSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/plugin-market/myplug/rollback", `{"version":"20261001000002"}`)
	assertErrorEnvelope(t, w, env, http.StatusUnprocessableEntity, marketsvc.CodePluginVersionAlreadyCur)
}

func testRollbackVersionNotFound(t *testing.T) {
	svc, store, _ := newService(marketsvc.Config{Enabled: true, Mock: true}, nil)
	seedSwitch(store)
	api := NewApi(svc, fakeActor{id: 7, set: rollbackSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/plugin-market/myplug/rollback", `{"version":"20261001000099"}`)
	assertErrorEnvelope(t, w, env, http.StatusNotFound, marketsvc.CodePluginVersionNotFound)
}

func testRollbackNotInstalled(t *testing.T) {
	svc, _, _ := newService(marketsvc.Config{Enabled: true, Mock: true}, nil)
	api := NewApi(svc, fakeActor{id: 7, set: rollbackSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/plugin-market/ghost/rollback", `{"version":"20261001000001"}`)
	assertErrorEnvelope(t, w, env, http.StatusUnprocessableEntity, marketsvc.CodePluginNotInstalled)
}

func testRollbackUnsignedForbidden(t *testing.T) {
	svc, store, _ := newService(marketsvc.Config{Enabled: true, Mock: true}, nil)
	v1 := "20261001000001"
	v2 := "20261001000002"
	// v1 is an unsigned retained version (source=upload); v2 is the signed current.
	store.SeedVersion("myplug", v1, &marketsvc.VersionManifest{Slug: "myplug", Name: "One", Version: "1.0", Author: "a", EntryClass: "e1", PackageHash: "sha256:" + strings.Repeat("a", 64)}, &marketsvc.Provenance{SignatureVerified: false, Source: "upload"})
	store.SeedVersion("myplug", v2, &marketsvc.VersionManifest{Slug: "myplug", Name: "Two", Version: "1.1", Author: "a", EntryClass: "e2", PackageHash: "sha256:" + strings.Repeat("b", 64)}, &marketsvc.Provenance{SignatureVerified: true, Source: "catalog"})
	store.SeedRow(marketsvc.PluginRow{Slug: "myplug", Source: "market", Status: 1, MarketVersion: v2, Version: "1.1", Name: "Two"})

	// Without the unsigned-upload permission (rollbackSet holds only
	// plugin_market.install), switching to an unsigned version is 403 forbidden.
	api := NewApi(svc, fakeActor{id: 7, set: rollbackSet})
	r := newRouter(api)
	w, env := doJSON(t, r, http.MethodPost, "/admin/plugin-market/myplug/rollback", `{"version":"`+v1+`"}`)
	assertErrorEnvelope(t, w, env, http.StatusForbidden, marketsvc.CodeForbidden)

	// With the unsigned-upload permission (allPointsSet), the same rollback is
	// allowed and switches the pointer.
	api2 := NewApi(svc, fakeActor{id: 7, set: allPointsSet})
	r2 := newRouter(api2)
	w, env = doJSON(t, r2, http.MethodPost, "/admin/plugin-market/myplug/rollback", `{"version":"`+v1+`"}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("unsigned rollback with permission status/code = %d/%d, want 200/0 (body %s)", w.Code, env.Code, w.Body.String())
	}
}

func testRollbackPermissionDenied(t *testing.T) {
	svc := &fakeSvc{}
	api := NewApi(svc, fakeActor{id: 7, set: versionsReadSet}) // read, not install
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/plugin-market/myplug/rollback", `{"version":"20261001000001"}`)
	assertErrorEnvelope(t, w, env, http.StatusForbidden, marketsvc.CodeForbidden)
	if svc.rollbackCalls != 0 {
		t.Fatalf("service called %d times after denial, want 0", svc.rollbackCalls)
	}
}

// ---- error → status mapping ----------------------------------------------

// testErrorMapping locks in the v11 machine-code → HTTP-status mapping the
// adapter shares with the service (marketsvc.Code + marketsvc.HTTPStatus), plus
// the generic 500 fallback for non-market errors. It calls writeServiceError
// directly (same package) so every code is exercised independently of the
// endpoint that produces it.
func testErrorMapping(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"mock_no_install", marketsvc.ErrMarketMockNoInstall, 422, marketsvc.CodeMarketMockNoInstall},
		{"rate_limited", marketsvc.ErrMarketRateLimited, 429, marketsvc.CodeMarketRateLimited},
		{"catalog_unavailable", marketsvc.ErrMarketCatalogUnavailable, 502, marketsvc.CodeMarketCatalogUnavailable},
		{"version_not_found", marketsvc.ErrPluginVersionNotFound, 404, marketsvc.CodePluginVersionNotFound},
		{"version_already_current", marketsvc.ErrPluginVersionAlreadyCur, 422, marketsvc.CodePluginVersionAlreadyCur},
		{"disabled", marketsvc.ErrMarketDisabled, 422, marketsvc.CodeMarketDisabled},
		{"item_not_found", marketsvc.ErrMarketItemNotFound, 404, marketsvc.CodeMarketItemNotFound},
		{"package_invalid", marketsvc.ErrMarketPackageInvalid, 422, marketsvc.CodeMarketPackageInvalid},
		{"incompatible", marketsvc.ErrMarketIncompatible, 422, marketsvc.CodeMarketIncompatible},
		{"slug_conflict", marketsvc.ErrPluginSlugConflict, 409, marketsvc.CodePluginSlugConflict},
		{"install_busy", marketsvc.ErrPluginInstallBusy, 409, marketsvc.CodePluginInstallBusy},
		{"not_installed", marketsvc.ErrPluginNotInstalled, 422, marketsvc.CodePluginNotInstalled},
		{"package_unavailable", marketsvc.ErrPluginPackageUnavailable, 422, marketsvc.CodePluginPackageUnavailable},
		{"forbidden", marketsvc.ErrForbidden, 403, marketsvc.CodeForbidden},
		{"validation", marketsvc.ErrValidation, 422, marketsvc.CodeValidation},
		{"not_found", marketsvc.ErrNotFound, 404, marketsvc.CodeNotFound},
		{"storage_failure_500", errors.New("storage unavailable"), 500, "internal_error"},
	}
	api := NewApi(&fakeSvc{}, nil)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			api.writeServiceError(c, tc.err)
			var env envelope
			if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
				t.Fatalf("decode response %q: %v", w.Body.String(), err)
			}
			assertErrorEnvelope(t, w, env, tc.status, tc.code)
		})
	}
}
