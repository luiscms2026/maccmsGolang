package templatemarket

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tmsvc "github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatemarket"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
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

// fakeTemplater records calls and returns canned values so the adapter's HTTP
// mapping and permission gate can be tested without the real service.
type fakeTemplater struct {
	catalog     *tmsvc.CatalogResult
	catalogErr  error
	refresh     *tmsvc.RefreshResult
	refreshErr  error
	install     *tmsvc.InstallResult
	installErr  error
	activate    *tmsvc.ActivateResult
	activateErr error

	catalogCalls  int
	refreshCalls  int
	installCalls  int
	activateCalls int

	installID    string
	installAdmin uint
}

func (f *fakeTemplater) Catalog(context.Context) (*tmsvc.CatalogResult, error) {
	f.catalogCalls++
	return f.catalog, f.catalogErr
}

func (f *fakeTemplater) RefreshCatalog(context.Context) (*tmsvc.RefreshResult, error) {
	f.refreshCalls++
	return f.refresh, f.refreshErr
}

func (f *fakeTemplater) Install(_ context.Context, id string, adminID uint) (*tmsvc.InstallResult, error) {
	f.installCalls++
	f.installID = id
	f.installAdmin = adminID
	return f.install, f.installErr
}

func (f *fakeTemplater) Activate(context.Context, string, *string) (*tmsvc.ActivateResult, error) {
	f.activateCalls++
	return f.activate, f.activateErr
}

// memConfig implements tmsvc.ConfigStore over canned values.
type memConfig struct {
	market    tmsvc.MarketConfig
	template  tmsvc.TemplateConfig
	marketErr error
}

func (c memConfig) Market(context.Context) (tmsvc.MarketConfig, error) { return c.market, c.marketErr }
func (c memConfig) Template(context.Context) (tmsvc.TemplateConfig, error) {
	return c.template, nil
}

// fakeFetcher implements tmsvc.CatalogFetcher.
type fakeFetcher struct {
	result tmsvc.FetchResult
	calls  int
}

func (f *fakeFetcher) Fetch(context.Context, tmsvc.MarketConfig, bool) tmsvc.FetchResult {
	f.calls++
	return f.result
}

// fakeDownloader implements tmsvc.Downloader.
type fakeDownloader struct {
	body []byte
	err  error
}

func (d *fakeDownloader) Get(context.Context, string, int) ([]byte, error) { return d.body, d.err }

type recAudit struct{ entries []tmsvc.AuditEntry }

func (a *recAudit) Record(_ context.Context, e tmsvc.AuditEntry) { a.entries = append(a.entries, e) }

type recActivate struct {
	dirs []string
	err  error
}

func (a *recActivate) SetActiveTemplate(_ context.Context, dir string) error {
	a.dirs = append(a.dirs, dir)
	return a.err
}

type recInvalidator struct {
	packs    []string
	defaults int
}

func (i *recInvalidator) InvalidateForPack(_ context.Context, dir string) error {
	i.packs = append(i.packs, dir)
	return nil
}
func (i *recInvalidator) InvalidateDefaultSite(context.Context) error { i.defaults++; return nil }

// newSvc builds a real templatemarket.Service wired with recorder doubles so the
// adapter's HTTP mapping can be exercised end-to-end against the service's real
// failure chain.
func newSvc(store storage.ObjectStore, cfg tmsvc.MarketConfig, fetcher *fakeFetcher, download *fakeDownloader) (*tmsvc.Service, *recAudit, *recActivate, *recInvalidator) {
	audit := &recAudit{}
	activate := &recActivate{}
	invalidator := &recInvalidator{}
	svc := tmsvc.New(store, memConfig{market: cfg}, fetcher,
		tmsvc.WithDownloader(download),
		tmsvc.WithAudit(audit),
		tmsvc.WithActivateStore(activate),
		tmsvc.WithCacheInvalidator(invalidator),
	)
	return svc, audit, activate, invalidator
}

// ---- helpers ------------------------------------------------------------

var (
	catalogReadSet = permissions.NewSet(templateMarketCatalogAction)
	refreshReadSet = permissions.NewSet(templateMarketRefreshAction)
	installSet     = permissions.NewSet(templateMarketInstallAction)
	activateSet    = permissions.NewSet(templateMarketActivateAction)
)

func newRouter(api *TemplateMarketApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitTemplateMarketRouter(r.Group("/admin"), api)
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

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// buildZip builds an in-memory zip archive from relpath -> content.
func buildZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %q: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %q: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

// safeZip returns a package that passes the file whitelist and the whole-package
// gate (a twig under html/ using the whitelisted theme() function).
func safeZip(t *testing.T) []byte {
	return buildZip(t, map[string]string{
		"html/index/index.twig": `<h1>{{ theme "logo" }}</h1>`,
		"asset/app.css":         "body{color:red}",
	})
}

// newItem builds a catalog item whose Fields map is populated the same way
// verifyCatalog populates it (via a JSON round-trip through RawCatalogItem's
// UnmarshalJSON), so mergeInstalled exercises the real "preserve every
// non-sensitive field" path.
func newItem(t *testing.T, dir string, zip []byte) tmsvc.RawCatalogItem {
	t.Helper()
	item := tmsvc.RawCatalogItem{
		ID:          "item-1",
		Name:        "My Theme",
		Dir:         dir,
		Version:     "1.0.0",
		PackageURL:  "https://market.example/pkg.zip",
		PackageHash: "sha256:" + sha256Hex(zip),
	}
	b, err := json.Marshal(item)
	if err != nil {
		t.Fatalf("marshal item: %v", err)
	}
	var out tmsvc.RawCatalogItem
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal item: %v", err)
	}
	return out
}

// seedInstall installs one package through the real storage write path and
// returns its generated version (used by the activate tests so the package is
// installed with a valid manifest + files).
func seedInstall(t *testing.T, store *storage.MemoryObjectStore, dir string, zip []byte) string {
	t.Helper()
	version, err := storage.New(store).InstallMarketVersion(context.Background(), dir,
		map[string]string{
			"html/index/index.twig": `<h1>{{ theme "logo" }}</h1>`,
			"asset/app.css":         "body{color:red}",
		},
		map[string]any{"name": dir})
	if err != nil {
		t.Fatalf("seed install %s: %v", dir, err)
	}
	return version
}

func enabledConfig() tmsvc.MarketConfig {
	return tmsvc.MarketConfig{Enabled: true, CatalogURL: "https://market.example/catalog.json", CacheTTL: 60}
}

func assertNoResidual(t *testing.T, store *storage.MemoryObjectStore, dir string) {
	t.Helper()
	prefix := storage.DirPrefix(dir) + "/"
	for _, key := range store.Keys() {
		if strings.HasPrefix(key, prefix) {
			t.Fatalf("residual object after failed install: %s", key)
		}
	}
}

// ---- TestD06 domain entry ------------------------------------------------

// TestD06 is the domain-06 builder entry for the HTTP layer of the template
// market (trace.tsv V39773/V39815/V39856/V39925). The service-level failure
// chain, signature verification and no-half-installed-version guarantee are
// covered in service/builder/templatemarket; these subtests assert the HTTP
// mapping only: the GVA code/data/msg envelope, the permission gate (before any
// service access), the v11 error-code → status mapping, and the two acceptance
// properties observable at the HTTP layer — install writes no current.json and
// never touches template.active, and a failed install leaves no half-installed
// version.
func TestD06(t *testing.T) {
	t.Run("V39773", func(t *testing.T) {
		t.Run("catalog_merges_and_strips_sensitive", testCatalogMergeStrip)
		t.Run("disabled_returns_local_without_fetch", testCatalogDisabled)
		t.Run("permission_denied", testCatalogPermissionDenied)
		t.Run("unauthorized", testCatalogUnauthorized)
		t.Run("nil_actor_default_deny", testCatalogNilActorDeny)
	})
	t.Run("V39815", func(t *testing.T) {
		t.Run("disabled", testRefreshDisabled)
		t.Run("catalog_unavailable", testRefreshUnavailable)
		t.Run("success_count", testRefreshSuccess)
		t.Run("permission_denied", testRefreshPermissionDenied)
	})
	t.Run("V39856", func(t *testing.T) {
		t.Run("permission_denied", testInstallPermissionDenied)
		t.Run("bad_body", testInstallBadBody)
		t.Run("disabled", testInstallDisabled)
		t.Run("catalog_unavailable", testInstallCatalogUnavailable)
		t.Run("item_not_found", testInstallItemNotFound)
		t.Run("dir_conflict", testInstallDirConflict)
		t.Run("download_fail_no_residual", testInstallDownloadFail)
		t.Run("success_no_current_no_active", testInstallSuccess)
	})
	t.Run("V39925", func(t *testing.T) {
		t.Run("permission_denied", testActivatePermissionDenied)
		t.Run("bad_body", testActivateBadBody)
		t.Run("not_installed", testActivateNotInstalled)
		t.Run("builtin", testActivateBuiltin)
		t.Run("version_not_found", testActivateVersionNotFound)
		t.Run("success_pointer_and_active", testActivateSuccess)
	})
	t.Run("service_error_mapping", testServiceErrorMapping)
}

// ---- V39773 catalog ------------------------------------------------------

func testCatalogMergeStrip(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	// Build the item from a raw map carrying an extra (non-typed) field so the
	// round-trip through UnmarshalJSON populates Fields exactly as verifyCatalog
	// does, including the intro field and a per-item signature.
	raw := map[string]any{
		"id":           "item-1",
		"name":         "My Theme",
		"dir":          "mytheme",
		"version":      "1.2.0",
		"intro":        "intro text",
		"package_url":  "https://pkg.example/a.zip",
		"package_hash": "sha256:" + strings.Repeat("a", 64),
		"signature":    "base64-per-item-signature",
		"tags":         "影视, 简约",
	}
	b, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal item: %v", err)
	}
	var out tmsvc.RawCatalogItem
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal item: %v", err)
	}
	fetcher := &fakeFetcher{result: tmsvc.FetchResult{Items: []tmsvc.RawCatalogItem{out}}}
	svc, _, _, _ := newSvc(store, enabledConfig(), fetcher, &fakeDownloader{})
	api := NewTemplateMarketApi(svc, fakeActor{set: catalogReadSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/admin/template-market", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0 (body %s)", env.Code, w.Body.String())
	}
	body := string(env.Data)
	for _, forbidden := range []string{"package_url", "package_hash", "signature"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("catalog response leaks %q: %s", forbidden, body)
		}
	}
	for _, want := range []string{`"dir":"mytheme"`, `"installed":false`, `"local_version":null`, `"tags":["影视","简约"]`} {
		if !strings.Contains(body, want) {
			t.Fatalf("catalog response missing %q: %s", want, body)
		}
	}
	if !strings.Contains(body, "intro text") {
		t.Fatalf("catalog response dropped the intro field: %s", body)
	}
}

func testCatalogDisabled(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	fetcher := &fakeFetcher{result: tmsvc.FetchResult{Items: []tmsvc.RawCatalogItem{newItem(t, "mytheme", nil)}}}
	svc, _, _, _ := newSvc(store, tmsvc.MarketConfig{Enabled: false}, fetcher, &fakeDownloader{})
	api := NewTemplateMarketApi(svc, fakeActor{set: catalogReadSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/admin/template-market", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var res struct {
		Enabled bool  `json:"enabled"`
		Items   []any `json:"items"`
		Local   []any `json:"local"`
	}
	if err := json.Unmarshal(env.Data, &res); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if res.Enabled {
		t.Fatal("enabled = true, want false")
	}
	if len(res.Items) != 0 {
		t.Fatalf("items = %v, want empty", res.Items)
	}
	if len(res.Local) < 3 {
		t.Fatalf("local = %v, want at least the 3 builtin themes", res.Local)
	}
	if fetcher.calls != 0 {
		t.Fatalf("fetcher called %d times, want 0 (no outbound when disabled)", fetcher.calls)
	}
}

func testCatalogPermissionDenied(t *testing.T) {
	svc := &fakeTemplater{catalog: &tmsvc.CatalogResult{Enabled: true, Items: []tmsvc.CatalogItem{}, Local: []tmsvc.LocalTemplate{}}}
	api := NewTemplateMarketApi(svc, fakeActor{set: permissions.NewSet()})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/admin/template-market", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if b := decodeErr(t, env.Data); b.Error != "forbidden" {
		t.Fatalf("data.error = %q, want forbidden", b.Error)
	}
	if svc.catalogCalls != 0 {
		t.Fatalf("service.Catalog called %d times, want 0 (permission gates before service)", svc.catalogCalls)
	}
}

func testCatalogUnauthorized(t *testing.T) {
	svc := &fakeTemplater{catalog: &tmsvc.CatalogResult{}}
	api := NewTemplateMarketApi(svc, fakeActor{err: errors.New("invalid token")})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/admin/template-market", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if b := decodeErr(t, env.Data); b.Error != "unauthorized" {
		t.Fatalf("data.error = %q, want unauthorized", b.Error)
	}
	if svc.catalogCalls != 0 {
		t.Fatalf("service.Catalog called %d times, want 0", svc.catalogCalls)
	}
}

func testCatalogNilActorDeny(t *testing.T) {
	svc := &fakeTemplater{catalog: &tmsvc.CatalogResult{}}
	api := NewTemplateMarketApi(svc, nil)
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/admin/template-market", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if b := decodeErr(t, env.Data); b.Error != "forbidden" {
		t.Fatalf("data.error = %q, want forbidden", b.Error)
	}
	if svc.catalogCalls != 0 {
		t.Fatalf("service.Catalog called %d times, want 0", svc.catalogCalls)
	}
}

// ---- V39815 refresh ------------------------------------------------------

func testRefreshDisabled(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	svc, _, _, _ := newSvc(store, tmsvc.MarketConfig{Enabled: false}, &fakeFetcher{}, &fakeDownloader{})
	api := NewTemplateMarketApi(svc, fakeActor{set: refreshReadSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/template-market/refresh", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if b := decodeErr(t, env.Data); b.Error != "template_market_disabled" {
		t.Fatalf("data.error = %q, want template_market_disabled", b.Error)
	}
}

func testRefreshUnavailable(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	svc, _, _, _ := newSvc(store, enabledConfig(), &fakeFetcher{result: tmsvc.FetchResult{}}, &fakeDownloader{})
	api := NewTemplateMarketApi(svc, fakeActor{set: refreshReadSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/template-market/refresh", "")
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (body %s)", w.Code, w.Body.String())
	}
	if b := decodeErr(t, env.Data); b.Error != "template_catalog_unavailable" {
		t.Fatalf("data.error = %q, want template_catalog_unavailable", b.Error)
	}
}

func testRefreshSuccess(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	items := []tmsvc.RawCatalogItem{newItem(t, "a-theme", nil), newItem(t, "b-theme", nil)}
	svc, _, _, _ := newSvc(store, enabledConfig(), &fakeFetcher{result: tmsvc.FetchResult{Items: items}}, &fakeDownloader{})
	api := NewTemplateMarketApi(svc, fakeActor{set: refreshReadSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/template-market/refresh", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var res struct {
		Count int     `json:"count"`
		Error *string `json:"error"`
	}
	if err := json.Unmarshal(env.Data, &res); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if res.Count != 2 {
		t.Fatalf("count = %d, want 2", res.Count)
	}
	if res.Error != nil {
		t.Fatalf("error = %v, want nil", *res.Error)
	}
}

func testRefreshPermissionDenied(t *testing.T) {
	svc := &fakeTemplater{refresh: &tmsvc.RefreshResult{Count: 1}}
	api := NewTemplateMarketApi(svc, fakeActor{set: permissions.NewSet()})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/template-market/refresh", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if b := decodeErr(t, env.Data); b.Error != "forbidden" {
		t.Fatalf("data.error = %q, want forbidden", b.Error)
	}
	if svc.refreshCalls != 0 {
		t.Fatalf("service.RefreshCatalog called %d times, want 0", svc.refreshCalls)
	}
}

// ---- V39856 install ------------------------------------------------------

func testInstallPermissionDenied(t *testing.T) {
	svc := &fakeTemplater{install: &tmsvc.InstallResult{Dir: "mytheme"}}
	api := NewTemplateMarketApi(svc, fakeActor{set: permissions.NewSet()})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/template-market/install", `{"id":"item-1"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if b := decodeErr(t, env.Data); b.Error != "forbidden" {
		t.Fatalf("data.error = %q, want forbidden", b.Error)
	}
	if svc.installCalls != 0 {
		t.Fatalf("service.Install called %d times, want 0 (permission gates before service)", svc.installCalls)
	}
}

func testInstallBadBody(t *testing.T) {
	svc := &fakeTemplater{install: &tmsvc.InstallResult{}}
	api := NewTemplateMarketApi(svc, fakeActor{set: installSet})
	r := newRouter(api)

	for _, body := range []string{
		``,            // empty body
		`{}`,          // missing id
		`{"id":null}`, // explicit null
		`{"id":""}`,   // empty string
		`{"id":123}`,  // non-string
		`not-json`,    // malformed
	} {
		w, env := doJSON(t, r, http.MethodPost, "/admin/template-market/install", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q: status = %d, want 422 (body %s)", body, w.Code, w.Body.String())
		}
		if b := decodeErr(t, env.Data); b.Error != "validation_failed" {
			t.Fatalf("body %q: data.error = %q, want validation_failed", body, b.Error)
		}
	}
	if svc.installCalls != 0 {
		t.Fatalf("service.Install called %d times, want 0 (body gate before service)", svc.installCalls)
	}
}

func testInstallDisabled(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	svc, _, _, _ := newSvc(store, tmsvc.MarketConfig{Enabled: false}, &fakeFetcher{}, &fakeDownloader{})
	api := NewTemplateMarketApi(svc, fakeActor{id: 7, set: installSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/template-market/install", `{"id":"item-1"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if b := decodeErr(t, env.Data); b.Error != "template_market_disabled" {
		t.Fatalf("data.error = %q, want template_market_disabled", b.Error)
	}
}

func testInstallCatalogUnavailable(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	svc, _, _, _ := newSvc(store, enabledConfig(), &fakeFetcher{result: tmsvc.FetchResult{}}, &fakeDownloader{})
	api := NewTemplateMarketApi(svc, fakeActor{set: installSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/template-market/install", `{"id":"item-1"}`)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (body %s)", w.Code, w.Body.String())
	}
	if b := decodeErr(t, env.Data); b.Error != "template_catalog_unavailable" {
		t.Fatalf("data.error = %q, want template_catalog_unavailable", b.Error)
	}
}

func testInstallItemNotFound(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	zip := safeZip(t)
	fetcher := &fakeFetcher{result: tmsvc.FetchResult{Items: []tmsvc.RawCatalogItem{newItem(t, "mytheme", zip)}}}
	svc, _, _, _ := newSvc(store, enabledConfig(), fetcher, &fakeDownloader{})
	api := NewTemplateMarketApi(svc, fakeActor{set: installSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/template-market/install", `{"id":"no-such-item"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if b := decodeErr(t, env.Data); b.Error != "template_market_item_not_found" {
		t.Fatalf("data.error = %q, want template_market_item_not_found", b.Error)
	}
}

func testInstallDirConflict(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	zip := safeZip(t)
	fetcher := &fakeFetcher{result: tmsvc.FetchResult{Items: []tmsvc.RawCatalogItem{newItem(t, "default", zip)}}}
	svc, audit, _, _ := newSvc(store, enabledConfig(), fetcher, &fakeDownloader{})
	api := NewTemplateMarketApi(svc, fakeActor{set: installSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/template-market/install", `{"id":"item-1"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (body %s)", w.Code, w.Body.String())
	}
	if b := decodeErr(t, env.Data); b.Error != "template_dir_conflict" {
		t.Fatalf("data.error = %q, want template_dir_conflict", b.Error)
	}
	if len(audit.entries) != 1 || audit.entries[0].Result != "template_dir_conflict" {
		t.Fatalf("audit = %+v, want exactly one template_dir_conflict entry", audit.entries)
	}
}

func testInstallDownloadFail(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	zip := safeZip(t)
	fetcher := &fakeFetcher{result: tmsvc.FetchResult{Items: []tmsvc.RawCatalogItem{newItem(t, "mytheme", zip)}}}
	secret := "synthetic download failure: dial tcp 10.0.0.1:443"
	svc, audit, activate, _ := newSvc(store, enabledConfig(), fetcher, &fakeDownloader{err: errors.New(secret)})
	api := NewTemplateMarketApi(svc, fakeActor{id: 3, set: installSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/template-market/install", `{"id":"item-1"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if b := decodeErr(t, env.Data); b.Error != "template_package_invalid" {
		t.Fatalf("data.error = %q, want template_package_invalid", b.Error)
	}
	for _, frag := range []string{"synthetic", "dial tcp", "10.0.0.1"} {
		if strings.Contains(w.Body.String(), frag) {
			t.Fatalf("internal detail leaked into response: %s", w.Body.String())
		}
	}
	assertNoResidual(t, store, "mytheme")
	if len(activate.dirs) != 0 {
		t.Fatalf("activate store called during failed install: %v", activate.dirs)
	}
	if len(audit.entries) != 1 || audit.entries[0].Result != "template_package_invalid" {
		t.Fatalf("audit = %+v, want exactly one template_package_invalid entry", audit.entries)
	}
}

func testInstallSuccess(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	zip := safeZip(t)
	fetcher := &fakeFetcher{result: tmsvc.FetchResult{Items: []tmsvc.RawCatalogItem{newItem(t, "mytheme", zip)}}}
	svc, audit, activate, _ := newSvc(store, enabledConfig(), fetcher, &fakeDownloader{body: zip})
	api := NewTemplateMarketApi(svc, fakeActor{id: 42, set: installSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/template-market/install", `{"id":"item-1"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0 (body %s)", env.Code, w.Body.String())
	}
	var res struct {
		Dir           string `json:"dir"`
		Version       string `json:"version"`
		CatalogItemID string `json:"catalog_item_id"`
	}
	if err := json.Unmarshal(env.Data, &res); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if res.Dir != "mytheme" || res.CatalogItemID != "item-1" || res.Version == "" {
		t.Fatalf("result = %+v, want dir=mytheme catalog_item_id=item-1 non-empty version", res)
	}
	// Acceptance: install must not write current.json and must not touch
	// template.active.
	if ok, _ := store.Exists(context.Background(), storage.CurrentKey("mytheme")); ok {
		t.Fatal("install wrote current.json; install and enable are separate steps")
	}
	if len(activate.dirs) != 0 {
		t.Fatalf("activate store (template.active) called during install: %v", activate.dirs)
	}
	if len(audit.entries) != 1 || audit.entries[0].Result != "success" {
		t.Fatalf("audit = %+v, want exactly one success entry", audit.entries)
	}
	if audit.entries[0].AdminID != 42 {
		t.Fatalf("audit admin_id = %d, want 42 (resolved actor id passed through)", audit.entries[0].AdminID)
	}
}

// ---- V39925 activate -----------------------------------------------------

func testActivatePermissionDenied(t *testing.T) {
	svc := &fakeTemplater{activate: &tmsvc.ActivateResult{Dir: "mytheme", Active: "mytheme"}}
	api := NewTemplateMarketApi(svc, fakeActor{set: permissions.NewSet()})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/template-market/activate", `{"dir":"mytheme"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if b := decodeErr(t, env.Data); b.Error != "forbidden" {
		t.Fatalf("data.error = %q, want forbidden", b.Error)
	}
	if svc.activateCalls != 0 {
		t.Fatalf("service.Activate called %d times, want 0 (permission gates before service)", svc.activateCalls)
	}
}

func testActivateBadBody(t *testing.T) {
	svc := &fakeTemplater{activate: &tmsvc.ActivateResult{}}
	api := NewTemplateMarketApi(svc, fakeActor{set: activateSet})
	r := newRouter(api)

	for _, body := range []string{
		``,                           // empty body
		`{}`,                         // missing dir
		`{"dir":null}`,               // explicit null
		`{"dir":""}`,                 // empty string
		`{"dir":123}`,                // non-string
		`{"dir":"ok","version":123}`, // non-string version
		`{"dir":"ok","version":""}`,  // empty version
	} {
		w, env := doJSON(t, r, http.MethodPost, "/admin/template-market/activate", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q: status = %d, want 422 (body %s)", body, w.Code, w.Body.String())
		}
		if b := decodeErr(t, env.Data); b.Error != "validation_failed" {
			t.Fatalf("body %q: data.error = %q, want validation_failed", body, b.Error)
		}
	}
	if svc.activateCalls != 0 {
		t.Fatalf("service.Activate called %d times, want 0 (body gate before service)", svc.activateCalls)
	}
}

func testActivateNotInstalled(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	svc, _, _, _ := newSvc(store, enabledConfig(), &fakeFetcher{}, &fakeDownloader{})
	api := NewTemplateMarketApi(svc, fakeActor{set: activateSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/template-market/activate", `{"dir":"no-such-theme"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if b := decodeErr(t, env.Data); b.Error != "template_not_installed" {
		t.Fatalf("data.error = %q, want template_not_installed", b.Error)
	}
}

func testActivateBuiltin(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	svc, _, activate, invalidator := newSvc(store, enabledConfig(), &fakeFetcher{}, &fakeDownloader{})
	api := NewTemplateMarketApi(svc, fakeActor{set: activateSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/template-market/activate", `{"dir":"default"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var res struct {
		Dir    string `json:"dir"`
		Active string `json:"active"`
	}
	if err := json.Unmarshal(env.Data, &res); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if res.Dir != "default" || res.Active != "default" {
		t.Fatalf("result = %+v, want dir=default active=default", res)
	}
	if len(activate.dirs) != 1 || activate.dirs[0] != "default" {
		t.Fatalf("activate store calls = %v, want exactly [default]", activate.dirs)
	}
	if invalidator.defaults != 1 {
		t.Fatalf("default-site invalidations = %d, want 1", invalidator.defaults)
	}
}

func testActivateVersionNotFound(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	seedInstall(t, store, "mytheme", safeZip(t))
	svc, _, _, _ := newSvc(store, enabledConfig(), &fakeFetcher{}, &fakeDownloader{})
	api := NewTemplateMarketApi(svc, fakeActor{set: activateSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/template-market/activate", `{"dir":"mytheme","version":"20261215203905-00000000"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if b := decodeErr(t, env.Data); b.Error != "template_not_installed" {
		t.Fatalf("data.error = %q, want template_not_installed", b.Error)
	}
}

func testActivateSuccess(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	version := seedInstall(t, store, "mytheme", safeZip(t))
	svc, _, activate, invalidator := newSvc(store, enabledConfig(), &fakeFetcher{}, &fakeDownloader{})
	api := NewTemplateMarketApi(svc, fakeActor{set: activateSet})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/template-market/activate", `{"dir":"mytheme"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var res struct {
		Dir     string  `json:"dir"`
		Version *string `json:"version"`
		Active  string  `json:"active"`
	}
	if err := json.Unmarshal(env.Data, &res); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if res.Dir != "mytheme" || res.Active != "mytheme" || res.Version == nil || *res.Version != version {
		t.Fatalf("result = %+v, want dir=mytheme active=mytheme version=%s", res, version)
	}
	if len(activate.dirs) != 1 || activate.dirs[0] != "mytheme" {
		t.Fatalf("activate store calls = %v, want exactly [mytheme]", activate.dirs)
	}
	if len(invalidator.packs) != 1 || invalidator.packs[0] != "mytheme" {
		t.Fatalf("pack invalidations = %v, want exactly [mytheme]", invalidator.packs)
	}
	cur, err := storage.New(store).CurrentVersion(context.Background(), "mytheme")
	if err != nil || cur != version {
		t.Fatalf("current version = %q (%v), want %q", cur, err, version)
	}
}

// ---- service error mapping -----------------------------------------------

// testServiceErrorMapping drives writeServiceError through a probe route so the
// full v11 machine-code → HTTP-status table is asserted in one place. The
// underlying error text is never echoed (detail stays log-only).
func testServiceErrorMapping(t *testing.T) {
	api := NewTemplateMarketApi(&fakeTemplater{}, fakeActor{set: activateSet})
	gin.SetMode(gin.TestMode)
	var current error
	r := gin.New()
	r.POST("/probe", func(c *gin.Context) { api.writeServiceError(c, current) })

	cases := []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{tmsvc.ErrMarketDisabled, http.StatusUnprocessableEntity, "template_market_disabled"},
		{tmsvc.ErrCatalogUnavailable, http.StatusBadGateway, "template_catalog_unavailable"},
		{tmsvc.ErrMarketItemNotFound, http.StatusNotFound, "template_market_item_not_found"},
		{tmsvc.ErrDirConflict, http.StatusConflict, "template_dir_conflict"},
		{tmsvc.ErrPackageInvalid, http.StatusUnprocessableEntity, "template_package_invalid"},
		{tmsvc.ErrNotInstalled, http.StatusNotFound, "template_not_installed"},
		{tmsvc.ErrPackageUnavailable, http.StatusUnprocessableEntity, "template_package_unavailable"},
		{tmsvc.ErrValidation, http.StatusUnprocessableEntity, "validation_failed"},
		{errors.New("unclassified boom"), http.StatusInternalServerError, "internal_error"},
	}
	for _, tc := range cases {
		current = tc.err
		req := httptest.NewRequest(http.MethodPost, "/probe", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != tc.wantStatus {
			t.Fatalf("err %v: status = %d, want %d (body %s)", tc.err, w.Code, tc.wantStatus, w.Body.String())
		}
		var env envelope
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode response %q: %v", w.Body.String(), err)
		}
		if b := decodeErr(t, env.Data); b.Error != tc.wantCode {
			t.Fatalf("err %v: data.error = %q, want %q", tc.err, b.Error, tc.wantCode)
		}
		if strings.Contains(w.Body.String(), "boom") {
			t.Fatalf("internal detail leaked into response: %s", w.Body.String())
		}
	}
}
