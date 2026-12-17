package templatemarket

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
)

// --- test doubles ---

type memConfig struct {
	market    MarketConfig
	template  TemplateConfig
	marketErr error
}

func (c memConfig) Market(context.Context) (MarketConfig, error) { return c.market, c.marketErr }
func (c memConfig) Template(context.Context) (TemplateConfig, error) {
	return c.template, nil
}

type fakeFetcher struct {
	result FetchResult
	calls  int
}

func (f *fakeFetcher) Fetch(context.Context, MarketConfig, bool) FetchResult {
	f.calls++
	return f.result
}

type fakeDownloader struct {
	body    []byte
	err     error
	lastMax int
}

func (d *fakeDownloader) Get(_ context.Context, _ string, maxBytes int) ([]byte, error) {
	d.lastMax = maxBytes
	return d.body, d.err
}

type recAudit struct{ entries []AuditEntry }

func (a *recAudit) Record(_ context.Context, e AuditEntry) { a.entries = append(a.entries, e) }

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
	packErr  error
	defErr   error
}

func (i *recInvalidator) InvalidateForPack(_ context.Context, dir string) error {
	i.packs = append(i.packs, dir)
	return i.packErr
}
func (i *recInvalidator) InvalidateDefaultSite(context.Context) error {
	i.defaults++
	return i.defErr
}

// --- helpers ---

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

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
func newItem(t *testing.T, dir string, zip []byte) RawCatalogItem {
	t.Helper()
	item := RawCatalogItem{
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
	var out RawCatalogItem
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal item: %v", err)
	}
	return out
}

// signedCatalogItems signs a catalog and returns the verifyCatalog-decoded
// items (whose Fields maps carry every wire field, including extras).
func signedCatalogItems(t *testing.T, items []map[string]any) []RawCatalogItem {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	raw := signCatalog(t, priv, items)
	decoded, err := verifyCatalog(raw, pubOf(priv))
	if err != nil {
		t.Fatalf("verifyCatalog: %v", err)
	}
	return decoded
}

func newService(store storage.ObjectStore, cfg MarketConfig, fetcher *fakeFetcher, download *fakeDownloader) (*Service, *recAudit, *recActivate, *recInvalidator) {
	audit := &recAudit{}
	activate := &recActivate{}
	invalidator := &recInvalidator{}
	svc := New(store, memConfig{market: cfg}, fetcher,
		WithDownloader(download),
		WithAudit(audit),
		WithActivateStore(activate),
		WithCacheInvalidator(invalidator),
	)
	return svc, audit, activate, invalidator
}

// assertSingleAudit asserts exactly one audit entry with the expected result.
func assertSingleAudit(t *testing.T, a *recAudit, result string) {
	t.Helper()
	if len(a.entries) != 1 {
		t.Fatalf("audit entries = %d (%+v), want exactly 1", len(a.entries), a.entries)
	}
	if a.entries[0].Result != result {
		t.Fatalf("audit result = %q, want %q", a.entries[0].Result, result)
	}
}

// assertNoResidual asserts no object remains under dir's prefix.
func assertNoResidual(t *testing.T, store *storage.MemoryObjectStore, dir string) {
	t.Helper()
	prefix := storage.DirPrefix(dir) + "/"
	for _, key := range store.Keys() {
		if strings.HasPrefix(key, prefix) {
			t.Fatalf("residual object after failed install: %s", key)
		}
	}
}

func enabledConfig() MarketConfig {
	return MarketConfig{Enabled: true, CatalogURL: "https://market.example/catalog.json", CacheTTL: 60}
}

// --- TestD06 domain entry: groups every acceptance case under stable sub-test
// names so `go test -run '^TestD06$'` selects them all (never zero tests). ---

func TestD06(t *testing.T) {
	t.Run("V39773_catalog", func(t *testing.T) {
		t.Run("disabled_returns_local_without_fetch", testCatalogDisabled)
		t.Run("enabled_merges_and_strips_sensitive", testCatalogMergeStrip)
		t.Run("preserves_extra_fields_and_explicit_null", testCatalogPreservesExtraFields)
		t.Run("installed_pack_merges_state", testCatalogInstalledMerge)
	})
	t.Run("V39815_refresh", func(t *testing.T) {
		t.Run("disabled", testRefreshDisabled)
		t.Run("catalog_unavailable", testRefreshUnavailable)
		t.Run("success_count", testRefreshSuccess)
	})
	t.Run("V39856_install", func(t *testing.T) {
		t.Run("disabled_audit", testInstallDisabled)
		t.Run("catalog_unavailable_audit", testInstallCatalogUnavailable)
		t.Run("item_not_found_audit", testInstallItemNotFound)
		t.Run("dir_conflict_audit", testInstallDirConflict)
		t.Run("download_fail_audit_no_residual", testInstallDownloadFail)
		t.Run("oversized_body_audit_no_residual", testInstallOversizedBody)
		t.Run("hash_mismatch_audit", testInstallHashMismatch)
		t.Run("unzip_fail_audit", testInstallUnzipFail)
		t.Run("file_guard_audit", testInstallFileGuardFail)
		t.Run("theme_gate_audit", testInstallGateFail)
		t.Run("uppercase_twig_gate_audit", testInstallUppercaseTwigGate)
		t.Run("write_fail_audit_no_residual", testInstallWriteFail)
		t.Run("success_no_current_no_active", testInstallSuccess)
	})
	t.Run("V39925_activate", func(t *testing.T) {
		t.Run("not_installed", testActivateNotInstalled)
		t.Run("builtin", testActivateBuiltin)
		t.Run("version_not_found", testActivateVersionNotFound)
		t.Run("prewarm_fail", testActivatePrewarmFail)
		t.Run("prewarm_size_mismatch", testActivatePrewarmSizeMismatch)
		t.Run("no_store_leaves_pointer_untouched", testActivateNoStoreLeavesPointerUntouched)
		t.Run("invalidation_failure_rolls_back", testActivateInvalidationFailureRollsBack)
		t.Run("success_pointer_and_active", testActivateSuccess)
	})
}

// --- catalog ---

func testCatalogDisabled(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	fetcher := &fakeFetcher{result: FetchResult{Items: []RawCatalogItem{newItem(t, "mytheme", nil)}}}
	svc, _, _, _ := newService(store, MarketConfig{Enabled: false}, fetcher, &fakeDownloader{})

	res, err := svc.Catalog(context.Background())
	if err != nil {
		t.Fatalf("Catalog: %v", err)
	}
	if res.Enabled {
		t.Fatal("Enabled = true, want false")
	}
	if len(res.Items) != 0 {
		t.Fatalf("Items = %+v, want empty", res.Items)
	}
	if fetcher.calls != 0 {
		t.Fatalf("fetcher called %d times, want 0 (no outbound when disabled)", fetcher.calls)
	}
	if len(res.Local) < 3 {
		t.Fatalf("Local = %+v, want at least the 3 builtin themes", res.Local)
	}
}

func testCatalogMergeStrip(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	item := newItem(t, "mytheme", nil)
	item.Tags = "a , b"
	fetcher := &fakeFetcher{result: FetchResult{Items: []RawCatalogItem{item}}}
	svc, _, _, _ := newService(store, enabledConfig(), fetcher, &fakeDownloader{})

	res, err := svc.Catalog(context.Background())
	if err != nil {
		t.Fatalf("Catalog: %v", err)
	}
	if !res.Enabled || len(res.Items) != 1 {
		t.Fatalf("res = %+v", res)
	}
	out := res.Items[0]
	if out.ID() == nil || *out.ID() != "item-1" || out.Dir() != "mytheme" {
		t.Fatalf("item = %+v", out)
	}
	if len(out.Tags()) != 2 || out.Tags()[0] != "a" || out.Tags()[1] != "b" {
		t.Fatalf("tags = %v", out.Tags())
	}
	if out.Installed() {
		t.Fatal("installed = true, want false (not installed yet)")
	}
	if out.LocalVersion() != nil {
		t.Fatalf("local_version = %v, want nil (explicit null)", out.LocalVersion())
	}
	// The sensitive fields must be absent from the marshalled item, and the
	// null/[] contract must be explicit.
	b, err := marshalJSON(out)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	if strings.Contains(s, "package_url") || strings.Contains(s, "package_hash") || strings.Contains(s, "signature") {
		t.Fatalf("catalog item leaks sensitive field: %s", b)
	}
	if !strings.Contains(s, `"local_version":null`) {
		t.Fatalf("catalog item must carry explicit local_version:null, got %s", b)
	}
	if !strings.Contains(s, `"tags":["a","b"]`) {
		t.Fatalf("catalog item must carry explicit tags array, got %s", b)
	}
}

// testCatalogPreservesExtraFields locks P1 #1: mergeInstalled strips only the
// three sensitive fields and preserves every other catalog field (intro/author/
// image/...), normalizing tags to an array and emitting local_version:null for
// uninstalled items.
func testCatalogPreservesExtraFields(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	item := map[string]any{
		"id":           "item-1",
		"name":         "My Theme",
		"dir":          "mytheme",
		"version":      "1.2.0",
		"intro":        "intro text",
		"author":       "acme",
		"image":        "https://img.example/a.png",
		"tags":         "影视, 简约",
		"package_url":  "https://pkg.example/a.zip",
		"package_hash": "sha256:" + strings.Repeat("a", 64),
	}
	items := signedCatalogItems(t, []map[string]any{item})
	fetcher := &fakeFetcher{result: FetchResult{Items: items}}
	svc, _, _, _ := newService(store, enabledConfig(), fetcher, &fakeDownloader{})

	res, err := svc.Catalog(context.Background())
	if err != nil {
		t.Fatalf("Catalog: %v", err)
	}
	out := res.Items[0]
	if out.Dir() != "mytheme" || out.Name() != "My Theme" || out.Version() != "1.2.0" {
		t.Fatalf("item = %+v", out)
	}
	if v, ok := out.Get("intro"); !ok || v != "intro text" {
		t.Fatalf("intro = %v (%v), want intro text", v, ok)
	}
	if v, ok := out.Get("author"); !ok || v != "acme" {
		t.Fatalf("author = %v (%v), want acme", v, ok)
	}
	if v, ok := out.Get("image"); !ok || v != "https://img.example/a.png" {
		t.Fatalf("image = %v (%v), want preserved", v, ok)
	}
	if len(out.Tags()) != 2 || out.Tags()[0] != "影视" || out.Tags()[1] != "简约" {
		t.Fatalf("tags = %v", out.Tags())
	}
	if out.Installed() || out.LocalVersion() != nil {
		t.Fatalf("installed=%v local_version=%v, want false/nil", out.Installed(), out.LocalVersion())
	}
	b, err := marshalJSON(out)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	for _, forbidden := range []string{"package_url", "package_hash", "signature"} {
		if strings.Contains(s, forbidden) {
			t.Fatalf("catalog item leaks %q: %s", forbidden, b)
		}
	}
	if !strings.Contains(s, `"intro":"intro text"`) || !strings.Contains(s, `"author":"acme"`) {
		t.Fatalf("extra fields not preserved: %s", b)
	}
	if !strings.Contains(s, `"local_version":null`) {
		t.Fatalf("local_version must be explicit null: %s", b)
	}
}

// testCatalogInstalledMerge installs a pack, then verifies Catalog merges the
// installed / local_version state onto the catalog item and lists it locally.
func testCatalogInstalledMerge(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	zip := safeZip(t)
	dl := &fakeDownloader{body: zip}
	fetcher := &fakeFetcher{result: FetchResult{Items: []RawCatalogItem{newItem(t, "mytheme", zip)}}}
	svc, _, _, _ := newService(store, enabledConfig(), fetcher, dl)
	if _, err := svc.Install(context.Background(), "item-1", 7); err != nil {
		t.Fatalf("Install: %v", err)
	}

	res, err := svc.Catalog(context.Background())
	if err != nil {
		t.Fatalf("Catalog: %v", err)
	}
	if len(res.Items) != 1 || !res.Items[0].Installed() {
		t.Fatalf("items = %+v, want one installed item", res.Items)
	}
	if res.Items[0].LocalVersion() == nil || *res.Items[0].LocalVersion() != "1.0.0" {
		t.Fatalf("local_version = %v, want 1.0.0", res.Items[0].LocalVersion())
	}
	found := false
	for _, l := range res.Local {
		if l.Dir == "mytheme" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Local = %+v, want mytheme listed", res.Local)
	}
}

// --- refresh ---

func testRefreshDisabled(t *testing.T) {
	svc, _, _, _ := newService(storage.NewMemoryObjectStore(), MarketConfig{Enabled: false}, &fakeFetcher{}, &fakeDownloader{})
	if _, err := svc.RefreshCatalog(context.Background()); Code(err) != "template_market_disabled" {
		t.Fatalf("RefreshCatalog = %v, want template_market_disabled", err)
	}
}

func testRefreshUnavailable(t *testing.T) {
	svc, _, _, _ := newService(storage.NewMemoryObjectStore(), enabledConfig(), &fakeFetcher{result: FetchResult{}}, &fakeDownloader{})
	if _, err := svc.RefreshCatalog(context.Background()); Code(err) != "template_catalog_unavailable" {
		t.Fatalf("RefreshCatalog = %v, want template_catalog_unavailable", err)
	}
}

func testRefreshSuccess(t *testing.T) {
	fetcher := &fakeFetcher{result: FetchResult{Items: []RawCatalogItem{newItem(t, "mytheme", nil)}}}
	svc, _, _, _ := newService(storage.NewMemoryObjectStore(), enabledConfig(), fetcher, &fakeDownloader{})
	res, err := svc.RefreshCatalog(context.Background())
	if err != nil {
		t.Fatalf("RefreshCatalog: %v", err)
	}
	if res.Count != 1 {
		t.Fatalf("Count = %d, want 1", res.Count)
	}
}

// --- install failure branches ---

func testInstallDisabled(t *testing.T) {
	svc, audit, _, _ := newService(storage.NewMemoryObjectStore(), MarketConfig{Enabled: false}, &fakeFetcher{}, &fakeDownloader{})
	if _, err := svc.Install(context.Background(), "item-1", 7); Code(err) != "template_market_disabled" {
		t.Fatalf("Install = %v, want template_market_disabled", err)
	}
	assertSingleAudit(t, audit, "template_market_disabled")
}

func testInstallCatalogUnavailable(t *testing.T) {
	svc, audit, _, _ := newService(storage.NewMemoryObjectStore(), enabledConfig(), &fakeFetcher{result: FetchResult{}}, &fakeDownloader{})
	if _, err := svc.Install(context.Background(), "item-1", 7); Code(err) != "template_catalog_unavailable" {
		t.Fatalf("Install = %v, want template_catalog_unavailable", err)
	}
	assertSingleAudit(t, audit, "template_catalog_unavailable")
}

func testInstallItemNotFound(t *testing.T) {
	fetcher := &fakeFetcher{result: FetchResult{Items: []RawCatalogItem{newItem(t, "mytheme", nil)}}}
	svc, audit, _, _ := newService(storage.NewMemoryObjectStore(), enabledConfig(), fetcher, &fakeDownloader{})
	if _, err := svc.Install(context.Background(), "other", 7); Code(err) != "template_market_item_not_found" {
		t.Fatalf("Install = %v, want template_market_item_not_found", err)
	}
	assertSingleAudit(t, audit, "template_market_item_not_found")
}

func testInstallDirConflict(t *testing.T) {
	fetcher := &fakeFetcher{result: FetchResult{Items: []RawCatalogItem{newItem(t, "default", nil)}}}
	svc, audit, _, _ := newService(storage.NewMemoryObjectStore(), enabledConfig(), fetcher, &fakeDownloader{})
	if _, err := svc.Install(context.Background(), "item-1", 7); Code(err) != "template_dir_conflict" {
		t.Fatalf("Install = %v, want template_dir_conflict", err)
	}
	assertSingleAudit(t, audit, "template_dir_conflict")
	if audit.entries[0].Dir != "default" {
		t.Fatalf("audit dir = %q, want default", audit.entries[0].Dir)
	}
}

func testInstallDownloadFail(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	zip := safeZip(t)
	fetcher := &fakeFetcher{result: FetchResult{Items: []RawCatalogItem{newItem(t, "mytheme", zip)}}}
	svc, audit, _, _ := newService(store, enabledConfig(), fetcher, &fakeDownloader{err: errBoom})
	if _, err := svc.Install(context.Background(), "item-1", 7); Code(err) != "template_package_invalid" {
		t.Fatalf("Install = %v, want template_package_invalid", err)
	}
	assertSingleAudit(t, audit, "template_package_invalid")
	assertNoResidual(t, store, "mytheme")
}

// testInstallOversizedBody locks P1 #4: the service re-checks the returned body
// length against the 10 MiB cap and never trusts a misbehaving Downloader.
func testInstallOversizedBody(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	// A zip that is itself over 10 MiB but whose files each stay under the
	// per-file limit: two incompressible ~6 MiB PNGs push the compressed archive
	// past the 10 MiB cap without tripping extractZip's per-file (10 MiB) or
	// total (50 MiB) limits — so the ONLY thing that rejects this package is the
	// server-side body re-check.
	chunk := 6 * 1024 * 1024
	a := make([]byte, chunk)
	b := make([]byte, chunk)
	if _, err := rand.Read(a); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	zip := buildZip(t, map[string]string{
		"html/index/index.twig": `<h1>{{ theme "logo" }}</h1>`,
		"asset/img/a.png":       string(a),
		"asset/img/b.png":       string(b),
	})
	if len(zip) <= MaxPackageBytes {
		t.Fatalf("fixture zip = %d bytes, want > %d", len(zip), MaxPackageBytes)
	}
	fetcher := &fakeFetcher{result: FetchResult{Items: []RawCatalogItem{newItem(t, "mytheme", zip)}}}
	// The downloader ignores the cap and returns the oversized body.
	svc, audit, _, _ := newService(store, enabledConfig(), fetcher, &fakeDownloader{body: zip})
	if _, err := svc.Install(context.Background(), "item-1", 7); Code(err) != "template_package_invalid" {
		t.Fatalf("Install = %v, want template_package_invalid", err)
	}
	assertSingleAudit(t, audit, "template_package_invalid")
	assertNoResidual(t, store, "mytheme")
}

var errBoom = errBoomType{}

type errBoomType struct{}

func (errBoomType) Error() string { return "boom" }

func testInstallHashMismatch(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	zip := safeZip(t)
	item := newItem(t, "mytheme", zip)
	item.PackageHash = "sha256:" + strings.Repeat("0", 64) // wrong hash
	fetcher := &fakeFetcher{result: FetchResult{Items: []RawCatalogItem{item}}}
	svc, audit, _, _ := newService(store, enabledConfig(), fetcher, &fakeDownloader{body: zip})
	if _, err := svc.Install(context.Background(), "item-1", 7); Code(err) != "template_package_invalid" {
		t.Fatalf("Install = %v, want template_package_invalid", err)
	}
	assertSingleAudit(t, audit, "template_package_invalid")
	assertNoResidual(t, store, "mytheme")
}

func testInstallUnzipFail(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	body := []byte("not a zip")
	item := newItem(t, "mytheme", body)
	fetcher := &fakeFetcher{result: FetchResult{Items: []RawCatalogItem{item}}}
	svc, audit, _, _ := newService(store, enabledConfig(), fetcher, &fakeDownloader{body: body})
	if _, err := svc.Install(context.Background(), "item-1", 7); Code(err) != "template_package_invalid" {
		t.Fatalf("Install = %v, want template_package_invalid", err)
	}
	assertSingleAudit(t, audit, "template_package_invalid")
	assertNoResidual(t, store, "mytheme")
}

func testInstallFileGuardFail(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	body := buildZip(t, map[string]string{
		"html/index.twig": "safe",
		"evil.php":        "<?php",
	})
	item := newItem(t, "mytheme", body)
	fetcher := &fakeFetcher{result: FetchResult{Items: []RawCatalogItem{item}}}
	svc, audit, _, _ := newService(store, enabledConfig(), fetcher, &fakeDownloader{body: body})
	if _, err := svc.Install(context.Background(), "item-1", 7); Code(err) != "template_package_invalid" {
		t.Fatalf("Install = %v, want template_package_invalid", err)
	}
	assertSingleAudit(t, audit, "template_package_invalid")
	assertNoResidual(t, store, "mytheme")
}

func testInstallGateFail(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	body := buildZip(t, map[string]string{
		"html/index/index.twig": "{{ x|sort }}",
		"asset/app.css":         "body{}",
	})
	item := newItem(t, "mytheme", body)
	fetcher := &fakeFetcher{result: FetchResult{Items: []RawCatalogItem{item}}}
	svc, audit, _, _ := newService(store, enabledConfig(), fetcher, &fakeDownloader{body: body})
	if _, err := svc.Install(context.Background(), "item-1", 7); Code(err) != "template_package_invalid" {
		t.Fatalf("Install = %v, want template_package_invalid", err)
	}
	assertSingleAudit(t, audit, "template_package_invalid")
	assertNoResidual(t, store, "mytheme")
}

// testInstallUppercaseTwigGate locks the P1 fix end-to-end: a package whose
// forbidden construct lives in a `.TWIG` (uppercase) file must be rejected by
// the whole-package gate, not slip past it on the case of the extension.
func testInstallUppercaseTwigGate(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	body := buildZip(t, map[string]string{
		"html/index/index.TWIG": "{{ x|sort }}",
		"asset/app.css":         "body{}",
	})
	item := newItem(t, "mytheme", body)
	fetcher := &fakeFetcher{result: FetchResult{Items: []RawCatalogItem{item}}}
	svc, audit, _, _ := newService(store, enabledConfig(), fetcher, &fakeDownloader{body: body})
	if _, err := svc.Install(context.Background(), "item-1", 7); Code(err) != "template_package_invalid" {
		t.Fatalf("Install = %v, want template_package_invalid", err)
	}
	assertSingleAudit(t, audit, "template_package_invalid")
	assertNoResidual(t, store, "mytheme")
}

func testInstallWriteFail(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	zip := safeZip(t)
	fetcher := &fakeFetcher{result: FetchResult{Items: []RawCatalogItem{newItem(t, "mytheme", zip)}}}
	svc, audit, _, _ := newService(store, enabledConfig(), fetcher, &fakeDownloader{body: zip})

	store.BeforePut = func(key string) error {
		if strings.HasSuffix(key, ".json") && strings.Contains(key, "/manifest/") {
			return errBoom
		}
		return nil
	}
	if _, err := svc.Install(context.Background(), "item-1", 7); Code(err) != "template_package_invalid" {
		t.Fatalf("Install = %v, want template_package_invalid", err)
	}
	assertSingleAudit(t, audit, "template_package_invalid")
	assertNoResidual(t, store, "mytheme")
}

func testInstallSuccess(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	zip := safeZip(t)
	dl := &fakeDownloader{body: zip}
	fetcher := &fakeFetcher{result: FetchResult{Items: []RawCatalogItem{newItem(t, "mytheme", zip)}}}
	svc, audit, activate, _ := newService(store, enabledConfig(), fetcher, dl)

	res, err := svc.Install(context.Background(), "item-1", 7)
	if dl.lastMax != MaxPackageBytes {
		t.Fatalf("downloader maxBytes = %d, want %d (10 MiB cap)", dl.lastMax, MaxPackageBytes)
	}
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if res.Dir != "mytheme" || res.Version == "" || res.CatalogItemID != "item-1" {
		t.Fatalf("res = %+v", res)
	}
	assertSingleAudit(t, audit, "success")
	if audit.entries[0].Version != res.Version {
		t.Fatalf("audit version = %q, want %q", audit.entries[0].Version, res.Version)
	}

	// Install must NOT write current.json ...
	ok, _ := store.Exists(context.Background(), storage.CurrentKey("mytheme"))
	if ok {
		t.Fatal("install wrote current.json")
	}
	// ... and must NOT touch template.active.
	if len(activate.dirs) != 0 {
		t.Fatalf("install touched template.active: %v", activate.dirs)
	}
	inst, err := svc.pkgs.InstalledVersion(context.Background(), "mytheme")
	if err != nil || inst != res.Version {
		t.Fatalf("InstalledVersion = (%q, %v), want (%q, nil)", inst, err, res.Version)
	}
}

// --- activate ---

func testActivateNotInstalled(t *testing.T) {
	svc, _, _, _ := newService(storage.NewMemoryObjectStore(), enabledConfig(), &fakeFetcher{}, &fakeDownloader{})
	if _, err := svc.Activate(context.Background(), "mytheme", nil); Code(err) != "template_not_installed" {
		t.Fatalf("Activate = %v, want template_not_installed", err)
	}
}

func testActivateBuiltin(t *testing.T) {
	svc, _, activate, invalidator := newService(storage.NewMemoryObjectStore(), enabledConfig(), &fakeFetcher{}, &fakeDownloader{})
	res, err := svc.Activate(context.Background(), "default", nil)
	if err != nil {
		t.Fatalf("Activate(default): %v", err)
	}
	if res.Version != nil {
		t.Fatalf("builtin activate version = %v, want nil", *res.Version)
	}
	if len(activate.dirs) != 1 || activate.dirs[0] != "default" {
		t.Fatalf("activate dirs = %v, want [default]", activate.dirs)
	}
	if invalidator.defaults != 1 {
		t.Fatalf("invalidateDefaultSite calls = %d, want 1", invalidator.defaults)
	}
}

func testActivateVersionNotFound(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	zip := safeZip(t)
	fetcher := &fakeFetcher{result: FetchResult{Items: []RawCatalogItem{newItem(t, "mytheme", zip)}}}
	svc, _, _, _ := newService(store, enabledConfig(), fetcher, &fakeDownloader{body: zip})
	if _, err := svc.Install(context.Background(), "item-1", 7); err != nil {
		t.Fatalf("Install: %v", err)
	}
	other := "00000000000000-ffffffff"
	if _, err := svc.Activate(context.Background(), "mytheme", &other); Code(err) != "template_not_installed" {
		t.Fatalf("Activate = %v, want template_not_installed", err)
	}
}

func testActivatePrewarmFail(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	zip := safeZip(t)
	fetcher := &fakeFetcher{result: FetchResult{Items: []RawCatalogItem{newItem(t, "mytheme", zip)}}}
	svc, _, _, _ := newService(store, enabledConfig(), fetcher, &fakeDownloader{body: zip})
	res, err := svc.Install(context.Background(), "item-1", 7)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	ctx := context.Background()
	if err := store.Delete(ctx, storage.FileKey("mytheme", res.Version, "html/index/index.twig")); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := svc.Activate(ctx, "mytheme", nil); Code(err) != "template_package_unavailable" {
		t.Fatalf("Activate = %v, want template_package_unavailable", err)
	}
	if cur, _ := svc.pkgs.CurrentVersion(ctx, "mytheme"); cur != "" {
		t.Fatalf("current pointer = %q, want empty after prewarm failure", cur)
	}
}

// testActivatePrewarmSizeMismatch locks the P2 prewarm fix: a manifest whose
// size no longer matches the stored content must fail pre-warm (v11 rejects it)
// and leave the pointer untouched.
func testActivatePrewarmSizeMismatch(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	zip := safeZip(t)
	fetcher := &fakeFetcher{result: FetchResult{Items: []RawCatalogItem{newItem(t, "mytheme", zip)}}}
	svc, _, _, _ := newService(store, enabledConfig(), fetcher, &fakeDownloader{body: zip})
	res, err := svc.Install(context.Background(), "item-1", 7)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	ctx := context.Background()
	// Tamper the manifest: keep the hash correct but lie about the size.
	b, err := store.Get(ctx, storage.ManifestKey("mytheme", res.Version))
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	var m storage.Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal manifest: %v", err)
	}
	e := m["html/index/index.twig"]
	e.Size = 999999
	m["html/index/index.twig"] = e
	tampered, err := marshalJSON(m)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	if err := store.Put(ctx, storage.ManifestKey("mytheme", res.Version), tampered); err != nil {
		t.Fatalf("Put manifest: %v", err)
	}
	if _, err := svc.Activate(ctx, "mytheme", nil); Code(err) != "template_package_unavailable" {
		t.Fatalf("Activate = %v, want template_package_unavailable", err)
	}
	if cur, _ := svc.pkgs.CurrentVersion(ctx, "mytheme"); cur != "" {
		t.Fatalf("current pointer = %q, want empty after size-mismatch prewarm failure", cur)
	}
}

// testActivateNoStoreLeavesPointerUntouched locks P1 #2 (first half): a missing
// ActivateStore must be detected BEFORE the current.json pointer is switched.
func testActivateNoStoreLeavesPointerUntouched(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	zip := safeZip(t)
	fetcher := &fakeFetcher{result: FetchResult{Items: []RawCatalogItem{newItem(t, "mytheme", zip)}}}
	// No WithActivateStore.
	svc := New(store, memConfig{market: enabledConfig()}, fetcher, WithDownloader(&fakeDownloader{body: zip}))
	if _, err := svc.Install(context.Background(), "item-1", 7); err != nil {
		t.Fatalf("Install: %v", err)
	}
	ctx := context.Background()
	if _, err := svc.Activate(ctx, "mytheme", nil); err != ErrActivateNotWired {
		t.Fatalf("Activate = %v, want ErrActivateNotWired", err)
	}
	if ok, _ := store.Exists(ctx, storage.CurrentKey("mytheme")); ok {
		t.Fatal("Activate switched current.json despite missing ActivateStore")
	}
}

// testActivateInvalidationFailureRollsBack locks P1 #2 (second half): a cache
// invalidation failure must restore both the current.json pointer and
// template.active.
func testActivateInvalidationFailureRollsBack(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	zip := safeZip(t)
	fetcher := &fakeFetcher{result: FetchResult{Items: []RawCatalogItem{newItem(t, "mytheme", zip)}}}
	audit := &recAudit{}
	activate := &recActivate{}
	invalidator := &recInvalidator{packErr: errBoom}
	svc := New(store, memConfig{market: enabledConfig(), template: TemplateConfig{Active: "othertheme"}}, fetcher,
		WithDownloader(&fakeDownloader{body: zip}),
		WithAudit(audit),
		WithActivateStore(activate),
		WithCacheInvalidator(invalidator),
	)
	if _, err := svc.Install(context.Background(), "item-1", 7); err != nil {
		t.Fatalf("Install: %v", err)
	}
	ctx := context.Background()
	if _, err := svc.Activate(ctx, "mytheme", nil); err != errBoom {
		t.Fatalf("Activate = %v, want the invalidator error", err)
	}
	// current.json restored (was absent before -> deleted).
	if ok, _ := store.Exists(ctx, storage.CurrentKey("mytheme")); ok {
		t.Fatal("current.json left behind after invalidation failure")
	}
	// template.active restored to the previous active ("othertheme").
	if len(activate.dirs) != 2 || activate.dirs[0] != "mytheme" || activate.dirs[1] != "othertheme" {
		t.Fatalf("activate dirs = %v, want [mytheme othertheme]", activate.dirs)
	}
}

func testActivateSuccess(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	zip := safeZip(t)
	fetcher := &fakeFetcher{result: FetchResult{Items: []RawCatalogItem{newItem(t, "mytheme", zip)}}}
	svc, _, activate, invalidator := newService(store, enabledConfig(), fetcher, &fakeDownloader{body: zip})
	inst, err := svc.Install(context.Background(), "item-1", 7)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}

	ctx := context.Background()
	res, err := svc.Activate(ctx, "mytheme", nil)
	if err != nil {
		t.Fatalf("Activate: %v", err)
	}
	if res.Version == nil || *res.Version != inst.Version {
		t.Fatalf("activate version = %v, want %q", res.Version, inst.Version)
	}
	cur, _ := svc.pkgs.CurrentVersion(ctx, "mytheme")
	if cur != inst.Version {
		t.Fatalf("current pointer = %q, want %q", cur, inst.Version)
	}
	if len(activate.dirs) != 1 || activate.dirs[0] != "mytheme" {
		t.Fatalf("activate dirs = %v, want [mytheme]", activate.dirs)
	}
	if len(invalidator.packs) != 1 || invalidator.packs[0] != "mytheme" {
		t.Fatalf("invalidator packs = %v, want [mytheme]", invalidator.packs)
	}
}
