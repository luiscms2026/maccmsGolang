// Package t12 is the wave-6 cross-package integration test for the read-only
// module server/integration/pluginstate (D07 插件启停及路由冲突回归). It treats
// that slice as a black box whose conclusions it re-verifies from a separate
// package, wiring the three real D07 service packages together through the
// lifecycle state machine rather than through the wave-5 slice's own fixtures:
//
//   - G2 启停 (enable/disable) is verified through the observable hook fan-out:
//     the lifecycle.Manager's plugin.status (0/1/2) is the single source of
//     truth for which compiled-in listeners the real hooks.Dispatcher fans out
//     to. This closes the "hook registration not wired to the lifecycle store"
//     gap wave-5 left 待联调, and it is not covered by any single-package test:
//     lifecycle_test.go drives a fake route validator, hooks_test.go drives a
//     static Enabled closure, and adminloginbg/plugin_test.go drives a static
//     Enabled closure — none of them read plugin.status from a real store.
//   - G7 路由冲突 (route conflict) is re-verified by wiring the real
//     routes.Service as lifecycle.RouteValidator and asserting the machine codes
//     (plugin_route_conflict / plugin_route_invalid) surface across the package
//     boundary with the status left unchanged, using a minimal synthetic route
//     fixture instead of the kanju/lulu 13+6 declaration owned by the wave-5
//     slice.
//
// It deliberately does NOT re-test the white-box behaviors already covered by
// lifecycle/lifecycle_test.go, routes/routes_test.go and hooks/hooks_test.go.
// The only fixtures here are the cross-module wiring and a minimal route
// declaration; no implementation rule is re-modeled.
package t12

import (
	"context"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/adminloginbg"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/hooks"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/lifecycle"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/routes"
)

// hookWhitelist adapts the real hooks.AssertKnown whitelist to the
// lifecycle.HookValidator interface, so install validates declared hooks
// against the canonical seven hook points (not a synthetic stand-in).
type hookWhitelist struct{}

func (hookWhitelist) Validate(hs []string) error { return hooks.AssertKnown(hs) }

// enabledListeners derives the hooks.Dispatcher.Enabled set from the lifecycle
// store: it returns, in registry order, the compiled-in hook listeners whose
// plugin.status == StatusEnabled (2). It is the wiring wave-5 left 待联调 —
// "route/hook registration to the SSR engine not wired" — expressed here as the
// integration seam between the lifecycle state and the hook dispatcher.
func enabledListeners(ctx context.Context, registry *lifecycle.Registry, store lifecycle.Store, listeners map[string]hooks.Plugin) ([]hooks.Plugin, error) {
	var out []hooks.Plugin
	for _, slug := range registry.Slugs() {
		row, err := store.FindBySlug(ctx, slug)
		if err != nil {
			return nil, err
		}
		if row == nil || row.Status != lifecycle.StatusEnabled {
			continue
		}
		if p, ok := listeners[slug]; ok {
			out = append(out, p)
		}
	}
	return out, nil
}

// present returns the fixed adminloginbg selection used by the hook-dispatch
// test. It is a synthetic fixture: the real present() would read the
// plugin.adminloginbg config scope and the enabled image rows, which are out of
// scope for this cross-package verification (待联调 GORM/storage adapter).
func present(_ context.Context) (adminloginbg.Result, error) {
	return adminloginbg.Result{Images: []adminloginbg.Image{{URL: "https://x.invalid/a.jpg", Copyright: "fixture"}}}, nil
}

// extAdminLoginBgImages extracts the ext.adminloginbg.images payload the real
// adminloginbg.Plugin merges in on the admin.login_page.data hook, or nil when
// no such contribution exists.
func extAdminLoginBgImages(payload map[string]any) []adminloginbg.Image {
	ext, ok := payload["ext"].(map[string]any)
	if !ok {
		return nil
	}
	bg, ok := ext["adminloginbg"].(map[string]any)
	if !ok {
		return nil
	}
	images, _ := bg["images"].([]adminloginbg.Image)
	return images
}

// TestHookDispatchFollowsEnableDisable is the G2 cross-module regression: the
// lifecycle 启停 state machine is the single source of truth for hook dispatch.
// It drives install → enable → disable → re-enable through the real
// lifecycle.Manager and asserts the observable effect on the real
// hooks.Dispatcher fan-out to the real adminloginbg.Plugin.
func TestHookDispatchFollowsEnableDisable(t *testing.T) {
	registry := lifecycle.Builtin()
	store := lifecycle.NewMemoryStore()
	mgr := lifecycle.New(registry, store, lifecycle.WithHookValidator(hookWhitelist{}))

	listener := adminloginbg.NewPlugin(present)
	disp := &hooks.Dispatcher{
		Enabled: func() ([]hooks.Plugin, error) {
			return enabledListeners(context.Background(), registry, store, map[string]hooks.Plugin{
				"adminloginbg": listener,
			})
		},
	}

	ctx := context.Background()

	// 1. Never installed/never enabled: the dispatcher reaches no listener, so
	//    the admin.login_page.data payload carries no ext.adminloginbg key.
	res, err := disp.Filter(ctx, hooks.HookAdminLoginPageData, map[string]any{})
	if err != nil {
		t.Fatalf("Filter(before install): %v", err)
	}
	if got := extAdminLoginBgImages(res.Payload); got != nil {
		t.Fatalf("ext.adminloginbg.images before install = %v, want absent", got)
	}

	// 2. install + enable: status flips to 2 and the listener is now dispatched.
	if _, err := mgr.Install(ctx, "adminloginbg"); err != nil {
		t.Fatalf("Install(adminloginbg): %v", err)
	}
	if _, err := mgr.Enable(ctx, "adminloginbg"); err != nil {
		t.Fatalf("Enable(adminloginbg): %v", err)
	}
	res, err = disp.Filter(ctx, hooks.HookAdminLoginPageData, map[string]any{})
	if err != nil {
		t.Fatalf("Filter(after enable): %v", err)
	}
	if len(res.Failures) != 0 || res.Dropped {
		t.Fatalf("Filter(after enable) = failures %v dropped %v, want none", res.Failures, res.Dropped)
	}
	got := extAdminLoginBgImages(res.Payload)
	if len(got) != 1 || got[0].URL != "https://x.invalid/a.jpg" {
		t.Fatalf("ext.adminloginbg.images after enable = %v, want the present() fixture", got)
	}

	// 3. disable: status flips back to 1 and the listener is no longer dispatched.
	if _, err := mgr.Disable(ctx, "adminloginbg"); err != nil {
		t.Fatalf("Disable(adminloginbg): %v", err)
	}
	res, err = disp.Filter(ctx, hooks.HookAdminLoginPageData, map[string]any{})
	if err != nil {
		t.Fatalf("Filter(after disable): %v", err)
	}
	if got := extAdminLoginBgImages(res.Payload); got != nil {
		t.Fatalf("ext.adminloginbg.images after disable = %v, want absent", got)
	}

	// 4. re-enable: the contribution returns, proving 启停 is reversible through
	//    the same real wiring.
	if _, err := mgr.Enable(ctx, "adminloginbg"); err != nil {
		t.Fatalf("re-Enable(adminloginbg): %v", err)
	}
	res, err = disp.Filter(ctx, hooks.HookAdminLoginPageData, map[string]any{})
	if err != nil {
		t.Fatalf("Filter(after re-enable): %v", err)
	}
	if got := extAdminLoginBgImages(res.Payload); len(got) != 1 {
		t.Fatalf("ext.adminloginbg.images after re-enable = %v, want one image", got)
	}
}

// routeWiring adapts lifecycle.RouteValidator to the real routes.Service. It
// owns the slug → routes.Declaration mapping and derives the currently-enabled
// declaration set from the store rows whose status is 2 (镜像 v11
// enabledDeclarations). It is a minimal re-expression of the wave-5 slice's
// wiring, kept here so the route-conflict regression crosses the package
// boundary from a fresh package.
type routeWiring struct {
	svc   *routes.Service
	decls map[string]routes.Declaration
	store *lifecycle.MemoryStore
}

// Validate implements lifecycle.RouteValidator. Plugins without a route
// declaration pass through (v11 validate() early-returns for plugins that do
// not implement PluginRoutesInterface); otherwise the real shape + conflict
// checks run against the enabled set read from the store.
func (w *routeWiring) Validate(ctx context.Context, slug string, _ *lifecycle.Plugin) error {
	d, ok := w.decls[slug]
	if !ok {
		return nil
	}
	return w.svc.Validate(d, w.enabled(ctx))
}

func (w *routeWiring) enabled(ctx context.Context) []routes.Declaration {
	out := make([]routes.Declaration, 0, len(w.decls))
	for slug, d := range w.decls {
		row, err := w.store.FindBySlug(ctx, slug)
		if err != nil || row == nil || row.Status != lifecycle.StatusEnabled {
			continue
		}
		out = append(out, d)
	}
	return out
}

// routeFor builds a minimal synthetic route whose handler class lives in the
// given namespace (so shape validation passes). The class/action are synthetic
// identifiers; the shape check only verifies the class falls inside ns.
func routeFor(ns, method, path string) routes.Route {
	return routes.Route{
		Method:  routes.Method(method),
		Path:    path,
		Handler: routes.Handler{Class: ns + "/controller/Demo", Action: "index"},
	}
}

// testRouteStack wires the lifecycle.Manager over a two-plugin registry with the
// real route validator, for the G7 route-conflict regression.
type testRouteStack struct {
	mgr   *lifecycle.Manager
	store *lifecycle.MemoryStore
}

func newRouteStack(decls map[string]routes.Declaration) *testRouteStack {
	// alpha and beta are synthetic route-declaring plugins standing in for the
	// real kanjutheme/lulutheme route plugins (whose declarations are owned by
	// the wave-5 slice and are not re-copied here).
	registry := lifecycle.NewRegistry(
		&lifecycle.Plugin{Slug: "alpha", Name: "alpha route fixture", Version: "1.0.0", Hooks: nil, MigrationsPath: "plugin/alpha/migrations"},
		&lifecycle.Plugin{Slug: "beta", Name: "beta route fixture", Version: "1.0.0", Hooks: nil, MigrationsPath: "plugin/beta/migrations"},
	)
	store := lifecycle.NewMemoryStore()
	core := routes.Core{
		ReservedSegments: map[string]bool{"rss": true, "admin": true, "api": true},
		URLRules:         []string{"/vod/{id}.html"},
	}
	mgr := lifecycle.New(registry, store,
		lifecycle.WithHookValidator(hookWhitelist{}),
		lifecycle.WithRouteValidator(&routeWiring{svc: routes.New(core), decls: decls, store: store}),
	)
	return &testRouteStack{mgr: mgr, store: store}
}

// TestRouteConflictRegression is the G7 cross-module regression: enabling a
// plugin whose routes collide with an already-enabled plugin or with a core
// first segment fails with plugin_route_conflict, a non-GET/POST method fails
// with plugin_route_invalid, and in every case the offending plugin's status is
// left unchanged (installed, never enabled).
func TestRouteConflictRegression(t *testing.T) {
	t.Run("same_path_as_enabled_plugin", func(t *testing.T) {
		s := newRouteStack(map[string]routes.Declaration{
			"alpha": {Slug: "alpha", Namespace: "plugin/alpha", Routes: []routes.Route{routeFor("plugin/alpha", "GET", "/series")}},
			"beta":  {Slug: "beta", Namespace: "plugin/beta", Routes: []routes.Route{routeFor("plugin/beta", "GET", "/series")}},
		})
		ctx := context.Background()

		if _, err := s.mgr.Install(ctx, "alpha"); err != nil {
			t.Fatalf("Install(alpha): %v", err)
		}
		if _, err := s.mgr.Enable(ctx, "alpha"); err != nil {
			t.Fatalf("Enable(alpha): %v", err)
		}
		if _, err := s.mgr.Install(ctx, "beta"); err != nil {
			t.Fatalf("Install(beta): %v", err)
		}
		if _, err := s.mgr.Enable(ctx, "beta"); !routes.Is(err, routes.CodeConflict) {
			t.Fatalf("Enable(beta) err = %v, want plugin_route_conflict", err)
		}
		if meta, _ := s.mgr.Get(ctx, "beta"); meta.Status != lifecycle.StatusInstalled {
			t.Fatalf("beta status after rejected enable = %s, want installed", meta.Status)
		}
	})

	t.Run("core_first_segment_conflict", func(t *testing.T) {
		s := newRouteStack(map[string]routes.Declaration{
			"beta": {Slug: "beta", Namespace: "plugin/beta", Routes: []routes.Route{routeFor("plugin/beta", "GET", "/rss/x")}},
		})
		ctx := context.Background()

		if _, err := s.mgr.Install(ctx, "beta"); err != nil {
			t.Fatalf("Install(beta): %v", err)
		}
		if _, err := s.mgr.Enable(ctx, "beta"); !routes.Is(err, routes.CodeConflict) {
			t.Fatalf("Enable(beta) err = %v, want plugin_route_conflict", err)
		}
		if meta, _ := s.mgr.Get(ctx, "beta"); meta.Status != lifecycle.StatusInstalled {
			t.Fatalf("beta status after rejected enable = %s, want installed", meta.Status)
		}
	})

	t.Run("invalid_method_shape", func(t *testing.T) {
		s := newRouteStack(map[string]routes.Declaration{
			"beta": {Slug: "beta", Namespace: "plugin/beta", Routes: []routes.Route{routeFor("plugin/beta", "PUT", "/beta/x")}},
		})
		ctx := context.Background()

		if _, err := s.mgr.Install(ctx, "beta"); err != nil {
			t.Fatalf("Install(beta): %v", err)
		}
		if _, err := s.mgr.Enable(ctx, "beta"); !routes.Is(err, routes.CodeInvalid) {
			t.Fatalf("Enable(beta) err = %v, want plugin_route_invalid", err)
		}
		if meta, _ := s.mgr.Get(ctx, "beta"); meta.Status != lifecycle.StatusInstalled {
			t.Fatalf("beta status after rejected enable = %s, want installed", meta.Status)
		}
	})

	t.Run("conflict_free_enable_succeeds", func(t *testing.T) {
		s := newRouteStack(map[string]routes.Declaration{
			"beta": {Slug: "beta", Namespace: "plugin/beta", Routes: []routes.Route{routeFor("plugin/beta", "GET", "/series")}},
		})
		ctx := context.Background()

		if _, err := s.mgr.Install(ctx, "beta"); err != nil {
			t.Fatalf("Install(beta): %v", err)
		}
		meta, err := s.mgr.Enable(ctx, "beta")
		if err != nil {
			t.Fatalf("Enable(beta) err = %v, want nil (conflict-free)", err)
		}
		if meta.Status != lifecycle.StatusEnabled {
			t.Fatalf("beta status = %s, want enabled", meta.Status)
		}
	})
}
