package templateads

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
)

// errInjectedConfig is the synthetic failure of the ads_dir config reader.
var errInjectedConfig = errors.New("templateads: injected config failure")

// TestD06 is the domain-06 builder entry for this slice (ad-script management).
// It groups the V40570/V40633/V40692 acceptance cases under stable sub-test
// names so `go test -run '^TestD06$'` selects every case below instead of
// silently matching zero tests.
func TestD06(t *testing.T) {
	t.Run("V40570", func(t *testing.T) {
		t.Run("list_returns_only_ads_js_entries", testListOnlyAdsJSEntries)
		t.Run("ads_dir_resolved_invalid_falls_back", testAdsDirResolvedFallback)
		t.Run("missing_dir_template_invalid", testListMissingDir)
		t.Run("config_reader_failure_propagates", testConfigReaderFailure)
	})
	t.Run("V40633", func(t *testing.T) {
		t.Run("invalid_name_rejected_zero_write", testSaveInvalidNameRejected)
		t.Run("path_traversal_name_rejected_zero_write", testSaveTraversalRejected)
		t.Run("server_code_rejected_zero_write", testSaveServerCodeRejected)
		t.Run("valid_script_new_version_readback", testSaveValidScriptReadback)
		t.Run("script_body_static_no_template_execution", testScriptStaticNoExecution)
		t.Run("object_store_failure_preserves_old_version", testObjectStoreFailurePreservesOldVersion)
	})
	t.Run("V40692", func(t *testing.T) {
		t.Run("delete_valid_removes_entry", testDeleteValidRemovesEntry)
		t.Run("delete_missing_not_found", testDeleteMissingNotFound)
		t.Run("delete_invalid_name_rejected_zero_write", testDeleteInvalidNameRejected)
	})
}

const (
	testDir      = "mydir"
	testAdsDir   = "ads"
	testAdsOther = "my-ads"
)

// staticAdsDir is a fixed AdsDirResolver double returning a constant value.
type staticAdsDir string

func (d staticAdsDir) AdsDir(context.Context) (string, error) { return string(d), nil }

// failingAdsDir always fails, for the resolver-error branch.
type failingAdsDir struct{}

func (failingAdsDir) AdsDir(context.Context) (string, error) {
	return "", errInjectedConfig
}

// newTestService wires a Service over a fresh in-memory object store with the
// given ads_dir. The returned store is shared with the underlying templatepkg
// service so tests can assert zero-write and read stored bytes directly.
func newTestService(adsDir string) (*Service, *storage.MemoryObjectStore) {
	store := storage.NewMemoryObjectStore()
	return New(templatepkg.New(store), staticAdsDir(adsDir), nil), store
}

// installBaseline installs a multi-file package as the current version via the
// storage sub-package's publish path, so the dir exists with a current.json
// pointer and the given files are present.
func installBaseline(t *testing.T, store storage.ObjectStore, files map[string]string) {
	t.Helper()
	ctx := context.Background()
	if _, err := storage.New(store).RebuildPageBuilderTheme(ctx, testDir, files, nil); err != nil {
		t.Fatalf("install baseline: %v", err)
	}
}

// readStored returns the current version's stored bytes for relpath, reading the
// object store directly (the static-resource content, never re-parsed).
func readStored(t *testing.T, store storage.ObjectStore, relpath string) string {
	t.Helper()
	ctx := context.Background()
	version, err := storage.New(store).CurrentVersion(ctx, testDir)
	if err != nil {
		t.Fatalf("CurrentVersion: %v", err)
	}
	if version == "" {
		t.Fatal("CurrentVersion = \"\", want a current pointer")
	}
	b, err := store.Get(ctx, storage.FileKey(testDir, version, relpath))
	if err != nil {
		t.Fatalf("read stored %q: %v", relpath, err)
	}
	return string(b)
}

// assertZeroWrite runs fn and asserts the object count is unchanged (no object
// written, the v11 "对象存储零写入" guarantee) and the error code matches want.
func assertZeroWrite(t *testing.T, store *storage.MemoryObjectStore, want string, fn func() error) {
	t.Helper()
	before := store.ObjectCount()
	err := fn()
	if err == nil {
		t.Fatalf("error = nil, want code %q", want)
	}
	if got := templatepkg.Code(err); got != want {
		t.Fatalf("Code = %q, want %q", got, want)
	}
	if got := store.ObjectCount(); got != before {
		t.Fatalf("object count = %d, want %d (zero write on reject)", got, before)
	}
}

// testListOnlyAdsJSEntries verifies ListAds returns exactly the
// asset/{ads_dir}/*.js entries (flat, single level) and nothing else.
func testListOnlyAdsJSEntries(t *testing.T) {
	svc, store := newTestService(testAdsDir)
	installBaseline(t, store, map[string]string{
		"index.twig":              "<h1>hello</h1>",
		"asset/ads/banner.js":     "console.log('banner');",
		"asset/ads/popup.js":      "console.log('popup');",
		"asset/other/not-ad.js":   "console.log('other');",
		"asset/ads/not-js.css":    "body{}",
		"asset/ads/sub/nested.js": "console.log('nested');",
	})

	items, adsDir, err := svc.ListAds(context.Background(), testDir)
	if err != nil {
		t.Fatalf("ListAds: %v", err)
	}
	if adsDir != testAdsDir {
		t.Fatalf("ads_dir = %q, want %q", adsDir, testAdsDir)
	}
	if len(items) != 2 {
		t.Fatalf("ListAds returned %d items (%v), want 2", len(items), names(items))
	}
	// Sorted by name.
	if items[0].Name != "banner" || items[1].Name != "popup" {
		t.Fatalf("items = %v, want [banner popup] sorted", names(items))
	}
	for _, it := range items {
		if !strings.HasPrefix(it.Path, "asset/ads/") || !strings.HasSuffix(it.Path, ".js") {
			t.Fatalf("item path %q outside asset/ads/*.js", it.Path)
		}
		if !strings.Contains(it.Script, it.Name+".js") {
			t.Fatalf("script %q does not reference %s.js", it.Script, it.Name)
		}
		if it.URL != nil {
			t.Fatalf("url = %v, want nil (no public URL resolver)", *it.URL)
		}
	}
	if items[0].Size != len("console.log('banner');") {
		t.Fatalf("banner size = %d, want %d", items[0].Size, len("console.log('banner');"))
	}
}

// testAdsDirResolvedFallback verifies the configured ads_dir is used, and an
// invalid/empty ads_dir falls back to "ads" (v11 validAdsDir).
func testAdsDirResolvedFallback(t *testing.T) {
	ctx := context.Background()

	t.Run("configured_dir_used", func(t *testing.T) {
		store := storage.NewMemoryObjectStore()
		svc := New(templatepkg.New(store), staticAdsDir(testAdsOther), nil)
		installBaseline(t, store, map[string]string{
			"asset/my-ads/banner.js": "one",
			"asset/ads/fallback.js":  "two",
		})
		items, adsDir, err := svc.ListAds(ctx, testDir)
		if err != nil {
			t.Fatalf("ListAds: %v", err)
		}
		if adsDir != testAdsOther {
			t.Fatalf("ads_dir = %q, want %q", adsDir, testAdsOther)
		}
		if len(items) != 1 || items[0].Name != "banner" {
			t.Fatalf("items = %v, want [banner] under asset/my-ads", names(items))
		}
	})

	t.Run("invalid_ads_dir_falls_back", func(t *testing.T) {
		store := storage.NewMemoryObjectStore()
		svc := New(templatepkg.New(store), staticAdsDir("../evil"), nil)
		installBaseline(t, store, map[string]string{
			"asset/ads/banner.js": "one",
		})
		items, adsDir, err := svc.ListAds(ctx, testDir)
		if err != nil {
			t.Fatalf("ListAds: %v", err)
		}
		if adsDir != "ads" {
			t.Fatalf("ads_dir = %q, want \"ads\" (fallback)", adsDir)
		}
		if len(items) != 1 || items[0].Name != "banner" {
			t.Fatalf("items = %v, want [banner] under asset/ads", names(items))
		}
	})

	t.Run("empty_ads_dir_falls_back", func(t *testing.T) {
		store := storage.NewMemoryObjectStore()
		svc := New(templatepkg.New(store), staticAdsDir(""), nil)
		installBaseline(t, store, map[string]string{"asset/ads/banner.js": "one"})
		_, adsDir, err := svc.ListAds(ctx, testDir)
		if err != nil {
			t.Fatalf("ListAds: %v", err)
		}
		if adsDir != "ads" {
			t.Fatalf("ads_dir = %q, want \"ads\"", adsDir)
		}
	})
}

// testListMissingDir verifies a valid-but-missing dir surfaces template_invalid.
func testListMissingDir(t *testing.T) {
	svc, store := newTestService(testAdsDir)
	installBaseline(t, store, map[string]string{"asset/ads/banner.js": "one"})

	_, _, err := svc.ListAds(context.Background(), "does-not-exist")
	if err == nil {
		t.Fatal("ListAds(does-not-exist) = nil, want template_invalid")
	}
	if got := templatepkg.Code(err); got != "template_invalid" {
		t.Fatalf("Code = %q, want template_invalid", got)
	}
}

// testConfigReaderFailure verifies an ads_dir resolver failure (config store
// unavailable) propagates unchanged instead of silently falling back to "ads" —
// the dependency-failure counter-example.
func testConfigReaderFailure(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	svc := New(templatepkg.New(store), failingAdsDir{}, nil)
	installBaseline(t, store, map[string]string{"asset/ads/banner.js": "one"})

	_, _, err := svc.ListAds(context.Background(), testDir)
	if !errors.Is(err, errInjectedConfig) {
		t.Fatalf("ListAds error = %v, want errInjectedConfig", err)
	}
	if err := svc.SaveAds(context.Background(), testDir, "banner", "x"); !errors.Is(err, errInjectedConfig) {
		t.Fatalf("SaveAds error = %v, want errInjectedConfig", err)
	}
	if err := svc.DeleteAds(context.Background(), testDir, "banner"); !errors.Is(err, errInjectedConfig) {
		t.Fatalf("DeleteAds error = %v, want errInjectedConfig", err)
	}
}

// testSaveInvalidNameRejected verifies an invalid {name} (dot, separator,
// traversal, non-ASCII, overlong) is rejected validation_failed with zero
// object writes.
func testSaveInvalidNameRejected(t *testing.T) {
	svc, store := newTestService(testAdsDir)
	installBaseline(t, store, map[string]string{"index.twig": "baseline"})

	names := []string{
		"a.b",                   // dot → non-.js extension smuggling
		"a/b",                   // separator
		"..",                    // traversal segment
		"../evil",               // traversal with a path
		"bad name",              // space
		"café",                  // non-ASCII
		strings.Repeat("a", 61), // overlong (>60)
	}
	for _, name := range names {
		assertZeroWrite(t, store, "validation_failed", func() error {
			return svc.SaveAds(context.Background(), testDir, name, "x")
		})
	}
}

// testSaveTraversalRejected verifies a traversal-shaped name writes zero objects
// (name can never contain a '/' or '..' segment).
func testSaveTraversalRejected(t *testing.T) {
	svc, store := newTestService(testAdsDir)
	installBaseline(t, store, map[string]string{"index.twig": "baseline"})

	assertZeroWrite(t, store, "validation_failed", func() error {
		return svc.SaveAds(context.Background(), testDir, "../../etc/passwd", "x")
	})
}

// testSaveServerCodeRejected verifies a body smuggling server-side code is
// rejected template_file_rejected with zero writes (the server never executes
// ad scripts, and it also refuses to store server-code-smuggling bodies).
func testSaveServerCodeRejected(t *testing.T) {
	svc, store := newTestService(testAdsDir)
	installBaseline(t, store, map[string]string{"index.twig": "baseline"})

	bodies := []string{
		"<?php echo 1; ?>",
		"<% evil %>",
		"{php}evil{/php}",
		`<script language="php">evil</script>`,
	}
	for _, body := range bodies {
		assertZeroWrite(t, store, "template_file_rejected", func() error {
			return svc.SaveAds(context.Background(), testDir, "banner", body)
		})
	}
}

// testSaveValidScriptReadback verifies a valid save writes a new version and the
// stored bytes read back identical to the submitted content.
func testSaveValidScriptReadback(t *testing.T) {
	svc, store := newTestService(testAdsDir)
	installBaseline(t, store, map[string]string{"index.twig": "baseline"})

	const content = "console.log('hello from banner');"
	if err := svc.SaveAds(context.Background(), testDir, "banner", content); err != nil {
		t.Fatalf("SaveAds: %v", err)
	}

	if got := readStored(t, store, "asset/ads/banner.js"); got != content {
		t.Fatalf("stored content = %q, want %q", got, content)
	}

	items, _, err := svc.ListAds(context.Background(), testDir)
	if err != nil {
		t.Fatalf("ListAds: %v", err)
	}
	found := false
	for _, it := range items {
		if it.Name == "banner" {
			found = true
			if it.Size != len(content) {
				t.Fatalf("banner size = %d, want %d", it.Size, len(content))
			}
		}
	}
	if !found {
		t.Fatalf("ListAds missing banner: %v", names(items))
	}

	// Overwrite in place produces a new version with the new content.
	if err := svc.SaveAds(context.Background(), testDir, "banner", "v2"); err != nil {
		t.Fatalf("SaveAds overwrite: %v", err)
	}
	if got := readStored(t, store, "asset/ads/banner.js"); got != "v2" {
		t.Fatalf("stored content after overwrite = %q, want %q", got, "v2")
	}
}

// testScriptStaticNoExecution verifies the .js body is stored byte-for-byte and
// never template-parsed or executed: a body that the ThemeGate would reject
// (a Twig tag and an unregistered function) is accepted verbatim, because an
// ad script is a static resource, not a template.
func testScriptStaticNoExecution(t *testing.T) {
	svc, store := newTestService(testAdsDir)
	installBaseline(t, store, map[string]string{"index.twig": "baseline"})

	// Both constructs would fail templatepkg's Gate (Twig tag '{%' and the
	// unregistered function evil()); they must be stored untouched here.
	const content = `{% if x %}y{% endif %} {{ evil() }}`
	if err := svc.SaveAds(context.Background(), testDir, "widget", content); err != nil {
		t.Fatalf("SaveAds(static js) = %v, want nil (no template parse/execute)", err)
	}
	if got := readStored(t, store, "asset/ads/widget.js"); got != content {
		t.Fatalf("stored content = %q, want %q (byte-for-byte)", got, content)
	}
}

// testObjectStoreFailurePreservesOldVersion is the fault injection: an object
// store failure mid-versioned-write must not corrupt the active version —
// current.json still points to the previous version and the old content is still
// readable (templatepkg writeVersion's atomicity, reached through the
// delegation).
func testObjectStoreFailurePreservesOldVersion(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	svc := New(templatepkg.New(store), staticAdsDir(testAdsDir), nil)
	installBaseline(t, store, map[string]string{"asset/ads/banner.js": "v1"})

	// Fail the manifest write of the new version (the step before current.json
	// switches), so the versioned write aborts without touching the pointer.
	store.BeforePut = func(key string) error {
		if strings.Contains(key, "/manifest/") {
			return errors.New("injected object-store failure")
		}
		return nil
	}

	err := svc.SaveAds(context.Background(), testDir, "banner", "v2")
	if err == nil {
		t.Fatal("SaveAds with injected failure = nil, want error")
	}
	if !strings.Contains(err.Error(), "injected") {
		t.Fatalf("error = %v, want the injected failure to propagate", err)
	}

	// The active version is unchanged: the previous content is still readable.
	if got := readStored(t, store, "asset/ads/banner.js"); got != "v1" {
		t.Fatalf("stored content after failed save = %q, want %q (old version intact)", got, "v1")
	}
}

// testDeleteValidRemovesEntry verifies DeleteAds removes the file from the new
// version while other files survive.
func testDeleteValidRemovesEntry(t *testing.T) {
	svc, store := newTestService(testAdsDir)
	installBaseline(t, store, map[string]string{
		"index.twig":          "baseline",
		"asset/ads/banner.js": "banner",
		"asset/ads/popup.js":  "popup",
	})

	if err := svc.DeleteAds(context.Background(), testDir, "banner"); err != nil {
		t.Fatalf("DeleteAds: %v", err)
	}

	items, _, err := svc.ListAds(context.Background(), testDir)
	if err != nil {
		t.Fatalf("ListAds: %v", err)
	}
	for _, it := range items {
		if it.Name == "banner" {
			t.Fatalf("banner still listed after delete: %v", names(items))
		}
	}
	if len(items) != 1 || items[0].Name != "popup" {
		t.Fatalf("items = %v, want [popup]", names(items))
	}
}

// testDeleteMissingNotFound verifies deleting a missing ad script is not_found.
func testDeleteMissingNotFound(t *testing.T) {
	svc, store := newTestService(testAdsDir)
	installBaseline(t, store, map[string]string{"index.twig": "baseline"})

	err := svc.DeleteAds(context.Background(), testDir, "nope")
	if err == nil {
		t.Fatal("DeleteAds(nope) = nil, want not_found")
	}
	if got := templatepkg.Code(err); got != "not_found" {
		t.Fatalf("Code = %q, want not_found", got)
	}
}

// testDeleteInvalidNameRejected verifies an invalid name on delete is
// validation_failed with zero writes.
func testDeleteInvalidNameRejected(t *testing.T) {
	svc, store := newTestService(testAdsDir)
	installBaseline(t, store, map[string]string{"index.twig": "baseline"})

	assertZeroWrite(t, store, "validation_failed", func() error {
		return svc.DeleteAds(context.Background(), testDir, "bad..name")
	})
}

// names returns the entry names for a compact failure message.
func names(items []AdScript) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Name)
	}
	return out
}
