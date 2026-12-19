// Package prodwiring implements the Q99 「无未替换的内部假实现」生产接线扫描门
// (production-wiring scan gate): a static checker that walks the production
// wiring directories — server/initialize/, server/router/ and server/api/v1/ —
// and detects every place a MemoryStore or a placeholder adapter still stands
// in for the real production GORM/Valkey adapter. It never lets such a point
// pass silently: each detected point is classified into exactly one of the
// three Q99 dispositions, and the uncovered ones are emitted as the
// 「未替换清单」 (unreplaced list).
//
// # What is detected
//
// Three signal kinds, in non-test .go files only (_test.go is skipped):
//
//   - KindMemoryStore (code): a production file references an in-memory test
//     substitute — a constructor call (NewMemoryStore/NewMapIndex/NewMapCache),
//     a composite literal (MemoryStore{}, []MemoryStore{},
//     map[string]MemoryStore{...}), a builtin new (new(MemoryStore)) or make
//     (make([]MemoryStore, 0)), a type conversion ((*MemoryStore)(nil)), a
//     direct type annotation in any form — var s MemoryStore, a pointer
//     *MemoryStore, a slice []MemoryStore, a map map[string]*MemoryStore, a
//     channel chan MemoryStore, a generic instantiation demo.List[MemoryStore],
//     a type alias / defined type (type alias = demo.MemoryStore), a struct
//     field (stores []*demo.MemoryStore), a function-value alias
//     (var newStore = seckill.NewMemoryStore), a type assertion
//     (x.(seckill.MemoryStore)), a type-switch case
//     (case seckill.MemoryStore:), or a method expression
//     ((*seckill.MemoryStore).Find). This is a hard masquerade and is always
//     Uncovered: an in-memory substitute wired straight into a production
//     handler can never be "covered".
//   - KindPlaceholder (comment): a comment that explicitly defers the real
//     store/dependency adapter — "ships only MemoryStore", "no GORM",
//     "GORM adapter", "GORM/Valkey", "not yet landed"/"not yet wired"/"not
//     wired yet", "MemoryStore 占位", "占位冒充", "MemoryStore for tests",
//     "integrator wires" (the "integrator wires later" placeholder),
//     "integrator implements" ("The integrator implements it against the
//     collect_run table"), "in-memory store", "in-memory stand-in", "待联调",
//     or the future/obligation/negated "replace MemoryStore" (see KindReplaced).
//     These are honest 待联调 markers, classified Uncovered unless overridden.
//   - KindReplaced (comment): a comment that says the real adapter ALREADY
//     replaces MemoryStore — only the inflected present/past forms
//     "replaces/replaced MemoryStore" count. The bare "replace MemoryStore" is
//     a deferral (future/obligation/negation), never a replaced assertion, and
//     a NEGATED "replaces/replaced MemoryStore" ("never replaces MemoryStore")
//     is likewise a deferral — surfaced Uncovered, never silently dropped.
//
// Matching is case-insensitive, so a capitalized "The Integrator wires ..."
// still matches "integrator wires".
//
// # Classification (每处的三态)
//
// For each detected point the checker asserts exactly one disposition:
//
//   - DispositionReplaced   — the real Store is already wired (replaces
//     MemoryStore); not in the unreplaced list.
//   - DispositionFailClosed — the dependency is missing and the code fails
//     closed (does not mount), marked by "fail-closed"/"不挂载"/"缺前置"/
//     "缺依赖安全失败"; not in the unreplaced list.
//   - DispositionUncovered  — honestly marked 未覆盖 with a reason; reported in
//     the unreplaced list, never silently passed.
//
// Ordering rules keep a placeholder from being silently masked:
//
//   - A deferral placeholder always beats a "replaced" assertion in the same
//     clause: "replaces MemoryStore and the integrator wires the real tables
//     later" is Uncovered, never Replaced (a contradictory half-replacement is
//     a deferral, not a completed wiring).
//   - A negated "replaces/replaced MemoryStore" is a deferral, never dropped and
//     never Replaced.
//   - The fail-closed override is clause-scoped. The comment text is split into
//     clauses on sentence-ending (. ! ? 。 ！ ？) and clause-ending (; ； , ，)
//     punctuation, on a space-delimited " / " (so "缺前置不挂载 / integrator
//     wires later" is two clauses), on a // line boundary that begins a
//     conjunction ("and"/"but"/"但"/"而"/...), and on a // line (or
//     block-comment line) whose accumulated text carries a complete fail-closed
//     action phrase ("不挂载"/"fail-closed"/"fail closed"/"缺依赖安全失败").
//     The reason-only "缺前置" keeps the clause open, so "缺前置不把\nMemoryStore
//     占位冒充生产。" stays one fail-closed clause, while "缺前置不挂载\n
//     integrator wires later" is two clauses and the placeholder stays uncovered.
//
// An in-memory substitute code reference is Uncovered regardless.
//
// # Component, not whole site
//
// This package is a self-contained checker: the scanner, the phrase lists, the
// classification and the verification tests. It does not rewire anything, does
// not register routes, and does not assert that every deferral has been
// resolved at this baseline — the honest 待联调 deferrals legitimately remain
// Uncovered and are surfaced, not fabricated. The whole-site resolution of each
// uncovered point (wiring the real GORM/Valkey adapter) belongs to the
// integrator.
//
// # Baseline evidence (re-verified against the real code)
//
//   - server/api/v1/points/coupon/handler.go:38 — "service/points/coupon
//     currently ships only MemoryStore; the integrator wires the real
//     coupon/coupon_user tables" → KindPlaceholder, Uncovered.
//   - server/api/v1/points/seckill/handler.go:41 — a seckill.Store GORM
//     adapter (not landed) → KindPlaceholder, Uncovered.
//   - server/api/v1/points/task/task.go:51 — ListStore GORM adapter not yet
//     landed → KindPlaceholder, Uncovered.
//   - server/api/v1/collect/runs/runs.go:109-110 — "The integrator implements
//     it against the collect_run table; tests use an in-memory store" →
//     KindPlaceholder, Uncovered (two clauses).
//   - server/initialize/router_biz.go:22 — "缺前置不把 MemoryStore 占位冒充生产"
//     → KindPlaceholder, FailClosed (the /admin/config slice is deliberately
//     deferred, never mounted with a MemoryStore).
//   - server/api/v1/cmsadmin/options/config_store.go:6 — "It replaces
//     MemoryStore (tests/local dev only)" → KindReplaced, Replaced.
//
// In-memory test substitutes wired into production routers (also Uncovered, the
// identity reverse-index/revocation-cache stand-ins whose production form is
// RedisIndex/BlackCache):
//
//   - server/router/cmsadmin/admin.go, server/router/cmsadmin/config.go,
//     server/router/schedules/schedules.go, server/initialize/router_biz.go —
//     identity.NewMapIndex() / identity.NewMapCache().
//
// A missing wiring directory makes Scan fail (never a silent partial scan), and
// Report.UnreplacedList renders the unreplaced list as a standalone readable
// text output with one marker per line. At this baseline there are no canonical
// MemoryStore constructions or type references in the three directories (the
// canonical MemoryStore lives in service-package test files); the
// in-memory-substitute detection is locked by the real NewMapIndex/NewMapCache
// findings and the synthetic unit tests.
package prodwiring
