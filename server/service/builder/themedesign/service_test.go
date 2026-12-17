package themedesign

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
)

// fixedBase is the deterministic clock origin for the tests. The seqClock
// advances one millisecond per call so history timestamps (YmdHis + 3 ms
// digits) are distinct and strictly increasing, while updated_at (Unix
// seconds) stays constant.
var fixedBase = time.Date(2026, 12, 15, 20, 39, 5, 0, time.UTC)

type seqClock struct{ t time.Time }

func (c *seqClock) now() time.Time {
	t := c.t
	c.t = c.t.Add(time.Millisecond)
	return t
}

type recordingActivate struct {
	dirs []string
	err  error
}

func (r *recordingActivate) SetActiveTemplate(_ context.Context, dir string) error {
	r.dirs = append(r.dirs, dir)
	return r.err
}

type recordingInvalidator struct{ calls int }

func (r *recordingInvalidator) InvalidateDefaultSite(context.Context) error { r.calls++; return nil }

// recordingPresetApplier records the preset / preset_reset package
// materialization calls (injected via WithPresetApplier in tests).
type recordingPresetApplier struct {
	shells  []string
	rebases []string
	err     error
}

func (r *recordingPresetApplier) ApplyShellToPackage(_ context.Context, _ string, presetID string) error {
	r.shells = append(r.shells, presetID)
	return r.err
}

func (r *recordingPresetApplier) RebasePackageToSkeleton(_ context.Context, _ string, presetID string, _ map[string]string) error {
	r.rebases = append(r.rebases, presetID)
	return r.err
}

type fixedPBTheme struct{ ok bool }

func (f fixedPBTheme) IsPageBuilderTheme(context.Context, string) (bool, error) { return f.ok, nil }

// failingPublisher injects an object-storage/version-write failure.
type failingPublisher struct{ err error }

func (f failingPublisher) Publish(context.Context, string, map[string]string, map[string]any) (*string, error) {
	return nil, f.err
}

// failingCloner injects a mode=new clone failure.
type failingCloner struct{ err error }

func (f failingCloner) Clone(context.Context, string, string, map[string]string, map[string]any) (*string, error) {
	return nil, f.err
}

// newTestService builds a Service over one shared MemoryObjectStore: the design
// blobs (draft/published/history) and the version writer (storage.Service)
// both read/write that store. The themedesign clock is deterministic; the
// version number (storage.Service) uses its own production clock + crypto/rand.
func newTestService(t *testing.T, opts ...Option) (*Service, *storage.MemoryObjectStore) {
	t.Helper()
	store := storage.NewMemoryObjectStore()
	ps := storage.New(store)
	clock := &seqClock{t: fixedBase}
	opts = append([]Option{WithClock(clock.now)}, opts...)
	return New(store, PublisherFunc(ps.RebuildPageBuilderTheme), opts...), store
}

// seedDir makes a theme dir "exist" by writing a current.json pointer (the
// object-storage existence criterion used by ObjectStoreDirLister).
func seedDir(t *testing.T, store *storage.MemoryObjectStore, dir string) {
	t.Helper()
	if err := store.Put(context.Background(), storage.CurrentKey(dir), []byte(`{"version":"seed","published_at":0}`)); err != nil {
		t.Fatal(err)
	}
}

// seedPublishedVersion installs files as a real current version of dir (files
// -> manifest -> current.json) so mode=new clone has package content to copy.
func seedPublishedVersion(t *testing.T, store *storage.MemoryObjectStore, dir string, files map[string]string) string {
	t.Helper()
	ps := storage.New(store)
	v, err := ps.InstallMarketVersion(context.Background(), dir, files, map[string]any{"source": "test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := ps.SetCurrent(context.Background(), dir, v); err != nil {
		t.Fatal(err)
	}
	return v
}

func countManifests(t *testing.T, store *storage.MemoryObjectStore, dir string) int {
	t.Helper()
	keys, err := store.List(context.Background(), storage.DirPrefix(dir)+"/manifest/")
	if err != nil {
		t.Fatal(err)
	}
	return len(keys)
}

func currentVersion(t *testing.T, store *storage.MemoryObjectStore, dir string) string {
	t.Helper()
	b, err := store.Get(context.Background(), storage.CurrentKey(dir))
	if err != nil {
		t.Fatal(err)
	}
	var p storage.CurrentPointer
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	return p.Version
}

func footerOf(cfg DesignConfig) string {
	attrs, _ := cfg["attributes"].(map[string]any)
	s, _ := attrs["footer_copyright"].(string)
	return s
}

// TestD06 is the domain-06 builder entry. G04 covers the themedesign
// acceptance (v11 tests/Feature/ThemeDesign/AdminThemeDesignPublishHttpTest.php
// and ThemeDesignService): publish mode=new on an existing dir is 409, an
// identical re-publish adds no version, rollback writes draft only and takes
// effect only after the next publish, and history is trimmed to 20. Additional
// cases cover the STEPS whitelist, the PB gate, Activate, mode=new clone,
// sanitization and artifact bytes. All data is synthetic.
func TestD06(t *testing.T) {
	t.Run("G04", func(t *testing.T) {
		t.Run("publish_mode_new_existing_dir_conflict_409", testPublishNewExistingDirConflict)
		t.Run("same_config_repeated_publish_no_new_version", testSameConfigRepeatedPublishNoNewVersion)
		t.Run("rollback_writes_draft_only_requires_republish", testRollbackDraftOnlyRequiresRepublish)
		t.Run("history_keeps_20_and_trims", testHistoryKeeps20Trim)
		t.Run("history_timestamp_monotonic_under_fixed_clock", testHistoryTimestampMonotonic)
		t.Run("history_collision_exhausted_returns_error", testHistoryCollisionExhausted)
	})
	t.Run("save_step_whitelist_unknown_rejected", testSaveStepWhitelist)
	t.Run("save_step_attributes_sanitized", testSaveStepAttributesSanitize)
	t.Run("save_step_homepage_unknown_section_rejected", testSaveStepHomepageStrict)
	t.Run("save_step_type_ids_integerizes_numeric_strings", testSaveStepTypeIds)
	t.Run("save_step_auth_modal_merged", testSaveStepAuthModal)
	t.Run("save_step_page_builder_page_step", testSaveStepPageStep)
	t.Run("save_step_homepage_page_form", testSaveStepHomepagePage)
	t.Run("save_step_preset_updates_attributes_and_seed", testSaveStepPreset)
	t.Run("save_step_preset_reset_rebuilds_and_carries_chrome", testSaveStepPresetReset)
	t.Run("save_step_preset_reset_snapshots_previous", testSaveStepPresetResetSnapshot)
	t.Run("save_step_preset_not_wired", testSaveStepPresetNotWired)
	t.Run("pb_gate_non_pb_theme_rejected", testPBGateNegative)
	t.Run("activate_sets_active_and_invalidates", testActivate)
	t.Run("publish_without_draft_rejected", testPublishNoDraft)
	t.Run("publish_mode_new_clones_source_package", testPublishNewClonesSourcePackage)
	t.Run("publish_mode_new_clone_failure_no_partial_state", testPublishNewCloneFailure)
	t.Run("dir_exists_prefix_boundary", testDirExistsPrefixBoundary)
	t.Run("rollback_validation_errors", testRollbackValidation)
	t.Run("publish_failure_no_partial_state", testPublishFailureNoPartialState)
	t.Run("override_css_reads_colors_map", testOverrideCssColorsMap)
	t.Run("override_css_default_indigo", testOverrideCssDefault)
	t.Run("footer_copyright_escapes", testFooterCopyrightEscapes)
	t.Run("global_logo_preserves_case", testGlobalLogoPreservesCase)
	t.Run("global_logo_url_and_path_forms", testGlobalLogoUrlAndPath)
	t.Run("filter_xss_url_branch_no_escape", testFilterXssUrlBranch)
}

// G04: publish mode=new on a dir that already exists returns
// theme_design_dir_exists (409).
func testPublishNewExistingDirConflict(t *testing.T) {
	svc, store := newTestService(t)
	ctx := context.Background()
	const src = "mydir"
	const target = "existing"

	seedDir(t, store, src)
	seedDir(t, store, target)

	if _, err := svc.SaveStep(ctx, src, "attributes", map[string]any{"footer_copyright": "hello"}); err != nil {
		t.Fatalf("SaveStep: %v", err)
	}

	name := "New Theme"
	newDir := target
	_, err := svc.Publish(ctx, src, "new", &newDir, &name, nil)
	if Code(err) != "theme_design_dir_exists" {
		t.Fatalf("Publish mode=new on existing dir: Code(err) = %q, want theme_design_dir_exists", Code(err))
	}
	// The conflict must be rejected before anything is written to the target.
	if _, err := store.Get(ctx, publishedKey(target)); err == nil {
		t.Fatal("published.json written for conflicting target, want none")
	}
}

// G04: republishing the same config produces no new version (the Publisher's
// per-file sha256 idempotency), and the manifest count is unchanged.
func testSameConfigRepeatedPublishNoNewVersion(t *testing.T) {
	svc, store := newTestService(t)
	ctx := context.Background()
	const dir = "mydir"
	seedDir(t, store, dir)

	if _, err := svc.SaveStep(ctx, dir, "attributes", map[string]any{"footer_copyright": "v1"}); err != nil {
		t.Fatalf("SaveStep: %v", err)
	}

	r1, err := svc.Publish(ctx, dir, "normal", nil, nil, nil)
	if err != nil {
		t.Fatalf("first Publish: %v", err)
	}
	if r1.Version == "" {
		t.Fatal("first Publish version = empty, want a new version")
	}
	before := countManifests(t, store, dir)

	r2, err := svc.Publish(ctx, dir, "normal", nil, nil, nil)
	if err != nil {
		t.Fatalf("second Publish: %v", err)
	}
	if r2.Version != "" {
		t.Fatalf("identical re-publish version = %q, want empty (idempotent)", r2.Version)
	}
	if got := countManifests(t, store, dir); got != before {
		t.Fatalf("manifest count changed on identical replay: %d -> %d", before, got)
	}
}

// G04: rollback writes the snapshot back to draft only; published.json and
// current.json stay on the pre-rollback version until the next publish.
func testRollbackDraftOnlyRequiresRepublish(t *testing.T) {
	svc, store := newTestService(t)
	ctx := context.Background()
	const dir = "mydir"
	seedDir(t, store, dir)

	if _, err := svc.SaveStep(ctx, dir, "attributes", map[string]any{"footer_copyright": "v1"}); err != nil {
		t.Fatalf("SaveStep v1: %v", err)
	}
	p1, err := svc.Publish(ctx, dir, "normal", nil, nil, nil)
	if err != nil {
		t.Fatalf("Publish v1: %v", err)
	}
	ts1 := p1.HistoryTS

	if _, err := svc.SaveStep(ctx, dir, "attributes", map[string]any{"footer_copyright": "v2"}); err != nil {
		t.Fatalf("SaveStep v2: %v", err)
	}
	p2, err := svc.Publish(ctx, dir, "normal", nil, nil, nil)
	if err != nil {
		t.Fatalf("Publish v2: %v", err)
	}
	version2 := p2.Version

	rolled, err := svc.Rollback(ctx, dir, ts1)
	if err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if got := footerOf(rolled); got != "v1" {
		t.Fatalf("rollback draft footer = %q, want v1", got)
	}

	// published.json and current.json are untouched by rollback.
	lr, err := svc.Load(ctx, dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := footerOf(lr.Draft); got != "v1" {
		t.Fatalf("draft footer after rollback = %q, want v1", got)
	}
	if got := footerOf(lr.Published); got != "v2" {
		t.Fatalf("published footer after rollback = %q, want v2 (unchanged)", got)
	}
	if got := currentVersion(t, store, dir); got != version2 {
		t.Fatalf("current version after rollback = %q, want %q (unchanged)", got, version2)
	}

	// Re-publish: the rolled-back draft now takes effect.
	p3, err := svc.Publish(ctx, dir, "normal", nil, nil, nil)
	if err != nil {
		t.Fatalf("re-publish after rollback: %v", err)
	}
	if p3.Version == "" || p3.Version == version2 {
		t.Fatalf("re-publish version = %q, want a new distinct version", p3.Version)
	}
	lr2, err := svc.Load(ctx, dir)
	if err != nil {
		t.Fatalf("Load after re-publish: %v", err)
	}
	if got := footerOf(lr2.Published); got != "v1" {
		t.Fatalf("published footer after re-publish = %q, want v1", got)
	}
}

// G04: after 25 publishes the history keeps only the newest 20 (auto-trim).
func testHistoryKeeps20Trim(t *testing.T) {
	svc, store := newTestService(t)
	ctx := context.Background()
	const dir = "mydir"
	seedDir(t, store, dir)

	var tss []string
	for i := 0; i < 25; i++ {
		if _, err := svc.SaveStep(ctx, dir, "attributes", map[string]any{"footer_copyright": fmt.Sprintf("v%d", i)}); err != nil {
			t.Fatalf("SaveStep %d: %v", i, err)
		}
		p, err := svc.Publish(ctx, dir, "normal", nil, nil, nil)
		if err != nil {
			t.Fatalf("Publish %d: %v", i, err)
		}
		tss = append(tss, p.HistoryTS)
	}

	items, err := svc.History(ctx, dir)
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if len(items) != HistoryKeep {
		t.Fatalf("History() length = %d, want %d", len(items), HistoryKeep)
	}
	for i := 1; i < len(items); i++ {
		if items[i-1].Ts <= items[i].Ts {
			t.Fatalf("history not newest-first at %d: %s <= %s", i, items[i-1].Ts, items[i].Ts)
		}
	}

	kept := make(map[string]bool, len(items))
	for _, it := range items {
		kept[it.Ts] = true
	}
	for _, ts := range tss[:5] {
		if kept[ts] {
			t.Fatalf("oldest ts %s still present after trim", ts)
		}
	}
	for _, ts := range tss[5:] {
		if !kept[ts] {
			t.Fatalf("newest ts %s missing after trim", ts)
		}
	}
}

// G04 (regression, review P1): a real clock can return the same millisecond
// across consecutive calls, which previously made writeHistory overwrite
// snapshots and shrink the usable history below 20. The monotonic guard must
// make every publish produce a distinct, strictly-increasing timestamp even
// when the clock is frozen, and trim must still keep exactly HISTORY_KEEP.
func testHistoryTimestampMonotonic(t *testing.T) {
	svc, store := newTestService(t, WithClock(func() time.Time { return fixedBase }))
	ctx := context.Background()
	const dir = "mydir"
	seedDir(t, store, dir)

	var tss []string
	for i := 0; i < 25; i++ {
		if _, err := svc.SaveStep(ctx, dir, "attributes", map[string]any{"footer_copyright": fmt.Sprintf("v%d", i)}); err != nil {
			t.Fatalf("SaveStep %d: %v", i, err)
		}
		p, err := svc.Publish(ctx, dir, "normal", nil, nil, nil)
		if err != nil {
			t.Fatalf("Publish %d: %v", i, err)
		}
		tss = append(tss, p.HistoryTS)
	}

	seen := make(map[string]bool, len(tss))
	for i, ts := range tss {
		if seen[ts] {
			t.Fatalf("duplicate history ts %s at publish %d (same-millisecond collision overwrote)", ts, i)
		}
		seen[ts] = true
	}

	items, err := svc.History(ctx, dir)
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if len(items) != HistoryKeep {
		t.Fatalf("History() length = %d, want %d", len(items), HistoryKeep)
	}
	for i := 1; i < len(items); i++ {
		if items[i-1].Ts <= items[i].Ts {
			t.Fatalf("history not newest-first at %d: %s <= %s", i, items[i-1].Ts, items[i].Ts)
		}
	}
}

// writeHistory on a fresh Service over a persisted store whose clock yields an
// already-used timestamp must retry, and when the retry budget is exhausted it
// must return ErrHistoryCollision instead of overwriting an existing snapshot.
func testHistoryCollisionExhausted(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	ps := storage.New(store)
	svc := New(store, PublisherFunc(ps.RebuildPageBuilderTheme), WithClock(func() time.Time { return fixedBase }))
	ctx := context.Background()
	const dir = "mydir"
	seedDir(t, store, dir)

	base := historyTimestamp(fixedBase)
	n, err := strconv.ParseInt(base, 10, 64)
	if err != nil {
		t.Fatalf("parse base ts: %v", err)
	}
	for i := 0; i <= maxHistoryCollisionRetries; i++ {
		ts := fmt.Sprintf("%017d", n+int64(i))
		if err := store.Put(ctx, designHistoryKey(dir, ts), []byte(`{"theme":"mydir"}`)); err != nil {
			t.Fatalf("seed history %d: %v", i, err)
		}
	}

	if _, err := svc.writeHistory(ctx, dir, DesignConfig{"theme": "mydir"}); !errors.Is(err, ErrHistoryCollision) {
		t.Fatalf("writeHistory err = %v, want ErrHistoryCollision", err)
	}
}

// SaveStep rejects a step outside the STEPS whitelist with validation_failed.
func testSaveStepWhitelist(t *testing.T) {
	svc, store := newTestService(t)
	ctx := context.Background()
	const dir = "mydir"
	seedDir(t, store, dir)

	_, err := svc.SaveStep(ctx, dir, "bogus", map[string]any{})
	if Code(err) != "validation_failed" {
		t.Fatalf("unknown step Code(err) = %q, want validation_failed", Code(err))
	}
}

// SaveStep attributes sanitizes: valid colors kept, invalid colors and
// out-of-range font size dropped, footer_copyright stripped of tags.
func testSaveStepAttributesSanitize(t *testing.T) {
	svc, store := newTestService(t)
	ctx := context.Background()
	const dir = "mydir"
	seedDir(t, store, dir)

	cfg, err := svc.SaveStep(ctx, dir, "attributes", map[string]any{
		"colors":           map[string]any{"accent": "#ff0000", "bg": "not-a-color"},
		"font_size":        float64(99),
		"footer_copyright": "<script>alert(1)</script>hello",
	})
	if err != nil {
		t.Fatalf("SaveStep attributes: %v", err)
	}
	attrs := cfg["attributes"].(map[string]any)
	colors := attrs["colors"].(map[string]string)
	if colors["accent"] != "#ff0000" {
		t.Fatalf("colors.accent = %q, want #ff0000", colors["accent"])
	}
	// Invalid color values are dropped and replaced by the scheme default
	// (v11 array_merge(presets[default], validColors)).
	if colors["bg"] != "#f4f6f9" {
		t.Fatalf("colors.bg = %q, want default #f4f6f9 (invalid value dropped)", colors["bg"])
	}
	// Out-of-range font_size is rejected and keeps the default (16).
	if got := phpInt(attrs["font_size"]); got != fontSizeDef {
		t.Fatalf("font_size = %d, want default %d (out-of-range rejected)", got, fontSizeDef)
	}
	if got := attrs["footer_copyright"].(string); strings.Contains(got, "script") {
		t.Fatalf("footer_copyright not stripped: %q", got)
	}
}

// SaveStep type_ids integerizes numeric strings (v11 (int) cast) and dedupes.
func testSaveStepTypeIds(t *testing.T) {
	svc, store := newTestService(t)
	ctx := context.Background()
	const dir = "mydir"
	seedDir(t, store, dir)

	cfg, err := svc.SaveStep(ctx, dir, "navbar", map[string]any{
		"type_ids": []any{"3", 2.9, -1, 0, "x", 5, "5"},
	})
	if err != nil {
		t.Fatalf("SaveStep navbar: %v", err)
	}
	nav := cfg["navbar"].(map[string]any)
	ids := nav["type_ids"].([]int64)
	want := []int64{3, 2, 5}
	if len(ids) != len(want) {
		t.Fatalf("type_ids = %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("type_ids = %v, want %v", ids, want)
		}
	}
}

// SaveStep auth_modal merges kit defaults with the submission (self-contained
// PageBuilderAuthModalConfig::merge).
func testSaveStepAuthModal(t *testing.T) {
	svc, store := newTestService(t)
	ctx := context.Background()
	const dir = "mydir"
	seedDir(t, store, dir)

	cfg, err := svc.SaveStep(ctx, dir, "auth_modal", map[string]any{
		"login": map[string]any{
			"welcome":    "<b>Hi</b> & welcome",
			"hero_image": "/assets/logo a.png",
		},
	})
	if err != nil {
		t.Fatalf("SaveStep auth_modal: %v", err)
	}
	am, _ := cfg["auth_modal"].(map[string]any)
	login, _ := am["login"].(map[string]any)
	if login["welcome"] != "Hi &amp; welcome" {
		t.Fatalf("auth_modal login.welcome = %q, want %q", login["welcome"], "Hi &amp; welcome")
	}
	if login["hero_image"] != "/assets/logoa.png" {
		t.Fatalf("auth_modal login.hero_image = %q, want %q", login["hero_image"], "/assets/logoa.png")
	}
	fp, _ := am["findpass"].(map[string]any)
	if fp["welcome"] != "找回密码" {
		t.Fatalf("auth_modal findpass.welcome = %q, want default %q", fp["welcome"], "找回密码")
	}
}

// SaveStep page sanitizes a PB page document into config.pages[route] (v11
// sanitizePageStep). The route defaults to index/index when absent.
func testSaveStepPageStep(t *testing.T) {
	svc, store := newTestService(t)
	ctx := context.Background()
	const dir = "mydir"
	seedDir(t, store, dir)

	cfg, err := svc.SaveStep(ctx, dir, "page", map[string]any{
		"route": "vod/detail",
		"page": map[string]any{
			"regions": map[string]any{
				"content": []any{map[string]any{"component": "vod_detail", "props": map[string]any{"show_intro": true}}},
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveStep page: %v", err)
	}
	pages, _ := cfg["pages"].(map[string]any)
	page, ok := pages["vod/detail"].(map[string]any)
	if !ok {
		t.Fatalf("pages[vod/detail] missing: %v", cfg["pages"])
	}
	if got := scalarString(page["page_type"]); got != "detail" {
		t.Fatalf("page_type = %q, want detail", got)
	}
	regions, _ := page["regions"].(map[string]any)
	content, _ := regions["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("content blocks = %d, want 1 (unknown components dropped, known kept)", len(content))
	}
}

// SaveStep homepage with a `page` payload sanitizes the PB homepage and writes
// both config.homepage and config.pages["index/index"] (v11 homepage page form).
func testSaveStepHomepagePage(t *testing.T) {
	svc, store := newTestService(t)
	ctx := context.Background()
	const dir = "mydir"
	seedDir(t, store, dir)

	cfg, err := svc.SaveStep(ctx, dir, "homepage", map[string]any{
		"page": map[string]any{
			"regions": map[string]any{
				"hero": []any{map[string]any{"component": "header_decor", "props": map[string]any{}}},
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveStep homepage page: %v", err)
	}
	home, _ := cfg["homepage"].(map[string]any)
	if _, ok := home["page"].(map[string]any); !ok {
		t.Fatalf("homepage.page missing: %v", home)
	}
	pages, _ := cfg["pages"].(map[string]any)
	if _, ok := pages["index/index"].(map[string]any); !ok {
		t.Fatalf("pages[index/index] missing: %v", cfg["pages"])
	}
}

// SaveStep preset writes the preset id / shell mode onto attributes, optionally
// applies the preset homepage seed, and materializes the shell overlay.
func testSaveStepPreset(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	ps := storage.New(store)
	clock := &seqClock{t: fixedBase}
	applier := &recordingPresetApplier{}
	svc := New(store, PublisherFunc(ps.RebuildPageBuilderTheme),
		WithClock(clock.now), WithPresetApplier(applier))
	ctx := context.Background()
	const dir = "mydir"
	seedDir(t, store, dir)

	cfg, err := svc.SaveStep(ctx, dir, "preset", map[string]any{
		"preset_id":     "preset-np2",
		"keep_homepage": false,
	})
	if err != nil {
		t.Fatalf("SaveStep preset: %v", err)
	}
	attrs, _ := cfg["attributes"].(map[string]any)
	if got := scalarString(attrs["preset_id"]); got != "preset-np2" {
		t.Fatalf("attributes.preset_id = %q, want preset-np2", got)
	}
	if got := scalarString(attrs["pb_shell"]); got != "thin" {
		t.Fatalf("attributes.pb_shell = %q, want thin", got)
	}
	// preset-np2's default scheme is midnight; the colour scheme follows it.
	if got := scalarString(attrs["color_scheme"]); got != "midnight" {
		t.Fatalf("attributes.color_scheme = %q, want midnight", got)
	}
	// keep_homepage=false applies the preset homepage seed (pages populated).
	if _, ok := cfg["pages"].(map[string]any); !ok {
		t.Fatalf("pages missing after preset seed: %v", cfg)
	}
	if len(applier.shells) != 1 || applier.shells[0] != "preset-np2" {
		t.Fatalf("ApplyShellToPackage calls = %v, want [preset-np2]", applier.shells)
	}
}

// SaveStep preset_reset rebuilds the page tree from the preset scaffold while
// carrying over the site chrome (attributes/navbar/footer/meta/auth_modal).
func testSaveStepPresetReset(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	ps := storage.New(store)
	clock := &seqClock{t: fixedBase}
	applier := &recordingPresetApplier{}
	svc := New(store, PublisherFunc(ps.RebuildPageBuilderTheme),
		WithClock(clock.now), WithPresetApplier(applier))
	ctx := context.Background()
	const dir = "mydir"
	seedDir(t, store, dir)

	// Seed site chrome first.
	if _, err := svc.SaveStep(ctx, dir, "attributes", map[string]any{"footer_copyright": "© My Site"}); err != nil {
		t.Fatalf("seed attributes: %v", err)
	}
	if _, err := svc.SaveStep(ctx, dir, "navbar", map[string]any{
		"links": []any{map[string]any{"text": "首页", "url": "/"}},
	}); err != nil {
		t.Fatalf("seed navbar: %v", err)
	}

	cfg, err := svc.SaveStep(ctx, dir, "preset_reset", map[string]any{
		"preset_id": "preset-sidebar",
	})
	if err != nil {
		t.Fatalf("SaveStep preset_reset: %v", err)
	}
	// Page tree rebuilt.
	pages, _ := cfg["pages"].(map[string]any)
	if len(pages) == 0 {
		t.Fatalf("pages empty after preset_reset: %v", cfg)
	}
	// Chrome carried over.
	attrs, _ := cfg["attributes"].(map[string]any)
	if got := scalarString(attrs["footer_copyright"]); got != "© My Site" {
		t.Fatalf("carried-over footer_copyright = %q, want %q", got, "© My Site")
	}
	if got := scalarString(attrs["preset_id"]); got != "preset-sidebar" {
		t.Fatalf("attributes.preset_id = %q, want preset-sidebar", got)
	}
	// auth_modal defaulted.
	if _, ok := cfg["auth_modal"].(map[string]any); !ok {
		t.Fatalf("auth_modal missing after preset_reset: %v", cfg)
	}
	// Package rebase materialized.
	if len(applier.rebases) != 1 || applier.rebases[0] != "preset-sidebar" {
		t.Fatalf("RebasePackageToSkeleton calls = %v, want [preset-sidebar]", applier.rebases)
	}
}

// SaveStep preset_reset snapshots the previous draft into history before
// rebuilding (v11 writeHistory($previous)).
func testSaveStepPresetResetSnapshot(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	ps := storage.New(store)
	clock := &seqClock{t: fixedBase}
	applier := &recordingPresetApplier{}
	svc := New(store, PublisherFunc(ps.RebuildPageBuilderTheme),
		WithClock(clock.now), WithPresetApplier(applier))
	ctx := context.Background()
	const dir = "mydir"
	seedDir(t, store, dir)

	if _, err := svc.SaveStep(ctx, dir, "attributes", map[string]any{"footer_copyright": "v1"}); err != nil {
		t.Fatalf("seed attributes: %v", err)
	}
	if _, err := svc.SaveStep(ctx, dir, "preset_reset", map[string]any{"preset_id": "preset-clean"}); err != nil {
		t.Fatalf("SaveStep preset_reset: %v", err)
	}

	items, err := svc.History(ctx, dir)
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("history length = %d, want 1 (the pre-reset draft snapshot)", len(items))
	}
	// The snapshot carries the pre-reset footer.
	b, err := store.Get(ctx, designHistoryKey(dir, items[0].Ts))
	if err != nil {
		t.Fatalf("read history snapshot: %v", err)
	}
	var snap DesignConfig
	if err := json.Unmarshal(b, &snap); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	if got := footerOf(snap); got != "v1" {
		t.Fatalf("snapshot footer = %q, want v1", got)
	}
}

// SaveStep preset without a PresetApplier writes the draft state but surfaces
// ErrPresetApplierNotWired rather than a silent skip of the package write.
func testSaveStepPresetNotWired(t *testing.T) {
	svc, store := newTestService(t)
	ctx := context.Background()
	const dir = "mydir"
	seedDir(t, store, dir)

	_, err := svc.SaveStep(ctx, dir, "preset", map[string]any{"preset_id": "preset-sidebar"})
	if !errors.Is(err, ErrPresetApplierNotWired) {
		t.Fatalf("preset without applier err = %v, want ErrPresetApplierNotWired", err)
	}
	// The draft state was still written (config mutation is the primary effect).
	if _, err := store.Get(ctx, draftKey(dir)); err != nil {
		t.Fatalf("draft.json not written despite preset config mutation: %v", err)
	}
}

// SaveStep homepage rejects an unknown section key (strict, not silent).
func testSaveStepHomepageStrict(t *testing.T) {
	svc, store := newTestService(t)
	ctx := context.Background()
	const dir = "mydir"
	seedDir(t, store, dir)

	_, err := svc.SaveStep(ctx, dir, "homepage", map[string]any{
		"sections": []any{map[string]any{"key": "unknown_section"}},
	})
	if Code(err) != "validation_failed" {
		t.Fatalf("homepage unknown section Code(err) = %q, want validation_failed", Code(err))
	}
}

// SaveStep on a non-PB theme is rejected with the PB-theme gate error.
func testPBGateNegative(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	ps := storage.New(store)
	clock := &seqClock{t: fixedBase}
	svc := New(store, PublisherFunc(ps.RebuildPageBuilderTheme), WithClock(clock.now), WithPBThemeChecker(fixedPBTheme{ok: false}))
	ctx := context.Background()
	const dir = "mydir"
	seedDir(t, store, dir)

	_, err := svc.SaveStep(ctx, dir, "attributes", map[string]any{})
	if Code(err) != "theme_design_requires_pb_theme" {
		t.Fatalf("non-PB SaveStep Code(err) = %q, want theme_design_requires_pb_theme", Code(err))
	}
}

// Activate sets template.active and invalidates the default-site page cache.
func testActivate(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	ps := storage.New(store)
	act := &recordingActivate{}
	inv := &recordingInvalidator{}
	clock := &seqClock{t: fixedBase}
	svc := New(store, PublisherFunc(ps.RebuildPageBuilderTheme), WithClock(clock.now), WithActivateStore(act), WithCacheInvalidator(inv))
	ctx := context.Background()
	const dir = "mydir"
	seedDir(t, store, dir)

	res, err := svc.Activate(ctx, dir)
	if err != nil {
		t.Fatalf("Activate: %v", err)
	}
	if res.Dir != dir || !res.Active {
		t.Fatalf("Activate result = %+v, want {dir:%s active:true}", res, dir)
	}
	if len(act.dirs) != 1 || act.dirs[0] != dir {
		t.Fatalf("SetActiveTemplate dirs = %v, want [%s]", act.dirs, dir)
	}
	if inv.calls != 1 {
		t.Fatalf("InvalidateDefaultSite calls = %d, want 1", inv.calls)
	}
}

// Publish on a dir with no draft is rejected with theme_design_no_draft.
func testPublishNoDraft(t *testing.T) {
	svc, store := newTestService(t)
	ctx := context.Background()
	const dir = "mydir"
	seedDir(t, store, dir)

	_, err := svc.Publish(ctx, dir, "normal", nil, nil, nil)
	if Code(err) != "theme_design_no_draft" {
		t.Fatalf("no-draft publish Code(err) = %q, want theme_design_no_draft", Code(err))
	}
}

// mode=new clones the source package's current-version files into the target
// and overlays the design artifacts + info.ini (v11 publishFiles clone).
func testPublishNewClonesSourcePackage(t *testing.T) {
	svc, store := newTestService(t)
	ctx := context.Background()
	const src = "mydir"
	const target = "newtheme"

	seedPublishedVersion(t, store, src, map[string]string{
		"index.twig":    "<h1>hello</h1>",
		"asset/app.css": "body{color:red}",
	})

	if _, err := svc.SaveStep(ctx, src, "attributes", map[string]any{"footer_copyright": "hello"}); err != nil {
		t.Fatalf("SaveStep: %v", err)
	}

	name := "New Theme"
	newDir := target
	res, err := svc.Publish(ctx, src, "new", &newDir, &name, nil)
	if err != nil {
		t.Fatalf("mode=new publish: %v", err)
	}
	if res.Version == "" {
		t.Fatal("mode=new publish version = empty, want a new version")
	}

	// The target carries the cloned source files...
	if b, err := store.Get(ctx, storage.FileKey(target, res.Version, "index.twig")); err != nil || string(b) != "<h1>hello</h1>" {
		t.Fatalf("cloned index.twig = %q, err %v, want %q", b, err, "<h1>hello</h1>")
	}
	if b, err := store.Get(ctx, storage.FileKey(target, res.Version, "asset/app.css")); err != nil || string(b) != "body{color:red}" {
		t.Fatalf("cloned asset/app.css = %q, err %v, want %q", b, err, "body{color:red}")
	}
	// ...and the overlay artifacts + info.ini.
	for _, rel := range []string{cssPath, jsonPath, "info.ini"} {
		if _, err := store.Get(ctx, storage.FileKey(target, res.Version, rel)); err != nil {
			t.Fatalf("overlay %s missing in cloned target: %v", rel, err)
		}
	}
	// current.json points at the new version.
	if got := currentVersion(t, store, target); got != res.Version {
		t.Fatalf("target current version = %q, want %q", got, res.Version)
	}
	// The source package is untouched (still its own current version).
	srcV, err := storage.New(store).CurrentVersion(ctx, src)
	if err != nil || srcV == "" || srcV == res.Version {
		t.Fatalf("source current version = %q (err %v), want unchanged", srcV, err)
	}
}

// Fault injection: when the mode=new clone fails, no target design state is
// written.
func testPublishNewCloneFailure(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	ps := storage.New(store)
	clock := &seqClock{t: fixedBase}
	fc := failingCloner{err: errors.New("injected clone failure")}
	svc := New(store, PublisherFunc(ps.RebuildPageBuilderTheme), WithClock(clock.now), WithCloner(fc))
	ctx := context.Background()
	const src = "mydir"
	const target = "newtheme"
	seedDir(t, store, src)

	if _, err := svc.SaveStep(ctx, src, "attributes", map[string]any{"footer_copyright": "v1"}); err != nil {
		t.Fatalf("SaveStep: %v", err)
	}
	name := "New Theme"
	newDir := target
	if _, err := svc.Publish(ctx, src, "new", &newDir, &name, nil); err == nil {
		t.Fatal("mode=new publish with failing cloner: err = nil, want injected failure")
	}
	if _, err := store.Get(ctx, publishedKey(target)); err == nil {
		t.Fatal("published.json written despite clone failure")
	}
	if keys, _ := store.List(ctx, designHistoryPrefix(target)); len(keys) > 0 {
		t.Fatalf("history written despite clone failure: %v", keys)
	}
}

// Dir existence uses a "/" boundary: a sibling dir "foobar" must not make
// "foo" appear to exist (nor make mode=new mis-report a 409).
func testDirExistsPrefixBoundary(t *testing.T) {
	svc, store := newTestService(t)
	ctx := context.Background()
	seedDir(t, store, "foobar")

	if _, err := svc.Load(ctx, "foo"); Code(err) != "template_invalid" {
		t.Fatalf("Load(foo) Code = %q, want template_invalid", Code(err))
	}
	// mode=new into "foo" must not 409 even though "foobar" exists.
	if _, err := svc.SaveStep(ctx, "foobar", "attributes", map[string]any{"footer_copyright": "x"}); err != nil {
		t.Fatalf("SaveStep(foobar): %v", err)
	}
	name := "Foo"
	newDir := "foo"
	_, err := svc.Publish(ctx, "foobar", "new", &newDir, &name, nil)
	if err != nil {
		t.Fatalf("mode=new into distinct prefix dir: err = %v, want success", err)
	}
}

// Rollback validates the timestamp shape (17 digits) and existence.
func testRollbackValidation(t *testing.T) {
	svc, store := newTestService(t)
	ctx := context.Background()
	const dir = "mydir"
	seedDir(t, store, dir)

	if _, err := svc.Rollback(ctx, dir, "123"); Code(err) != "validation_failed" {
		t.Fatalf("short ts Code(err) = %q, want validation_failed", Code(err))
	}
	if _, err := svc.Rollback(ctx, dir, "20261215203905000"); Code(err) != "not_found" {
		t.Fatalf("unknown ts Code(err) = %q, want not_found", Code(err))
	}
}

// Fault injection: when the version write fails, Publish must surface the error
// and leave no partial state — no published.json, no history snapshot, and the
// draft.json is unchanged (the design blobs are written only after a successful
// version write).
func testPublishFailureNoPartialState(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	clock := &seqClock{t: fixedBase}
	fp := failingPublisher{err: errors.New("injected publisher failure")}
	svc := New(store, fp, WithClock(clock.now))
	ctx := context.Background()
	const dir = "mydir"
	seedDir(t, store, dir)

	if _, err := svc.SaveStep(ctx, dir, "attributes", map[string]any{"footer_copyright": "v1"}); err != nil {
		t.Fatalf("SaveStep: %v", err)
	}
	draftBefore, err := store.Get(ctx, draftKey(dir))
	if err != nil {
		t.Fatalf("read draft before: %v", err)
	}

	if _, err := svc.Publish(ctx, dir, "normal", nil, nil, nil); err == nil {
		t.Fatal("Publish with failing publisher: err = nil, want injected failure")
	}

	if _, err := store.Get(ctx, publishedKey(dir)); err == nil {
		t.Fatal("published.json written despite publisher failure")
	}
	if keys, _ := store.List(ctx, designHistoryPrefix(dir)); len(keys) > 0 {
		t.Fatalf("history written despite publisher failure: %v", keys)
	}
	draftAfter, err := store.Get(ctx, draftKey(dir))
	if err != nil {
		t.Fatalf("read draft after: %v", err)
	}
	if string(draftBefore) != string(draftAfter) {
		t.Fatal("draft.json changed despite publisher failure")
	}
}

// buildOverrideCss reads the color scheme from attributes.colors (not the
// top-level attributes) and derives the accent hover via the v11 formula.
func testOverrideCssColorsMap(t *testing.T) {
	css := buildOverrideCss(DesignConfig{"attributes": map[string]any{
		"colors":      map[string]any{"accent": "#112233", "bg": "#000000"},
		"font_family": "Georgia,'Noto Serif SC', serif",
		"font_size":   float64(18),
	}})
	for _, want := range []string{
		"--c-accent:#112233;",
		"--c-accent-hover:#2e3d4b;",
		"--c-accent-soft:rgba(17, 34, 51, 0.12);",
		"--c-bg:#000000;",
		"html{font-size:18px}",
	} {
		if !strings.Contains(css, want) {
			t.Fatalf("css missing %q in:\n%s", want, css)
		}
	}
}

// buildOverrideCss on an empty config matches the indigo default byte-for-byte.
func testOverrideCssDefault(t *testing.T) {
	css := buildOverrideCss(DesignConfig{})
	const want = ":root{--c-accent:#4f46e5;--c-accent-ink:#ffffff;" +
		"--c-accent-hover:#645ce8;--c-accent-soft:rgba(79, 70, 229, 0.12);--c-accent-tint:rgba(79, 70, 229, 0.28);" +
		"--c-accent-glow:rgba(79, 70, 229, 0.25);--c-accent-border:rgba(79, 70, 229, 0.18);" +
		"--c-accent-border-strong:rgba(79, 70, 229, 0.35);--c-accent-focus-ring:rgba(79, 70, 229, 0.55);" +
		"--c-bg:#f4f6f9;--c-surface:#ffffff;--c-surface-2:#eef1f6;--c-text:#1a1d23;--c-text-muted:#6b7280;--c-border:#e5e8ee;" +
		"--font-base:Inter, 'Noto Sans SC', system-ui, sans-serif;--font-head:Inter, 'Noto Sans SC', system-ui, sans-serif;}\n" +
		"html{font-size:16px}\n" +
		".bstem{--c-accent:#4f46e5;--c-accent-ink:#ffffff;" +
		"--c-accent-hover:#645ce8;--c-accent-soft:rgba(79, 70, 229, 0.12);--c-accent-tint:rgba(79, 70, 229, 0.28);" +
		"--c-accent-glow:rgba(79, 70, 229, 0.25);--c-accent-border:rgba(79, 70, 229, 0.18);" +
		"--c-accent-border-strong:rgba(79, 70, 229, 0.35);--c-accent-focus-ring:rgba(79, 70, 229, 0.55);}\n"
	if css != want {
		t.Fatalf("default css mismatch:\n got: %q\nwant: %q", css, want)
	}
}

// footer_copyright runs GbookText::filterXss: strip_tags then htmlspecialchars
// with ENT_QUOTES.
func testFooterCopyrightEscapes(t *testing.T) {
	got := sanitizeFooterCopyright(`" onmouseover=alert(1) <b>x</b> & y`)
	want := `&quot; onmouseover=alert(1) x &amp; y`
	if got != want {
		t.Fatalf("sanitizeFooterCopyright = %q, want %q", got, want)
	}
}

// sanitizeGlobalLogo preserves the original case of the kept path characters
// (v11 `/[^a-z0-9_\/.\-]/i` keeps uppercase rather than lowercasing it).
func testGlobalLogoPreservesCase(t *testing.T) {
	got := sanitizeGlobalLogo("Upload/Logo.PNG")
	if got != "Upload/Logo.PNG" {
		t.Fatalf("sanitizeGlobalLogo = %q, want %q", got, "Upload/Logo.PNG")
	}
}

// sanitizeGlobalLogo URL / path / charset branches match v11 byte-for-byte.
func testGlobalLogoUrlAndPath(t *testing.T) {
	cases := []struct{ in, want string }{
		{"https://cdn.example.com/a/logo.png", "https://cdn.example.com/a/logo.png"},
		{"//cdn.example.com/logo.png", "//cdn.example.com/logo.png"},
		{"/upload/logo.png", "/upload/logo.png"},
		{"./logo.png", "./logo.png"},
		{"a b<script>.png", "ab.png"},
		{"  /a.png \n", "/a.png"},
	}
	for _, c := range cases {
		if got := sanitizeGlobalLogo(c.in); got != c.want {
			t.Fatalf("sanitizeGlobalLogo(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// filterXss URL-form text is only strip_tags-ed, never HTML-escaped, so `&` in a
// link URL survives (v11 GbookText::filterXss URL branch).
func testFilterXssUrlBranch(t *testing.T) {
	got := filterXss("https://a.example/x?a=1&b=2")
	if got != "https://a.example/x?a=1&b=2" {
		t.Fatalf("filterXss(url) = %q, want unescaped %q", got, "https://a.example/x?a=1&b=2")
	}
}
