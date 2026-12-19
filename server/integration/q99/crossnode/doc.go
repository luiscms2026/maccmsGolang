// Package crossnode is the Q99 M9「配置发布与页面缓存失效收敛」integration slice
// (server/integration/q99/crossnode). It proves, over two independent nodes
// that share one SQLite config database and one Valkey instance, that a config
// publish on one node converges on the other — the D01 配置发布副作用 contract
// (01-admin.md §E/G06, v11 ConfigService.php:3993-4009 + Config.php:104-125)
// exercised at the service seam instead of through the (unmounted) HTTP route.
//
// Each node composes the already-integrated contracts the same way the
// production wiring will:
//
//   - settings.Service.Update (over the shared SQLite config table via
//     settings.ConfigStore) commits the scope write;
//   - configpublish.AfterWrite then advances the `config` domain version
//     (BumpDomain), invalidates the default site's `domain:<d>` page-cache tag
//     (InvalidateTag) for template.active / comment / gbook writes, and bumps
//     the `type` domain for a lang.default change;
//   - the domain version counter and the page-cache tag sets both live in the
//     shared Valkey, so node B's next read observes the same advanced version
//     and the evicted page key — the cross-node convergence the MemoryCache
//     doubles (configpublish.MemoryCache, themedisplay.MemoryCache) explicitly
//     cannot exercise because they are not shared across processes.
//
// The settings.Service.Update → configpublish.AfterWrite call is wired here in
// the test (a per-node publish helper), because that wiring is the integrator's
// job and is not yet mounted in production; the same applies to the Valkey
// adapter for the domain version counter (BumpSeq/BumpDomain), for which this
// package provides a test-local Valkey-backed implementation satisfying
// configpublish.Cache (InvalidateTag delegates to the real cachestore Valkey
// adapter). No production route, registration or shared wiring is modified.
//
// V/G coverage (docs/reference/raw/trace.tsv, cases.tsv):
//   - V09221 PUT /admin/config/{scope} — exercised at the service layer via
//     settings.Service.Update + configpublish.AfterWrite (the HTTP route and
//     the config.update / config_scope.{scope} Casbin points are the
//     integrator's unmounted halves).
//   - TestD01/G06 配置发布副作用 — config 域版本 +1 且默认站点页面缓存失效
//     (template.active), type 域失效 (lang.default) 均跨节点断言。
//
// Fault injection: "Valkey 挂起" is injected through the test-local cache's
// failDomain hook (the same reversible failure the configpublish package's own
// MemoryCache.FailBumpDomain models): AfterWrite returns the joined error and
// the shared domain version is left unchanged — no half-update.
//
// Unwired (未接线, outside this slice's write scope — 组件不等于整站):
//   - the real HTTP route PUT /admin/config/{scope} and the
//     config.update / config_scope.{scope} permission points are NOT mounted;
//   - settings.Service.Update does not yet call configpublish.AfterWrite in
//     production (wiring is the integrator's job);
//   - there is no production Valkey adapter for the domain version counter
//     (BumpSeq/BumpDomain) — themedisplay.Cache and configpublish.MemoryCache
//     are memory-only; this package supplies a test-local one;
//   - the default-site domain list (DefaultSiteDomains) is supplied
//     synthetically by the test rather than resolved from the site table.
//
// Everything runs with synthetic data only; the Valkey logical DB is flushed at
// the start of each run and reclaimed on cleanup. No network beyond the
// isolated synthetic Valkey, no real credentials, no real config or business
// data.
package crossnode
