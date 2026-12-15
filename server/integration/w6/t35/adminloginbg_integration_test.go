// Package t35 is the D07 cross-package integration slice for the adminloginbg
// (后台登录背景) plugin. It verifies the read-only module
// service/cmsplugin/adminloginbg against the two packages it composes with —
// service/cmsplugin/lifecycle (the plugin.status gate) and
// service/cmsplugin/hooks (the hook-point whitelist and the non-blocking
// dispatcher) — using only their real, shipped entry points and no re-modeled
// rules.
//
// The adminloginbg package owns exactly one business rule: the background-image
// selection strategy and its fallbacks (source=wallpaper/upload, mode
// random/carousel/daily, "无可选图回退" when nothing is selectable), served by
// one query strategy (Service.Present) shared by the public endpoint
// GET /api/admin-login-bg and the admin login-page hook (ext.adminloginbg). Its
// selection logic is already unit-tested inside the package; this slice does
// not re-test it. What it does verify is the wiring the future GORM/HTTP
// adapters will rely on:
//
//   - the declared hook name is in the real hooks whitelist, so lifecycle.Install
//     accepts it (v11 assertKnownHooks);
//   - a StatusProvider reading plugin.status from the lifecycle store makes
//     Present empty for 未安装/已安装 and populated only for 已启用 (status=2);
//   - a hooks.Dispatcher whose Enabled list is filtered to status=2 contributes
//     ext.adminloginbg only when the plugin is enabled, and preserves other
//     listeners' ext keys via the dispatcher's shallow merge;
//   - a Present error is isolated by the dispatcher (non-blocking hook), so the
//     main flow and earlier listeners are unaffected;
//   - the "no selectable image" fallback stays a non-nil empty images slice
//     through both the service and the hook path.
//
// All data is synthetic; no database, cache, network or external service is
// touched.
package t35

import (
	"context"
	"errors"
	"sort"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/adminloginbg"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/hooks"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/lifecycle"
)

const slug = "adminloginbg"

// memoryImageRepo is the synthetic adminloginbg.ImageRepo fixture: it returns
// only status=1 rows in sort ASC, id ASC order — the same repository contract
// the package documents (WHERE status=1 ORDER BY sort ASC, id ASC). It is the
// integration-package analog of the package's own in-memory fixture, because
// the latter is unexported.
type memoryImageRepo struct {
	rows []adminloginbg.ImageRow
	err  error
}

func (m *memoryImageRepo) ListEnabled(context.Context) ([]adminloginbg.ImageRow, error) {
	if m.err != nil {
		return nil, m.err
	}
	var out []adminloginbg.ImageRow
	for _, r := range m.rows {
		if r.Status == 1 {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Sort != out[j].Sort {
			return out[i].Sort < out[j].Sort
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// memoryAnnex is the synthetic adminloginbg.AnnexResolver fixture keyed by annex
// id. A missing id reports found=false (the dangling-reference skip path).
type memoryAnnex struct {
	urls map[int64]string
}

func (m *memoryAnnex) ResolveURL(_ context.Context, id int64) (string, bool, error) {
	u, ok := m.urls[id]
	return u, ok, nil
}

// hookWhitelist adapts the real hooks.AssertKnown whitelist to the
// lifecycle.HookValidator interface, so lifecycle.Install validates adminloginbg's
// declared hook against the canonical seven hook points (not a synthetic
// stand-in).
type hookWhitelist struct{}

func (hookWhitelist) Validate(hs []string) error { return hooks.AssertKnown(hs) }

// statusFromStore returns an adminloginbg.StatusProvider that reads the
// adminloginbg plugin row's status from the lifecycle store — the exact read the
// future GORM adapter will perform against the `plugin` table (a missing row is
// lifecycle.StatusNotInstalled, mirroring plugin.status=0).
func statusFromStore(store *lifecycle.MemoryStore) adminloginbg.StatusProvider {
	return func() (lifecycle.Status, error) {
		row, err := store.FindBySlug(context.Background(), slug)
		if err != nil {
			return lifecycle.StatusNotInstalled, err
		}
		if row == nil {
			return lifecycle.StatusNotInstalled, nil
		}
		return row.Status, nil
	}
}

// stack wires the full cross-package composition over a single in-memory
// lifecycle store: a real lifecycle.Manager (built-in registry + real hook
// whitelist) drives the plugin.status transitions, the adminloginbg.Service
// reads that status through a store-backed StatusProvider, and the
// adminloginbg.Plugin exposes the same Present strategy as a hooks.Plugin.
type stack struct {
	ctx    context.Context
	store  *lifecycle.MemoryStore
	mgr    *lifecycle.Manager
	svc    *adminloginbg.Service
	plugin *adminloginbg.Plugin
	repo   *memoryImageRepo
	annex  *memoryAnnex
}

func newStack(rows []adminloginbg.ImageRow, urls map[int64]string, cfg adminloginbg.Config, opts ...adminloginbg.Option) *stack {
	store := lifecycle.NewMemoryStore()
	repo := &memoryImageRepo{rows: rows}
	annex := &memoryAnnex{urls: urls}
	svc := adminloginbg.New(statusFromStore(store), func() adminloginbg.Config { return cfg }, repo, annex, opts...)
	plugin := adminloginbg.NewPlugin(svc.Present)
	mgr := lifecycle.New(lifecycle.Builtin(), store, lifecycle.WithHookValidator(hookWhitelist{}))
	return &stack{ctx: context.Background(), store: store, mgr: mgr, svc: svc, plugin: plugin, repo: repo, annex: annex}
}

// dispatcher wires the real hooks.Dispatcher with the status=2 enabled-list
// filter the wiring layer performs (v11 dispatches only plugin.status=2
// listeners). Any extra synthetic listeners are always enabled and run before
// adminloginbg.
func (s *stack) dispatcher(extra ...hooks.Plugin) *hooks.Dispatcher {
	return &hooks.Dispatcher{
		Enabled: func() ([]hooks.Plugin, error) {
			row, err := s.store.FindBySlug(s.ctx, slug)
			if err != nil {
				return nil, err
			}
			enabled := append([]hooks.Plugin(nil), extra...)
			if row != nil && row.Status == lifecycle.StatusEnabled {
				enabled = append(enabled, s.plugin)
			}
			return enabled, nil
		},
	}
}

// TestD07 is the domain-07 integration entry for the adminloginbg slice.
func TestD07(t *testing.T) {
	t.Run("declared_hook_in_whitelist", testDeclaredHookInWhitelist)
	t.Run("status_gate_drives_present", testStatusGateDrivesPresent)
	t.Run("dispatcher_contributes_only_when_enabled", testDispatcherContributesOnlyWhenEnabled)
	t.Run("ext_merge_preserves_other_plugin_keys", testExtMergePreservesOtherPluginKeys)
	t.Run("present_error_isolated", testPresentErrorIsolated)
	t.Run("no_selectable_image_fallback", testNoSelectableImageFallback)
}

// testDeclaredHookInWhitelist verifies the cross-package hook contract:
// adminloginbg declares exactly the admin login-page data hook point, that name
// is in the real hooks whitelist, and a real lifecycle.Install therefore accepts
// it (v11 assertKnownHooks would reject any drift here).
func testDeclaredHookInWhitelist(t *testing.T) {
	p := adminloginbg.NewPlugin(nil)
	if got := p.Hooks(); len(got) != 1 || got[0] != hooks.HookAdminLoginPageData {
		t.Fatalf("Hooks() = %v, want [%s]", got, hooks.HookAdminLoginPageData)
	}
	if err := hooks.AssertKnown(p.Hooks()); err != nil {
		t.Fatalf("adminloginbg hooks not in whitelist: %v", err)
	}

	s := newStack(nil, nil, adminloginbg.DefaultConfig())
	meta, err := s.mgr.Install(s.ctx, slug)
	if err != nil {
		t.Fatalf("Install(adminloginbg) err = %v, want nil (declared hook must be known)", err)
	}
	if meta.Status != lifecycle.StatusInstalled {
		t.Fatalf("status = %s, want installed", meta.Status)
	}
}

// testStatusGateDrivesPresent verifies the lifecycle→service wiring: the store
// status, transitioned through the real lifecycle.Manager, is exactly the gate
// Present consults — 未安装 (0) and 已安装 (1) both yield empty, 已启用 (2) yields
// the enabled rows, and disabling empties it again.
func testStatusGateDrivesPresent(t *testing.T) {
	rows := []adminloginbg.ImageRow{{ID: 1, AnnexID: 11, Sort: 1, Status: 1, Copyright: "c"}}
	s := newStack(rows, map[int64]string{11: "http://x/1.jpg"},
		adminloginbg.Config{Source: adminloginbg.SourceUpload, Mode: adminloginbg.ModeCarousel})

	if res, err := s.svc.Present(s.ctx); err != nil {
		t.Fatal(err)
	} else if len(res.Images) != 0 {
		t.Fatalf("not-installed images = %v, want empty", res.Images)
	}

	if _, err := s.mgr.Install(s.ctx, slug); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if res, err := s.svc.Present(s.ctx); err != nil {
		t.Fatal(err)
	} else if len(res.Images) != 0 {
		t.Fatalf("installed (status=1) images = %v, want empty", res.Images)
	}

	if _, err := s.mgr.Enable(s.ctx, slug); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	if res, err := s.svc.Present(s.ctx); err != nil {
		t.Fatal(err)
	} else if len(res.Images) != 1 || res.Images[0].URL != "http://x/1.jpg" || res.Images[0].Copyright != "c" {
		t.Fatalf("enabled images = %v, want the single enabled row", res.Images)
	}

	if _, err := s.mgr.Disable(s.ctx, slug); err != nil {
		t.Fatalf("Disable: %v", err)
	}
	if res, err := s.svc.Present(s.ctx); err != nil {
		t.Fatal(err)
	} else if len(res.Images) != 0 {
		t.Fatalf("disabled images = %v, want empty", res.Images)
	}
}

// testDispatcherContributesOnlyWhenEnabled verifies the hooks wiring: the
// dispatcher's status=2 filter means the admin login-page hook contributes
// ext.adminloginbg only while the plugin is enabled, and never before install
// or after disable.
func testDispatcherContributesOnlyWhenEnabled(t *testing.T) {
	rows := []adminloginbg.ImageRow{{ID: 1, AnnexID: 11, Sort: 1, Status: 1, Copyright: "c"}}
	s := newStack(rows, map[int64]string{11: "http://x/1.jpg"},
		adminloginbg.Config{Source: adminloginbg.SourceUpload, Mode: adminloginbg.ModeCarousel})
	d := s.dispatcher()

	res, err := d.Filter(s.ctx, hooks.HookAdminLoginPageData, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := res.Payload["ext"]; ok {
		t.Fatalf("payload has ext when not enabled: %v", res.Payload)
	}

	if _, err := s.mgr.Install(s.ctx, slug); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if _, err := s.mgr.Enable(s.ctx, slug); err != nil {
		t.Fatalf("Enable: %v", err)
	}

	res, err = d.Filter(s.ctx, hooks.HookAdminLoginPageData, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	ext, ok := res.Payload["ext"].(map[string]any)
	if !ok {
		t.Fatalf("payload ext missing when enabled: %v", res.Payload)
	}
	bg, ok := ext["adminloginbg"].(map[string]any)
	if !ok {
		t.Fatalf("ext.adminloginbg missing: %v", ext)
	}
	images, ok := bg["images"].([]adminloginbg.Image)
	if !ok || len(images) != 1 {
		t.Fatalf("ext.adminloginbg.images = %#v, want one image", bg["images"])
	}
}

// demoPlugin is a synthetic earlier listener that writes an unrelated ext key,
// standing in for v11's demo fixture in AdminLoginBgHookHttpTest. It is not a
// built-in plugin; it only proves the dispatcher's shallow merge across
// listeners.
type demoPlugin struct{}

func (demoPlugin) Slug() string    { return "demo" }
func (demoPlugin) Hooks() []string { return []string{hooks.HookAdminLoginPageData} }
func (demoPlugin) Handle(_ context.Context, _ string, payload map[string]any) (map[string]any, bool, error) {
	ext, _ := payload["ext"].(map[string]any)
	out := make(map[string]any, len(ext)+1)
	for k, v := range ext {
		out[k] = v
	}
	out["marker"] = "marker-value"
	return map[string]any{"ext": out}, false, nil
}

// testExtMergePreservesOtherPluginKeys verifies the A.8 contract "添加结果不能覆盖
// 其它插件扩展字段" across the real dispatcher: a listener that runs first
// writes its own ext key, and adminloginbg's contribution is shallow-merged on
// top without dropping it.
func testExtMergePreservesOtherPluginKeys(t *testing.T) {
	rows := []adminloginbg.ImageRow{{ID: 1, AnnexID: 11, Sort: 1, Status: 1, Copyright: "c"}}
	s := newStack(rows, map[int64]string{11: "http://x/1.jpg"},
		adminloginbg.Config{Source: adminloginbg.SourceUpload, Mode: adminloginbg.ModeCarousel})
	if _, err := s.mgr.Install(s.ctx, slug); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if _, err := s.mgr.Enable(s.ctx, slug); err != nil {
		t.Fatalf("Enable: %v", err)
	}

	res, err := s.dispatcher(demoPlugin{}).Filter(s.ctx, hooks.HookAdminLoginPageData, map[string]any{"ext": map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	ext := res.Payload["ext"].(map[string]any)
	if ext["marker"] != "marker-value" {
		t.Fatalf("demo ext key lost: %v", ext)
	}
	if _, ok := ext["adminloginbg"]; !ok {
		t.Fatalf("adminloginbg key missing after merge: %v", ext)
	}
}

// testPresentErrorIsolated verifies the hooks failure-isolation contract at the
// adminloginbg boundary: a Present error is non-blocking, so Filter returns nil
// error, records the failure against the adminloginbg slug, leaves the earlier
// listener's contribution intact, and adds no adminloginbg key.
func testPresentErrorIsolated(t *testing.T) {
	rows := []adminloginbg.ImageRow{{ID: 1, AnnexID: 11, Sort: 1, Status: 1, Copyright: "c"}}
	s := newStack(rows, map[int64]string{11: "http://x/1.jpg"},
		adminloginbg.Config{Source: adminloginbg.SourceUpload, Mode: adminloginbg.ModeCarousel})
	s.repo.err = errors.New("repo down")
	if _, err := s.mgr.Install(s.ctx, slug); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if _, err := s.mgr.Enable(s.ctx, slug); err != nil {
		t.Fatalf("Enable: %v", err)
	}

	res, err := s.dispatcher(demoPlugin{}).Filter(s.ctx, hooks.HookAdminLoginPageData, map[string]any{"ext": map[string]any{}})
	if err != nil {
		t.Fatalf("Filter() err = %v, want nil (non-blocking hook)", err)
	}
	if len(res.Failures) != 1 || res.Failures[0].Slug != "adminloginbg" {
		t.Fatalf("Failures = %v, want exactly [adminloginbg]", res.Failures)
	}
	ext := res.Payload["ext"].(map[string]any)
	if ext["marker"] != "marker-value" {
		t.Fatalf("demo ext key lost despite adminloginbg failure: %v", ext)
	}
	if _, ok := ext["adminloginbg"]; ok {
		t.Fatalf("adminloginbg contributed despite present error: %v", ext)
	}
}

// testNoSelectableImageFallback verifies the 无可选图回退 contract through both
// paths of the shared strategy: when enabled but no selectable row exists,
// Present and the hook both expose a non-nil empty images slice (never null).
func testNoSelectableImageFallback(t *testing.T) {
	s := newStack(nil, nil, adminloginbg.DefaultConfig())
	if _, err := s.mgr.Install(s.ctx, slug); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if _, err := s.mgr.Enable(s.ctx, slug); err != nil {
		t.Fatalf("Enable: %v", err)
	}

	res, err := s.svc.Present(s.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Images == nil || len(res.Images) != 0 {
		t.Fatalf("Present images = %#v, want non-nil empty", res.Images)
	}

	fr, err := s.dispatcher().Filter(s.ctx, hooks.HookAdminLoginPageData, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	ext := fr.Payload["ext"].(map[string]any)
	bg := ext["adminloginbg"].(map[string]any)
	images, ok := bg["images"].([]adminloginbg.Image)
	if !ok || images == nil || len(images) != 0 {
		t.Fatalf("ext.adminloginbg.images = %#v, want non-nil empty", bg["images"])
	}
}
