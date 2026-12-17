// Package routediff implements the Q99 路由差集核对器 (route-difference checker):
// it reads the v11 route inventory (docs/reference/raw/routes.tsv, 1089 rows of
// 域/方法/路径 + 判定) and diffs it against the actual Go route registration
// (gin engine.Routes()), producing the three categories Q99 requires:
//
//   - 缺失 (missing): an expected route marked 核对 that is not present in the
//     actual registration. This is always reported — never silently passed.
//   - 多余 (extra): an actually-registered route that is absent from the
//     expected inventory (surplus registration).
//   - 未处置 (unhandled): an expected route whose 判定 is unrecognized and that
//     is also not mounted, i.e. no decision (mounted / excluded / negative
//     example) was ever recorded for it.
//
// The core invariant the checker enforces is the Q99 acceptance assertion
// "每条路由要么已挂载要么有显式处置（排除+负例）": every expected route must be
// either mounted, explicitly excluded (判定 = 排除旧入口 / 仅支付边界), or a
// recorded negative example (负例). A route that falls through all three is a
// verification failure, not a silent pass.
//
// # Path/method compatibility with gin (replay fixes)
//
// Two v11 syntaxes in routes.tsv do not map 1:1 onto gin and are normalized so
// the diff reflects real registration instead of false missing+extra:
//
//   - Greedy parameters. routes.tsv writes ThinkPHP greedy params as "<relpath>"
//     (rows 417–419, 866), while gin registers the catch-all "*relpath". The
//     path normalizer maps "<name>" → "*name", so the real
//     "templates/:dir/files/*relpath" registration matches the inventory's
//     "<relpath>" rows (locked by TestQ99/relpath_gin_wildcard_compatibility).
//   - RULE method. routes.tsv row 634 is "RULE /api/update/wake", ThinkPHP
//     Route::rule()'s default '*' (all methods, handler 405s non-POST). gin
//     registers no "RULE" method. RULE is treated as method-agnostic like ANY:
//     the route is mounted if its path has any registered method, and no
//     registered method on that path is "extra" (locked by
//     TestQ99/rule_directive_matches_any_method and
//     rule_directive_reported_missing).
//
// # Self-contained inventory (compile-time transcription)
//
// The 1089-row inventory is embedded as a compile-time transcription in
// inventory.go (routesTSV raw string, byte-identical to docs/reference/raw/
// routes.tsv). DefaultEntries parses it on every call, so the checker and its
// tests never read the docs/ directory at test time — the verification
// containers copy only the server module, and a checked-in .tsv file would fall
// outside the task's allowed write set (.go files only). The parser test pins
// 1089 rows, the 判定 distribution (核对 1057 / 排除旧入口 26 / 仅支付边界 6),
// the byte length and the sha256, so a transcription that drops, mangles or
// drifts from a routes.tsv update is caught, never silent.
//
// # Component, not whole site
//
// This package is a self-contained component: the diff engine, the routes.tsv
// parser, the embedded inventory, the gin registration adapter, and their
// verification tests. It does not mount or rewire the production router, does
// not register any business route, and does not assert that the whole 1089-route
// inventory is mounted at any particular baseline. The whole-site run —
// constructing the full production engine and diffing all 1089 rows against it —
// belongs to the integrator, who feeds this checker with the real
// engine.Routes() output:
//
//	Check(DefaultEntries(), FromGin(engine.Routes()), negatives)
//
// # Actual wiring at this baseline (核实真实调用点)
//
// The task-card evidence is partly stale at this baseline and was re-verified
// against the real code:
//
//   - server/router/enter.go:10-12 — RouterGroupApp still holds only
//     System/Example. Accurate.
//   - server/router/cmsadmin/enter.go:26, server/router/schedules/enter.go:29 —
//     each defines a RouterGroup type, but neither is registered into
//     RouterGroupApp. Accurate as written, yet they are NOT "unmounted": both
//     are wired through initialize.mountBizRouter.
//   - server/initialize/router_biz.go "initBizRouter 占位" — STALE. The real
//     initBizRouter and mountBizRouter mount the D01 admin, D16 schedules and
//     D17 open-app slices onto the JWTAuth-only business group, fail-closed on
//     missing DB/AES key. The D01 config slice (GET/PUT /admin/config/:scope)
//     is deliberately deferred (depends on the wave10 T19 config Store, not
//     dispatched), so mountBizRouter mounts only AdminRouter, not ConfigRouter.
//   - "无 openapp 路由组" — Accurate in the narrow sense: openapp is mounted via
//     mountOpenAppRouter (initialize/router_biz.go), not as a RouterGroupApp
//     member.
//
// Because the literal negative examples ("schedules 未挂载", "openapp 缺路由组")
// no longer hold against the real engine, the negative-example test uses a
// synthetic gin registration built from the real manifest rows (extracted from
// DefaultEntries, not hand-coded) that deliberately omits the schedules and
// open-app families, proving the checker reports them as missing instead of
// silently passing. The open-app family also has one genuinely unmounted row in
// the real code (GET /admin/open-apps/:id/usage), which the positive example
// surfaces as an unexpected gap.
//
// # Evidence and coverage (V/G recording)
//
// V coverage: the 1089 routes.tsv rows are the per-route evidence (each carries
// a v11 路由证据 line, e.g. app/admin/route/route.php:12). ParseRoutesTSV reads
// all of them and preserves 域/应用/方法/路径/判定; the tests assert exactly
// 1089 rows, the 判定 distribution and the transcription fingerprint.
//
// G coverage: the Q99 "路由差集" checklist item (issues.md Q99 "路由差集 ... 逐项
// 有处置和证据") is exercised through the positive example (real manifest rows
// all hit), the negative example (schedules/open-app families reported as
// missing, never silently passed), the explicit-disposition (排除 + 负例) slice,
// the gin wildcard/RULE compatibility slices, and the gin-adapter slice.
//
// Unwired items (as of this baseline): only the System/Example GVA routes and
// the D01 admin, D16 schedules and D17 open-app management slices are wired onto
// the production engine (server/initialize/router_biz.go mountBizRouter); the
// D01 config slice is deliberately deferred. The rest of the 1089 inventory
// (vod/catalog/search/trade/collect/social/live/ai/ops/web/SSR/theme/plugin
// routes) is not yet mounted and is expected to surface as missing when the
// whole-site diff is run. This package does not fabricate those mounts.
package routediff
