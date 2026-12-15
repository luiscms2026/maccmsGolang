package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func ctx() context.Context { return context.Background() }

// builtinHooks is the set of hook names the seven built-in plugins declare; the
// test whitelist accepts exactly these (plus the rest of v11's hook points,
// which the built-in plugins do not use). It is a synthetic stand-in for the
// D07 hooks package, not the canonical whitelist.
func builtinHooks() map[string]bool {
	return map[string]bool{
		"admin.login_page.data": true,
		"vod.before_save":       true,
		"vod.after_save":        true,
		"vod.detail_output":     true,
		"user.after_register":   true,
		"order.after_pay":       true,
		"sse.before_publish":    true,
	}
}

type recordingMigrator struct {
	upCalls   []string
	downCalls []string
	upErr     error
	downErr   error
}

func (r *recordingMigrator) MigrateUp(_ context.Context, p *Plugin) error {
	r.upCalls = append(r.upCalls, p.Slug)
	return r.upErr
}

func (r *recordingMigrator) MigrateDown(_ context.Context, p *Plugin) error {
	r.downCalls = append(r.downCalls, p.Slug)
	return r.downErr
}

type recordingConfigDeleter struct {
	scopes []string
}

func (r *recordingConfigDeleter) DeleteScope(_ context.Context, scope string) error {
	r.scopes = append(r.scopes, scope)
	return nil
}

type fakeHookValidator struct{ known map[string]bool }

func (v fakeHookValidator) Validate(hooks []string) error {
	for _, h := range hooks {
		if !v.known[h] {
			return fmt.Errorf("unknown hook %q", h)
		}
	}
	return nil
}

type recordingRouteValidator struct {
	calls []string
	err   error
}

func (v *recordingRouteValidator) Validate(_ context.Context, slug string, _ *Plugin) error {
	v.calls = append(v.calls, slug)
	return v.err
}

type recordingLifecycle struct {
	afterEnable     []string
	beforeUninstall []string
	beforeErr       error
	afterErr        error
}

func (l *recordingLifecycle) AfterEnable(context.Context) error {
	l.afterEnable = append(l.afterEnable, "after_enable")
	return l.afterErr
}

func (l *recordingLifecycle) BeforeUninstall(_ context.Context, dropData bool) error {
	l.beforeUninstall = append(l.beforeUninstall, fmt.Sprintf("before_uninstall drop=%v", dropData))
	return l.beforeErr
}

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time {
	c.t = c.t.Add(time.Second)
	return c.t
}

type harness struct {
	manager  *Manager
	store    *MemoryStore
	migrator *recordingMigrator
	configs  *recordingConfigDeleter
	routes   *recordingRouteValidator
	clock    *fakeClock
}

func newHarness(registry *Registry) *harness {
	if registry == nil {
		registry = Builtin()
	}
	store := NewMemoryStore()
	migrator := &recordingMigrator{}
	configs := &recordingConfigDeleter{}
	routes := &recordingRouteValidator{}
	clock := &fakeClock{t: time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC)}
	m := New(registry, store,
		WithHookValidator(fakeHookValidator{known: builtinHooks()}),
		WithMigrator(migrator),
		WithConfigDeleter(configs),
		WithRouteValidator(routes),
		WithNow(clock.now),
	)
	return &harness{manager: m, store: store, migrator: migrator, configs: configs, routes: routes, clock: clock}
}

func (h *harness) row(t *testing.T, slug string) *Row {
	t.Helper()
	row, err := h.store.FindBySlug(ctx(), slug)
	if err != nil {
		t.Fatalf("FindBySlug(%q): %v", slug, err)
	}
	return row
}

func TestBuiltinRegistersSevenPlugins(t *testing.T) {
	reg := Builtin()
	want := []string{"socialws", "adminloginbg", "aicontent", "mpt", "aivideo", "kanjutheme", "lulutheme"}
	got := reg.Slugs()
	if len(got) != len(want) {
		t.Fatalf("Slugs() = %v, want %d slugs %v", got, len(want), want)
	}
	for i, slug := range want {
		if got[i] != slug {
			t.Fatalf("Slugs()[%d] = %q, want %q", i, got[i], slug)
		}
		p, ok := reg.Get(slug)
		if !ok {
			t.Fatalf("Get(%q) not found", slug)
		}
		if p.Slug != slug || p.Name == "" || p.Version == "" || p.Author == "" {
			t.Fatalf("Get(%q) returned incomplete meta: %+v", slug, p)
		}
	}
	// The three fixtures must be excluded (B04/A: only the seven business plugins).
	for _, fixture := range []string{"demo", "demo-second", "demo-bad-hook"} {
		if reg.Has(fixture) {
			t.Fatalf("fixture %q must not be registered", fixture)
		}
	}
}

func TestInstallTransitionsToInstalled(t *testing.T) {
	h := newHarness(nil)
	meta, err := h.manager.Install(ctx(), "socialws")
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if meta.Status != StatusInstalled {
		t.Fatalf("status = %v, want installed", meta.Status)
	}
	row := h.row(t, "socialws")
	if row.Status != StatusInstalled {
		t.Fatalf("row status = %v, want installed", row.Status)
	}
	if row.HooksJSON != `["sse.before_publish"]` {
		t.Fatalf("HooksJSON = %q, want %q", row.HooksJSON, `["sse.before_publish"]`)
	}
	if row.InstalledAt == nil || row.UpdatedAt == nil {
		t.Fatalf("installed_at/updated_at must be stamped, got %v/%v", row.InstalledAt, row.UpdatedAt)
	}
	if len(h.migrator.upCalls) != 1 || h.migrator.upCalls[0] != "socialws" {
		t.Fatalf("MigrateUp calls = %v, want [socialws]", h.migrator.upCalls)
	}
}

func TestInstallUnknownSlug(t *testing.T) {
	h := newHarness(nil)
	_, err := h.manager.Install(ctx(), "does-not-exist")
	if !errors.Is(err, ErrUnknownPlugin) {
		t.Fatalf("expected ErrUnknownPlugin, got %v", err)
	}
	if Code(err) != CodeNotFound {
		t.Fatalf("code = %q, want %q", Code(err), CodeNotFound)
	}
}

func TestInstallUnknownHookWritesNothing(t *testing.T) {
	reg := NewRegistry(&Plugin{
		Slug: "badhook", Name: "Bad", Version: "1.0.0", Author: "x",
		Hooks:          []string{"not.a.real.hook"},
		MigrationsPath: "plugin/badhook/migrations",
	})
	h := newHarness(reg)
	_, err := h.manager.Install(ctx(), "badhook")
	if !errors.Is(err, ErrUnknownHook) {
		t.Fatalf("expected ErrUnknownHook, got %v", err)
	}
	if Code(err) != CodeUnknownHook {
		t.Fatalf("code = %q, want %q", Code(err), CodeUnknownHook)
	}
	if h.row(t, "badhook") != nil {
		t.Fatalf("unknown hook must not write a plugin row")
	}
	if len(h.migrator.upCalls) != 0 {
		t.Fatalf("unknown hook must not run migrations, got %v", h.migrator.upCalls)
	}
}

func TestInstallAlreadyInstalled(t *testing.T) {
	h := newHarness(nil)
	if _, err := h.manager.Install(ctx(), "aicontent"); err != nil {
		t.Fatalf("first Install: %v", err)
	}
	_, err := h.manager.Install(ctx(), "aicontent")
	if !errors.Is(err, ErrAlreadyInstalled) {
		t.Fatalf("expected ErrAlreadyInstalled, got %v", err)
	}
	if Code(err) != CodeAlreadyInstalled {
		t.Fatalf("code = %q, want %q", Code(err), CodeAlreadyInstalled)
	}
}

func TestInstallReinstallPreservesInstalledAt(t *testing.T) {
	h := newHarness(nil)
	if _, err := h.manager.Install(ctx(), "mpt"); err != nil {
		t.Fatalf("Install: %v", err)
	}
	first := h.row(t, "mpt")
	if _, err := h.manager.Uninstall(ctx(), "mpt", false); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if _, err := h.manager.Install(ctx(), "mpt"); err != nil {
		t.Fatalf("reinstall: %v", err)
	}
	again := h.row(t, "mpt")
	if again.InstalledAt == nil || first.InstalledAt == nil || !again.InstalledAt.Equal(*first.InstalledAt) {
		t.Fatalf("reinstall must preserve installed_at: first=%v again=%v", first.InstalledAt, again.InstalledAt)
	}
}

func TestEnableLegalTransition(t *testing.T) {
	h := newHarness(nil)
	if _, err := h.manager.Install(ctx(), "adminloginbg"); err != nil {
		t.Fatalf("Install: %v", err)
	}
	meta, err := h.manager.Enable(ctx(), "adminloginbg")
	if err != nil {
		t.Fatalf("Enable: %v", err)
	}
	if meta.Status != StatusEnabled {
		t.Fatalf("status = %v, want enabled", meta.Status)
	}
	if len(h.routes.calls) != 1 || h.routes.calls[0] != "adminloginbg" {
		t.Fatalf("route validate calls = %v, want [adminloginbg]", h.routes.calls)
	}
}

func TestEnableNotInstalled(t *testing.T) {
	h := newHarness(nil)
	_, err := h.manager.Enable(ctx(), "aivideo")
	if !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("expected ErrNotInstalled, got %v", err)
	}
	if Code(err) != CodeNotInstalled {
		t.Fatalf("code = %q, want %q", Code(err), CodeNotInstalled)
	}
}

func TestEnableRouteFailureLeavesStatusUnchanged(t *testing.T) {
	h := newHarness(nil)
	if _, err := h.manager.Install(ctx(), "kanjutheme"); err != nil {
		t.Fatalf("Install: %v", err)
	}
	h.routes.err = errors.New("plugin_route_conflict")
	_, err := h.manager.Enable(ctx(), "kanjutheme")
	if err == nil {
		t.Fatalf("expected route validation error")
	}
	if got := h.row(t, "kanjutheme").Status; got != StatusInstalled {
		t.Fatalf("route failure must leave status unchanged: got %v, want installed", got)
	}
}

func TestDisableLegalTransition(t *testing.T) {
	h := newHarness(nil)
	if _, err := h.manager.Install(ctx(), "lulutheme"); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if _, err := h.manager.Enable(ctx(), "lulutheme"); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	meta, err := h.manager.Disable(ctx(), "lulutheme")
	if err != nil {
		t.Fatalf("Disable: %v", err)
	}
	if meta.Status != StatusInstalled {
		t.Fatalf("status = %v, want installed", meta.Status)
	}
}

func TestDisableNotEnabled(t *testing.T) {
	h := newHarness(nil)
	// Never installed.
	_, err := h.manager.Disable(ctx(), "socialws")
	if !errors.Is(err, ErrNotEnabled) {
		t.Fatalf("uninstalled Disable: expected ErrNotEnabled, got %v", err)
	}
	if Code(err) != CodeNotEnabled {
		t.Fatalf("code = %q, want %q", Code(err), CodeNotEnabled)
	}
	// Installed but not enabled (status=1).
	if _, err := h.manager.Install(ctx(), "socialws"); err != nil {
		t.Fatalf("Install: %v", err)
	}
	_, err = h.manager.Disable(ctx(), "socialws")
	if !errors.Is(err, ErrNotEnabled) {
		t.Fatalf("installed-only Disable: expected ErrNotEnabled, got %v", err)
	}
	if Code(err) != CodeNotEnabled {
		t.Fatalf("code = %q, want %q", Code(err), CodeNotEnabled)
	}
}

func TestUninstallKeepsDataByDefault(t *testing.T) {
	h := newHarness(nil)
	if _, err := h.manager.Install(ctx(), "adminloginbg"); err != nil {
		t.Fatalf("Install: %v", err)
	}
	before := h.row(t, "adminloginbg")
	meta, err := h.manager.Uninstall(ctx(), "adminloginbg", false)
	if err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if meta.Status != StatusNotInstalled {
		t.Fatalf("status = %v, want not_installed", meta.Status)
	}
	after := h.row(t, "adminloginbg")
	if after == nil {
		t.Fatalf("default uninstall must keep the plugin row")
	}
	if after.Status != StatusNotInstalled {
		t.Fatalf("row status = %v, want not_installed", after.Status)
	}
	if after.InstalledAt == nil || !after.InstalledAt.Equal(*before.InstalledAt) {
		t.Fatalf("default uninstall must keep installed_at: before=%v after=%v", before.InstalledAt, after.InstalledAt)
	}
	if len(h.migrator.downCalls) != 0 {
		t.Fatalf("default uninstall must NOT migrate down, got %v", h.migrator.downCalls)
	}
	if len(h.configs.scopes) != 0 {
		t.Fatalf("default uninstall must NOT delete config, got %v", h.configs.scopes)
	}
}

func TestUninstallDropData(t *testing.T) {
	h := newHarness(nil)
	if _, err := h.manager.Install(ctx(), "mpt"); err != nil {
		t.Fatalf("Install: %v", err)
	}
	meta, err := h.manager.Uninstall(ctx(), "mpt", true)
	if err != nil {
		t.Fatalf("Uninstall(drop_data): %v", err)
	}
	if meta.Status != StatusNotInstalled {
		t.Fatalf("status = %v, want not_installed", meta.Status)
	}
	if len(h.migrator.downCalls) != 1 || h.migrator.downCalls[0] != "mpt" {
		t.Fatalf("drop_data must migrate down once, got %v", h.migrator.downCalls)
	}
	if len(h.configs.scopes) != 1 || h.configs.scopes[0] != "plugin.mpt" {
		t.Fatalf("drop_data must delete plugin.mpt scope, got %v", h.configs.scopes)
	}
}

func TestUninstallNotInstalled(t *testing.T) {
	h := newHarness(nil)
	_, err := h.manager.Uninstall(ctx(), "aicontent", false)
	if !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("expected ErrNotInstalled, got %v", err)
	}
	if Code(err) != CodeNotInstalled {
		t.Fatalf("code = %q, want %q", Code(err), CodeNotInstalled)
	}
}

func TestLifecycleCallbacksOrdering(t *testing.T) {
	lc := &recordingLifecycle{}
	reg := NewRegistry(&Plugin{
		Slug: "aivideo", Name: "AI 短视频", Version: "1.0.0", Author: "MagicBlack",
		Hooks:          []string{},
		MigrationsPath: "plugin/aivideo/migrations",
		Lifecycle:      lc,
	})
	h := newHarness(reg)

	if _, err := h.manager.Install(ctx(), "aivideo"); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if _, err := h.manager.Enable(ctx(), "aivideo"); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	if len(lc.afterEnable) != 1 {
		t.Fatalf("afterEnable calls = %v, want 1", lc.afterEnable)
	}
	if h.row(t, "aivideo").Status != StatusEnabled {
		t.Fatalf("afterEnable must run after status is enabled")
	}

	if _, err := h.manager.Uninstall(ctx(), "aivideo", true); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if len(lc.beforeUninstall) != 1 || lc.beforeUninstall[0] != "before_uninstall drop=true" {
		t.Fatalf("beforeUninstall calls = %v, want [before_uninstall drop=true]", lc.beforeUninstall)
	}
	if len(h.migrator.downCalls) != 1 {
		t.Fatalf("beforeUninstall must run before migrate down")
	}
}

func TestBeforeUninstallErrorAbortsUninstall(t *testing.T) {
	lc := &recordingLifecycle{beforeErr: errors.New("reclaim failed")}
	reg := NewRegistry(&Plugin{
		Slug: "aivideo", Name: "AI 短视频", Version: "1.0.0", Author: "MagicBlack",
		Hooks:          []string{},
		MigrationsPath: "plugin/aivideo/migrations",
		Lifecycle:      lc,
	})
	h := newHarness(reg)
	if _, err := h.manager.Install(ctx(), "aivideo"); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if _, err := h.manager.Uninstall(ctx(), "aivideo", true); err == nil {
		t.Fatalf("expected beforeUninstall error to propagate")
	}
	if got := h.row(t, "aivideo").Status; got != StatusInstalled {
		t.Fatalf("beforeUninstall error must leave status unchanged: got %v, want installed", got)
	}
	if len(h.migrator.downCalls) != 0 {
		t.Fatalf("beforeUninstall error must prevent migrate down, got %v", h.migrator.downCalls)
	}
}

func TestIsInstalled(t *testing.T) {
	h := newHarness(nil)
	got, err := h.manager.IsInstalled(ctx(), "socialws")
	if err != nil {
		t.Fatalf("IsInstalled: %v", err)
	}
	if got {
		t.Fatalf("IsInstalled before install = true, want false")
	}
	if _, err := h.manager.Install(ctx(), "socialws"); err != nil {
		t.Fatalf("Install: %v", err)
	}
	got, _ = h.manager.IsInstalled(ctx(), "socialws")
	if !got {
		t.Fatalf("IsInstalled after install = false, want true")
	}
	// Unknown slug is false, not an error.
	got, err = h.manager.IsInstalled(ctx(), "nope")
	if err != nil || got {
		t.Fatalf("IsInstalled(unknown) = (%v, %v), want (false, nil)", got, err)
	}
}

func TestGetReportsStatusZeroForNeverInstalled(t *testing.T) {
	h := newHarness(nil)
	meta, err := h.manager.Get(ctx(), "kanjutheme")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if meta.Status != StatusNotInstalled {
		t.Fatalf("status = %v, want not_installed", meta.Status)
	}
	if meta.InstalledAt != nil || meta.UpdatedAt != nil {
		t.Fatalf("never-installed plugin must have nil timestamps")
	}
	if len(meta.Hooks) != 0 {
		t.Fatalf("kanjutheme hooks = %v, want empty", meta.Hooks)
	}
}

func TestEncodeHooks(t *testing.T) {
	if got := encodeHooks(nil); got != "[]" {
		t.Fatalf("encodeHooks(nil) = %q, want []", got)
	}
	if got := encodeHooks([]string{"a", "b"}); got != `["a","b"]` {
		t.Fatalf("encodeHooks([a b]) = %q, want [\"a\",\"b\"]", got)
	}
}

func TestFullLifecycleForAllSevenPlugins(t *testing.T) {
	reg := Builtin()
	for _, slug := range reg.Slugs() {
		t.Run(slug, func(t *testing.T) {
			h := newHarness(reg)
			// install → enabled → disabled → uninstalled (default keeps data)
			if _, err := h.manager.Install(ctx(), slug); err != nil {
				t.Fatalf("Install: %v", err)
			}
			if _, err := h.manager.Enable(ctx(), slug); err != nil {
				t.Fatalf("Enable: %v", err)
			}
			if _, err := h.manager.Disable(ctx(), slug); err != nil {
				t.Fatalf("Disable: %v", err)
			}
			meta, err := h.manager.Uninstall(ctx(), slug, false)
			if err != nil {
				t.Fatalf("Uninstall: %v", err)
			}
			if meta.Status != StatusNotInstalled {
				t.Fatalf("final status = %v, want not_installed", meta.Status)
			}
			if row := h.row(t, slug); row == nil || row.Status != StatusNotInstalled {
				t.Fatalf("default uninstall must keep the row at status 0, got %+v", row)
			}
			if len(h.migrator.downCalls) != 0 || len(h.configs.scopes) != 0 {
				t.Fatalf("default uninstall must not drop data: down=%v scopes=%v", h.migrator.downCalls, h.configs.scopes)
			}
		})
	}
}
