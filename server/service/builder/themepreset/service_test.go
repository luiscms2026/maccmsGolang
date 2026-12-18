package themepreset

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/themedesign"
)

// fixedBase is the deterministic clock origin. seqClock advances one
// millisecond per call so history timestamps (YmdHis + 3 ms digits) are
// distinct, while updated_at (Unix seconds) stays constant.
var fixedBase = time.Date(2026, 12, 15, 20, 39, 5, 0, time.UTC)

type seqClock struct{ t time.Time }

func (c *seqClock) now() time.Time {
	t := c.t
	c.t = c.t.Add(time.Millisecond)
	return t
}

// failingCloner injects a clone (object-storage version write) failure.
type failingCloner struct{ err error }

func (f failingCloner) Clone(context.Context, string, string, map[string]string, map[string]any) (*string, error) {
	return nil, f.err
}

func newTestService(t *testing.T, opts ...Option) (*Service, *storage.MemoryObjectStore) {
	t.Helper()
	store := storage.NewMemoryObjectStore()
	clock := &seqClock{t: fixedBase}
	opts = append([]Option{WithClock(clock.now)}, opts...)
	return New(store, opts...), store
}

// seedDir makes a theme dir "exist" by writing a current.json pointer (the
// object-storage existence criterion).
func seedDir(t *testing.T, store *storage.MemoryObjectStore, dir string) {
	t.Helper()
	if err := store.Put(context.Background(), storage.CurrentKey(dir), []byte(`{"version":"seed","published_at":0}`)); err != nil {
		t.Fatal(err)
	}
}

func readJSON(t *testing.T, store *storage.MemoryObjectStore, key string) map[string]any {
	t.Helper()
	b, err := store.Get(context.Background(), key)
	if err != nil {
		t.Fatalf("read %s: %v", key, err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal %s: %v", key, err)
	}
	return m
}

func currentVersion(t *testing.T, store *storage.MemoryObjectStore, dir string) string {
	t.Helper()
	b, err := store.Get(context.Background(), storage.CurrentKey(dir))
	if err != nil {
		t.Fatalf("read current.json of %s: %v", dir, err)
	}
	var p storage.CurrentPointer
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatalf("unmarshal current.json of %s: %v", dir, err)
	}
	return p.Version
}

func presetIDOf(draft map[string]any) string {
	attrs, _ := draft["attributes"].(map[string]any)
	if s, ok := attrs["preset_id"].(string); ok {
		return s
	}
	return ""
}

func hasKey(store *storage.MemoryObjectStore, key string) bool {
	_, err := store.Get(context.Background(), key)
	return err == nil
}

// TestD06 is the domain-06 builder entry for the create-from-preset slice
// (06-builder.md §A5, the new contract; no trace.tsv V number yet). It mirrors
// v11 tests/Feature/ThemeDesign/AdminThemeDesignCreateFromPresetHttpTest.php:
// a legal preset clone succeeds with the source package untouched, an
// illegal/reserved/duplicate directory is rejected, and a clone failure leaves
// no draft.json. All data is synthetic.
func TestD06(t *testing.T) {
	t.Run("create_from_preset_clones_scaffold_source_unchanged", testCreateFromPresetClonesScaffold)
	t.Run("create_from_preset_invalid_dir_rejected", testCreateFromPresetInvalidDir)
	t.Run("create_from_preset_reserved_dir_rejected", testCreateFromPresetReservedDir)
	t.Run("create_from_preset_existing_dir_conflict_409", testCreateFromPresetExistingDir)
	t.Run("create_from_preset_empty_name_rejected", testCreateFromPresetEmptyName)
	t.Run("create_from_preset_clone_failure_no_draft", testCreateFromPresetCloneFailure)
	t.Run("create_from_preset_unknown_preset_falls_back", testCreateFromPresetUnknownPreset)
	t.Run("create_from_preset_np2_scaffold_overlay", testCreateFromPresetNp2)
}

// Legal preset clone: draft.json (preset_id == preset-clean) + published.json +
// history + version files (starter kit scaffold + design artifacts + info.ini)
// are written for the target, and the currently-editing source dir is untouched.
func testCreateFromPresetClonesScaffold(t *testing.T) {
	svc, store := newTestService(t)
	ctx := context.Background()
	const src = "manage"
	const target = "pbfrompre"

	// A currently-editing theme must not be modified.
	seedDir(t, store, src)
	srcBefore, err := store.Get(ctx, storage.CurrentKey(src))
	if err != nil {
		t.Fatalf("read source current.json: %v", err)
	}

	res, err := svc.CreateFromPreset(ctx, "preset-clean", target, "From Preset", "")
	if err != nil {
		t.Fatalf("CreateFromPreset: %v", err)
	}
	if res.Dir != target || res.NewTheme != target {
		t.Fatalf("result Dir/NewTheme = %q/%q, want %q", res.Dir, res.NewTheme, target)
	}
	if res.Version == "" {
		t.Fatal("CreateFromPreset version = empty, want a new version")
	}
	if len(res.HistoryTS) != 17 {
		t.Fatalf("HistoryTS = %q, want 17 digits", res.HistoryTS)
	}

	// draft.json carries the preset id (v11 assertion).
	draft := readJSON(t, store, draftKey(target))
	if got := presetIDOf(draft); got != "preset-clean" {
		t.Fatalf("draft.attributes.preset_id = %q, want preset-clean", got)
	}
	if !hasKey(store, publishedKey(target)) {
		t.Fatal("published.json missing")
	}
	if !hasKey(store, designHistoryKey(target, res.HistoryTS)) {
		t.Fatal("history snapshot missing")
	}

	// The package version carries the scaffold, design artifacts and info.ini.
	for _, rel := range []string{
		"html/layout/base.twig", // shared starter kit file
		cssPath,                 // design override CSS
		jsonPath,                // design JSON
		"info.ini",              // package meta (name/intro)
	} {
		if b, err := store.Get(ctx, storage.FileKey(target, res.Version, rel)); err != nil || len(b) == 0 {
			t.Fatalf("version file %q = %q (err %v), want present", rel, b, err)
		}
	}
	if b, err := store.Get(ctx, storage.FileKey(target, res.Version, "info.ini")); err != nil || !strings.Contains(string(b), "From Preset") {
		t.Fatalf("info.ini = %q (err %v), want to contain name %q", b, err, "From Preset")
	}
	if got := currentVersion(t, store, target); got != res.Version {
		t.Fatalf("target current version = %q, want %q", got, res.Version)
	}

	// The source package is untouched: no draft.json, and current.json is byte-identical.
	if hasKey(store, draftKey(src)) {
		t.Fatal("source draft.json created, want source untouched")
	}
	srcAfter, err := store.Get(ctx, storage.CurrentKey(src))
	if err != nil || string(srcBefore) != string(srcAfter) {
		t.Fatalf("source current.json changed: before %q after %q (err %v)", srcBefore, srcAfter, err)
	}
}

// Invalid new-dir names are rejected with validation_failed before any write.
func testCreateFromPresetInvalidDir(t *testing.T) {
	svc, store := newTestService(t)
	ctx := context.Background()

	cases := []string{
		"a",                           // too short (needs >= 2 chars)
		"1abc",                        // must start with a letter
		"-abc",                        // must start with a letter
		"_abc",                        // must start with a letter
		"a b",                         // space
		"dir/name",                    // slash
		".hidden",                     // dot
		"a" + strings.Repeat("x", 32), // 33 chars > 32
	}

	for _, dir := range cases {
		_, err := svc.CreateFromPreset(ctx, "preset-clean", dir, "N", "")
		if themedesign.Code(err) != "validation_failed" {
			t.Fatalf("dir %q: Code(err) = %q, want validation_failed", dir, themedesign.Code(err))
		}
	}
	if keys, _ := store.List(ctx, storage.DirPrefix("")+"/"); len(keys) != 0 {
		t.Fatalf("objects written despite invalid dir: %v", keys)
	}
}

// Reserved dirs (np2-starter / pb-starter / starter) are rejected.
func testCreateFromPresetReservedDir(t *testing.T) {
	svc, store := newTestService(t)
	ctx := context.Background()

	for _, dir := range []string{"np2-starter", "pb-starter", "starter"} {
		_, err := svc.CreateFromPreset(ctx, "preset-clean", dir, "N", "")
		if themedesign.Code(err) != "validation_failed" {
			t.Fatalf("reserved dir %q: Code(err) = %q, want validation_failed", dir, themedesign.Code(err))
		}
	}
	if keys, _ := store.List(ctx, storage.DirPrefix("")+"/"); len(keys) != 0 {
		t.Fatalf("objects written despite reserved dir: %v", keys)
	}
}

// An existing target dir is rejected with theme_design_dir_exists (409), and
// nothing is written to the target.
func testCreateFromPresetExistingDir(t *testing.T) {
	svc, store := newTestService(t)
	ctx := context.Background()
	const target = "existing"
	seedDir(t, store, target)

	_, err := svc.CreateFromPreset(ctx, "preset-clean", target, "N", "")
	if themedesign.Code(err) != "theme_design_dir_exists" {
		t.Fatalf("existing dir: Code(err) = %q, want theme_design_dir_exists", themedesign.Code(err))
	}
	if hasKey(store, draftKey(target)) {
		t.Fatal("draft.json written for conflicting target, want none")
	}
}

// An empty name is rejected with validation_failed (v11 `$name === ”`).
func testCreateFromPresetEmptyName(t *testing.T) {
	svc, store := newTestService(t)
	ctx := context.Background()

	for _, name := range []string{"", "   "} {
		_, err := svc.CreateFromPreset(ctx, "preset-clean", "newtheme", name, "")
		if themedesign.Code(err) != "validation_failed" {
			t.Fatalf("name %q: Code(err) = %q, want validation_failed", name, themedesign.Code(err))
		}
	}
	if keys, _ := store.List(ctx, storage.DirPrefix("")+"/"); len(keys) != 0 {
		t.Fatalf("objects written despite empty name: %v", keys)
	}
}

// Fault injection: a clone failure surfaces the error and leaves no design
// state — no draft.json, no published.json, no history snapshot.
func testCreateFromPresetCloneFailure(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	clock := &seqClock{t: fixedBase}
	svc := New(store, WithClock(clock.now), WithCloner(failingCloner{err: errors.New("injected clone failure")}))
	ctx := context.Background()
	const target = "newtheme"

	if _, err := svc.CreateFromPreset(ctx, "preset-clean", target, "N", ""); err == nil {
		t.Fatal("CreateFromPreset with failing cloner: err = nil, want injected failure")
	}
	if hasKey(store, draftKey(target)) {
		t.Fatal("draft.json written despite clone failure")
	}
	if hasKey(store, publishedKey(target)) {
		t.Fatal("published.json written despite clone failure")
	}
	if keys, _ := store.List(ctx, storage.DirPrefix(target)+"/history/"); len(keys) > 0 {
		t.Fatalf("history written despite clone failure: %v", keys)
	}
}

// An unknown preset id normalizes to preset-clean (v11 ThemePreset::normalizeId).
func testCreateFromPresetUnknownPreset(t *testing.T) {
	svc, store := newTestService(t)
	ctx := context.Background()
	const target = "fromunknown"

	if _, err := svc.CreateFromPreset(ctx, "bogus-preset", target, "N", ""); err != nil {
		t.Fatalf("CreateFromPreset unknown preset: %v", err)
	}
	draft := readJSON(t, store, draftKey(target))
	if got := presetIDOf(draft); got != "preset-clean" {
		t.Fatalf("draft.attributes.preset_id = %q, want preset-clean (fallback)", got)
	}
}

// preset-np2 clones the np2 starter overlay (asset/js/np2-app.js) alongside the
// shared scaffold and records preset_id == preset-np2.
func testCreateFromPresetNp2(t *testing.T) {
	svc, store := newTestService(t)
	ctx := context.Background()
	const target = "fromnp2"

	res, err := svc.CreateFromPreset(ctx, "preset-np2", target, "NP2", "")
	if err != nil {
		t.Fatalf("CreateFromPreset preset-np2: %v", err)
	}
	draft := readJSON(t, store, draftKey(target))
	if got := presetIDOf(draft); got != "preset-np2" {
		t.Fatalf("draft.attributes.preset_id = %q, want preset-np2", got)
	}
	if b, err := store.Get(ctx, storage.FileKey(target, res.Version, "asset/js/np2-app.js")); err != nil || len(b) == 0 {
		t.Fatalf("np2 overlay asset/js/np2-app.js missing: %q (err %v)", b, err)
	}
}
