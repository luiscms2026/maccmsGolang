// Package pluginstate holds the D07 integration slice that composes the three
// plugin service slices already implemented in the service layer —
// service/cmsplugin/lifecycle (the three-state lifecycle machine and the
// install/uninstall/enable/disable actions), service/cmsplugin/routes (front-end
// route shape + conflict validation) and service/cmsplugin/hooks (the seven
// hook-point whitelist) — and verifies the 启停 (enable/disable) state machine
// and the route-conflict regression across the package boundary. No rule is
// re-modeled here; the invariants stay in those three packages. This slice owns
// only the wiring:
//
//   - slug → routes.Declaration 映射：镜像 v11 PluginRouteService 从注册表读
//     kanjutheme/lulutheme 的 routes()（13 / 6 条 GET 全局路由，均无 bound domain）。
//   - lifecycle.RouteValidator → routes.Service 适配：启用时把「当前已启用声明
//     集合」从 store 里 plugin.status=2 的行现查出来，交给真实的形状+冲突校验。
//   - lifecycle.HookValidator → hooks.AssertKnown 适配：安装时用真实七钩子白名单
//     校验插件声明（本切片内置插件钩子均合法，未知钩子拒绝属 lifecycle/hooks 单元
//     测试，此处只验证接线生效）。
//
// 待联调：真实 MySQL plugin 表 / GORM Store、HTTP 422 机器码映射、后台 plugin
// 权限与接口、kanju/lulu 路由向 SSR 引擎的实际注册与命中、多节点并发按 slug
// 串行锁，见简报「待联调」清单。
package pluginstate

import (
	"context"
	"errors"
	"sort"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/hooks"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/lifecycle"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/routes"
)

// —— 路由声明：镜像 v11 plugin/kanjutheme/KanjuThemePlugin.php 与
// plugin/lulutheme/LuluThemePlugin.php 的 routes()。handler class/action 为
// 合成标识符，形状校验只核对 class 落在命名空间内；真实 SSR 命中待联调。

const (
	kanjuNS = "plugin/kanjutheme"
	luluNS  = "plugin/lulutheme"
)

func rt(method, path, class, action string) routes.Route {
	return routes.Route{Method: routes.Method(method), Path: path, Handler: routes.Handler{Class: class, Action: action}}
}

// kanjuDeclaration returns the real kanjutheme route declaration (13 GET routes).
func kanjuDeclaration() routes.Declaration {
	ns := kanjuNS + "/controller/"
	return routes.Declaration{
		Slug:      "kanjutheme",
		Namespace: kanjuNS,
		Routes: []routes.Route{
			rt("GET", "/short-drama", ns+"ShortDrama", "index"),
			rt("GET", "/short-drama/:id", ns+"ShortDrama", "show"),
			rt("GET", "/playlists/explore", ns+"Playlist", "explore"),
			rt("GET", "/playlists/share-code", ns+"Playlist", "shareCode"),
			rt("GET", "/playlists", ns+"Playlist", "mine"),
			rt("GET", "/playlists/:id", ns+"Playlist", "show"),
			rt("GET", "/updates", ns+"Calendar", "index"),
			rt("GET", "/midnight-theater/catalog", ns+"Midnight", "catalog"),
			rt("GET", "/midnight-theater", ns+"Midnight", "index"),
			rt("GET", "/download", ns+"Entry", "download"),
			rt("GET", "/s", ns+"Entry", "home"),
			rt("GET", "/collections/today", ns+"AiSearch", "today"),
			rt("GET", "/ai-search", ns+"AiSearch", "index"),
		},
	}
}

// luluDeclaration returns the real lulutheme route declaration (6 GET routes).
func luluDeclaration() routes.Declaration {
	ns := luluNS + "/controller/"
	return routes.Declaration{
		Slug:      "lulutheme",
		Namespace: luluNS,
		Routes: []routes.Route{
			rt("GET", "/ai/create/:id", ns+"Ai", "create"),
			rt("GET", "/ai/cases/:id", ns+"Ai", "cases"),
			rt("GET", "/ai", ns+"Ai", "index"),
			rt("GET", "/recommended", ns+"Recommended", "index"),
			rt("GET", "/series", ns+"Series", "index"),
			rt("GET", "/series/:id", ns+"Series", "show"),
		},
	}
}

// coreView is the injected core route view: the application names (app/* 目录，
// 除 common) plus the literal first-segments of the v11 web route file, and the
// default url_rule pseudo-static templates. The routes package treats it as the
// source of truth for the global-route conflict check; the real core router is
// not wired yet.
func coreView() routes.Core {
	return routes.Core{
		ReservedSegments: map[string]bool{
			// 应用名
			"admin": true, "api": true, "web": true, "openapi": true,
			// web 路由字面首段（app/web/route/route.php）
			"rss": true, "healthz": true, "ad": true, "td-pkg-asset": true,
			"pwa": true, "verify": true, "type": true, "player": true,
			"static": true, "vod": true, "map": true, "plot": true,
			"play": true, "down": true, "art": true, "manga": true,
			"actor": true, "role": true, "topic": true, "website": true,
			"live": true, "label": true, "search": true, "user": true,
			"gbook": true, "comment": true, "ai-chat": true,
			"site-publish": true, "lang": true, "index.php": true,
		},
		URLRules: []string{
			"/vod/{id}.html",
			"/art/{id}.html",
			"/manga/{id}.html",
			"/actor/{id}.html",
			"/type/{en}.html",
			"/play/{id}/{sid}/{nid}.html",
			"/down/{id}/{sid}/{nid}.html",
		},
	}
}

// hookWhitelist adapts the real hooks.AssertKnown whitelist to the
// lifecycle.HookValidator interface, so install validates declared hooks against
// the canonical seven hook points (not a synthetic stand-in).
type hookWhitelist struct{}

func (hookWhitelist) Validate(hs []string) error { return hooks.AssertKnown(hs) }

// routeWiring adapts lifecycle.RouteValidator to the real routes.Service. It
// owns the slug→Declaration mapping and derives the currently-enabled
// declaration set from the store rows whose status is 2 (镜像 v11
// enabledDeclarations: 内置在前、只取已启用路由插件)。
type routeWiring struct {
	svc   *routes.Service
	decls map[string]routes.Declaration
	store lifecycle.Store
}

// Validate implements lifecycle.RouteValidator. Plugins without a route
// declaration pass through (v11 validate() early-returns for plugins that do not
// implement PluginRoutesInterface); otherwise the real shape + conflict checks
// run against the enabled set read from the store.
func (w *routeWiring) Validate(ctx context.Context, slug string, _ *lifecycle.Plugin) error {
	d, ok := w.decls[slug]
	if !ok {
		return nil
	}
	return w.svc.Validate(d, w.enabled(ctx))
}

// enabled returns the declarations of plugins currently status=2, in
// declaration-map order. During Enable this excludes the plugin being enabled
// (its row is still status=1), exactly like v11 enabledDeclarations(exceptSlug).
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

// enabledSlugs returns the enabled slugs in stable (sorted) order for assertions.
func (w *routeWiring) enabledSlugs(ctx context.Context) []string {
	var slugs []string
	for _, d := range w.enabled(ctx) {
		slugs = append(slugs, d.Slug)
	}
	sort.Strings(slugs)
	return slugs
}

// stack wires the full lifecycle.Manager over an in-memory store with the real
// hook whitelist and route validator, plus a synthetic plugin for the conflict
// regression. extraDecls adds route declarations for synthetic plugins.
type stack struct {
	mgr    *lifecycle.Manager
	store  *lifecycle.MemoryStore
	wiring *routeWiring
}

func newStack(extraPlugins []*lifecycle.Plugin, extraDecls map[string]routes.Declaration) *stack {
	builtin := lifecycle.Builtin()
	plugins := make([]*lifecycle.Plugin, 0, len(builtin.Slugs())+len(extraPlugins))
	for _, slug := range builtin.Slugs() {
		p, _ := builtin.Get(slug)
		plugins = append(plugins, p)
	}
	plugins = append(plugins, extraPlugins...)

	store := lifecycle.NewMemoryStore()
	decls := map[string]routes.Declaration{
		"kanjutheme": kanjuDeclaration(),
		"lulutheme":  luluDeclaration(),
	}
	for slug, d := range extraDecls {
		decls[slug] = d
	}
	wiring := &routeWiring{svc: routes.New(coreView()), decls: decls, store: store}

	mgr := lifecycle.New(lifecycle.NewRegistry(plugins...), store,
		lifecycle.WithHookValidator(hookWhitelist{}),
		lifecycle.WithRouteValidator(wiring),
	)
	return &stack{mgr: mgr, store: store, wiring: wiring}
}

// demoConflictPlugin is a synthetic route-declaring plugin used to prove the
// conflict rejection path. It is not one of the seven built-ins (v11 excludes
// the demo fixtures), so it is only injected through newStack's extraPlugins.
func demoConflictPlugin() *lifecycle.Plugin {
	return &lifecycle.Plugin{
		Slug:           "demo",
		Name:           "demo conflict fixture",
		Version:        "1.0.0",
		Author:         "test",
		Hooks:          []string{},
		MigrationsPath: "plugin/demo/migrations",
	}
}

// demoSamePathDecl declares GET /short-drama, colliding with kanjutheme.
func demoSamePathDecl() routes.Declaration {
	ns := "plugin/demo/controller/"
	return routes.Declaration{
		Slug:      "demo",
		Namespace: "plugin/demo",
		Routes:    []routes.Route{rt("GET", "/short-drama", ns+"Demo", "index")},
	}
}

// demoCoreSegDecl declares GET /rss/x, colliding with the core reserved segment.
func demoCoreSegDecl() routes.Declaration {
	ns := "plugin/demo/controller/"
	return routes.Declaration{
		Slug:      "demo",
		Namespace: "plugin/demo",
		Routes:    []routes.Route{rt("GET", "/rss/x", ns+"Demo", "index")},
	}
}

// demoInvalidDecl declares a non-GET method, violating the route shape contract.
func demoInvalidDecl() routes.Declaration {
	ns := "plugin/demo/controller/"
	return routes.Declaration{
		Slug:      "demo",
		Namespace: "plugin/demo",
		Routes:    []routes.Route{rt("PUT", "/demo/x", ns+"Demo", "index")},
	}
}

func totalRoutes(ds []routes.Declaration) int {
	n := 0
	for _, d := range ds {
		n += len(d.Routes)
	}
	return n
}

// TestD07 is the D07 domain entry for this integration slice.
func TestD07(t *testing.T) {
	t.Run("G2_state_machine", func(t *testing.T) {
		t.Run("enable_not_installed_rejected", testG2EnableNotInstalled)
		t.Run("disable_installed_rejected", testG2DisableInstalled)
	})
	t.Run("G7_route_conflict", func(t *testing.T) {
		t.Run("enable_kanjutheme_conflict_free", testG7EnableKanjutheme)
		t.Run("enable_both_themes_coexist", testG7EnableBothThemes)
		t.Run("same_path_conflict_rejected", testG7SamePathConflictRejected)
		t.Run("core_segment_conflict_rejected", testG7CoreSegmentConflictRejected)
		t.Run("invalid_shape_rejected", testG7InvalidShapeRejected)
		t.Run("disable_removes_routes_re_enable", testG7DisableRemovesRoutesReEnable)
	})
}

// testG2EnableNotInstalled verifies the state-machine illegality: enabling a
// never-installed slug fails with plugin_not_installed and writes nothing.
func testG2EnableNotInstalled(t *testing.T) {
	s := newStack(nil, nil)
	ctx := context.Background()

	_, err := s.mgr.Enable(ctx, "kanjutheme")
	if !errors.Is(err, lifecycle.ErrNotInstalled) {
		t.Fatalf("Enable(not installed) err = %v, want ErrNotInstalled", err)
	}
	if got := lifecycle.Code(err); got != lifecycle.CodeNotInstalled {
		t.Fatalf("machine code = %q, want %q", got, lifecycle.CodeNotInstalled)
	}
}

// testG2DisableInstalled verifies: disabling a status=1 (installed but not
// enabled) slug fails with plugin_not_enabled and leaves the status at 1.
func testG2DisableInstalled(t *testing.T) {
	s := newStack(nil, nil)
	ctx := context.Background()

	if _, err := s.mgr.Install(ctx, "kanjutheme"); err != nil {
		t.Fatalf("Install(kanjutheme): %v", err)
	}
	if _, err := s.mgr.Disable(ctx, "kanjutheme"); !errors.Is(err, lifecycle.ErrNotEnabled) {
		t.Fatalf("Disable(installed) err = %v, want ErrNotEnabled", err)
	}
	meta, err := s.mgr.Get(ctx, "kanjutheme")
	if err != nil {
		t.Fatalf("Get(kanjutheme): %v", err)
	}
	if meta.Status != lifecycle.StatusInstalled {
		t.Fatalf("status after rejected disable = %s, want installed", meta.Status)
	}
}

// testG7EnableKanjutheme verifies the real kanjutheme declaration (13 routes) is
// conflict-free against the core view: install → enable → status=2, and the
// enabled set carries exactly those 13 routes.
func testG7EnableKanjutheme(t *testing.T) {
	s := newStack(nil, nil)
	ctx := context.Background()

	if _, err := s.mgr.Install(ctx, "kanjutheme"); err != nil {
		t.Fatalf("Install(kanjutheme): %v", err)
	}
	meta, err := s.mgr.Enable(ctx, "kanjutheme")
	if err != nil {
		t.Fatalf("Enable(kanjutheme) err = %v, want nil (conflict-free)", err)
	}
	if meta.Status != lifecycle.StatusEnabled {
		t.Fatalf("status = %s, want enabled", meta.Status)
	}

	if got := s.wiring.enabledSlugs(ctx); len(got) != 1 || got[0] != "kanjutheme" {
		t.Fatalf("enabled slugs = %v, want [kanjutheme]", got)
	}
	if n := totalRoutes(s.wiring.enabled(ctx)); n != 13 {
		t.Fatalf("enabled route count = %d, want 13", n)
	}
}

// testG7EnableBothThemes verifies kanjutheme and lulutheme coexist (13 + 6 = 19
// active routes) — the v11 "两个主题插件同时启用" combination.
func testG7EnableBothThemes(t *testing.T) {
	s := newStack(nil, nil)
	ctx := context.Background()

	for _, slug := range []string{"kanjutheme", "lulutheme"} {
		if _, err := s.mgr.Install(ctx, slug); err != nil {
			t.Fatalf("Install(%s): %v", slug, err)
		}
		if _, err := s.mgr.Enable(ctx, slug); err != nil {
			t.Fatalf("Enable(%s) err = %v, want nil", slug, err)
		}
	}

	if got := s.wiring.enabledSlugs(ctx); len(got) != 2 || got[0] != "kanjutheme" || got[1] != "lulutheme" {
		t.Fatalf("enabled slugs = %v, want [kanjutheme lulutheme]", got)
	}
	if n := totalRoutes(s.wiring.enabled(ctx)); n != 19 {
		t.Fatalf("enabled route count = %d, want 19", n)
	}
}

// testG7SamePathConflictRejected verifies the plugin-vs-plugin conflict: enabling
// a plugin that claims the same METHOD+path as an already-enabled plugin fails
// with plugin_route_conflict and leaves the offending plugin at status=1.
func testG7SamePathConflictRejected(t *testing.T) {
	s := newStack([]*lifecycle.Plugin{demoConflictPlugin()}, map[string]routes.Declaration{"demo": demoSamePathDecl()})
	ctx := context.Background()

	if _, err := s.mgr.Install(ctx, "kanjutheme"); err != nil {
		t.Fatalf("Install(kanjutheme): %v", err)
	}
	if _, err := s.mgr.Enable(ctx, "kanjutheme"); err != nil {
		t.Fatalf("Enable(kanjutheme): %v", err)
	}

	if _, err := s.mgr.Install(ctx, "demo"); err != nil {
		t.Fatalf("Install(demo): %v", err)
	}
	if _, err := s.mgr.Enable(ctx, "demo"); !routes.Is(err, routes.CodeConflict) {
		t.Fatalf("Enable(demo) err = %v, want plugin_route_conflict", err)
	}

	// The rejected enable must not change the status or the enabled set.
	meta, err := s.mgr.Get(ctx, "demo")
	if err != nil {
		t.Fatalf("Get(demo): %v", err)
	}
	if meta.Status != lifecycle.StatusInstalled {
		t.Fatalf("demo status after rejected enable = %s, want installed", meta.Status)
	}
	if got := s.wiring.enabledSlugs(ctx); len(got) != 1 || got[0] != "kanjutheme" {
		t.Fatalf("enabled slugs after rejection = %v, want [kanjutheme]", got)
	}
}

// testG7CoreSegmentConflictRejected verifies the core-first-segment conflict: a
// global route whose first segment is core-occupied ("rss") is rejected with
// plugin_route_conflict and never enabled.
func testG7CoreSegmentConflictRejected(t *testing.T) {
	s := newStack([]*lifecycle.Plugin{demoConflictPlugin()}, map[string]routes.Declaration{"demo": demoCoreSegDecl()})
	ctx := context.Background()

	if _, err := s.mgr.Install(ctx, "demo"); err != nil {
		t.Fatalf("Install(demo): %v", err)
	}
	if _, err := s.mgr.Enable(ctx, "demo"); !routes.Is(err, routes.CodeConflict) {
		t.Fatalf("Enable(demo) err = %v, want plugin_route_conflict", err)
	}
	meta, err := s.mgr.Get(ctx, "demo")
	if err != nil {
		t.Fatalf("Get(demo): %v", err)
	}
	if meta.Status != lifecycle.StatusInstalled {
		t.Fatalf("demo status after rejected enable = %s, want installed", meta.Status)
	}
}

// testG7InvalidShapeRejected verifies the shape check runs before any status
// change: a declaration with a non-GET/POST method is rejected with
// plugin_route_invalid and the plugin stays installed (not enabled).
func testG7InvalidShapeRejected(t *testing.T) {
	s := newStack([]*lifecycle.Plugin{demoConflictPlugin()}, map[string]routes.Declaration{"demo": demoInvalidDecl()})
	ctx := context.Background()

	if _, err := s.mgr.Install(ctx, "demo"); err != nil {
		t.Fatalf("Install(demo): %v", err)
	}
	if _, err := s.mgr.Enable(ctx, "demo"); !routes.Is(err, routes.CodeInvalid) {
		t.Fatalf("Enable(demo) err = %v, want plugin_route_invalid", err)
	}
	meta, err := s.mgr.Get(ctx, "demo")
	if err != nil {
		t.Fatalf("Get(demo): %v", err)
	}
	if meta.Status != lifecycle.StatusInstalled {
		t.Fatalf("demo status after rejected enable = %s, want installed", meta.Status)
	}
}

// testG7DisableRemovesRoutesReEnable verifies the 启停组合 regression: after both
// themes are enabled, disabling kanjutheme drops its 13 routes from the enabled
// set (leaving lulu's 6), and re-enabling restores the full 19 — all driven
// through the real lifecycle machine and route validator.
func testG7DisableRemovesRoutesReEnable(t *testing.T) {
	s := newStack(nil, nil)
	ctx := context.Background()

	for _, slug := range []string{"kanjutheme", "lulutheme"} {
		if _, err := s.mgr.Install(ctx, slug); err != nil {
			t.Fatalf("Install(%s): %v", slug, err)
		}
		if _, err := s.mgr.Enable(ctx, slug); err != nil {
			t.Fatalf("Enable(%s): %v", slug, err)
		}
	}

	meta, err := s.mgr.Disable(ctx, "kanjutheme")
	if err != nil {
		t.Fatalf("Disable(kanjutheme): %v", err)
	}
	if meta.Status != lifecycle.StatusInstalled {
		t.Fatalf("kanjutheme status after disable = %s, want installed", meta.Status)
	}

	if got := s.wiring.enabledSlugs(ctx); len(got) != 1 || got[0] != "lulutheme" {
		t.Fatalf("enabled slugs after disable = %v, want [lulutheme]", got)
	}
	if n := totalRoutes(s.wiring.enabled(ctx)); n != 6 {
		t.Fatalf("enabled route count after disable = %d, want 6", n)
	}

	if _, err := s.mgr.Enable(ctx, "kanjutheme"); err != nil {
		t.Fatalf("re-Enable(kanjutheme) err = %v, want nil", err)
	}
	if got := s.wiring.enabledSlugs(ctx); len(got) != 2 || got[0] != "kanjutheme" || got[1] != "lulutheme" {
		t.Fatalf("enabled slugs after re-enable = %v, want [kanjutheme lulutheme]", got)
	}
	if n := totalRoutes(s.wiring.enabled(ctx)); n != 19 {
		t.Fatalf("enabled route count after re-enable = %d, want 19", n)
	}
}
