// Package cachebumpshapes implements the D16 cache:bump-shapes command body
// (v11 app/common/command/CacheBumpShapes.php + CacheShapeDomainRegistry.php).
//
// The command iterates an explicit, hand-maintained registry of "cache shape"
// domains — each a Valkey counter `cachever:<domain>` that versions every
// structured cache key built over that domain — and bumps each one with the
// v11 bumpDomain write (SETNX 1 + INCR). After the bump the next request for
// any of those domains reads the advanced version, misses the old key, re-reads
// the database and re-writes the cache in the current code shape. This is the
// release-time invalidation for whole structured-array caches whose shape can
// change when a slice adds a new field: unlike the per-key TTL, it does not
// depend on anyone remembering every individual key.
//
// The registry is scoped to the domains that have a real cachever read/bump
// call site in this codebase (verified against the baseline): the seven
// searchable content modules (vod/art/manga/topic/actor/role/website, read by
// search/respcache and rebuild.Modules, bumped by vod/typebatch/websiterepeat
// writes), search + legacy-search, type, theme_display, domain_resolve and
// link. It deliberately mirrors the v11 registry's exclusions:
//
//   - `config` is NOT registered: it has its own stronger definition-fingerprint
//     defence plus the separate `config:cache-bump` command (v11
//     CacheShapeDomainRegistry class doc "为什么 config 域不登记在这里");
//   - `page` (pagewire's `cachever:page`) is a page-cache content tag bumped on
//     every content commit, not a release-time cache-shape domain, so it is not
//     registered here either.
//
// The remaining v11 registry entries (live/live_category/site_resolve/
// user_group/vod_audit_rule/player/search_hot/template_pack/plugin_market/
// template_market/legacy_provide/analytics) have no cachever read/bump call
// site in this baseline yet; they are the integrator's concern as those slices
// land, not silently invented here.
//
// Fail-closed contract (v11 CacheKey::bumpDomain is a write path that does not
// swallow errors): a SetNX/Incr failure on any domain propagates as a non-nil
// error so the command layer maps it to a non-zero exit code — the command never
// prints a fake success while the version counter did not actually advance. A
// nil Cache is ErrNilCache. The package is self-contained: the Valkey boundary
// is the Cache interface (service.go), with RedisCache (go-redis) and
// MemoryCache (tests) adapters. The schedule / console command registration is
// the integrator's serial wiring (out of scope for this slice), exactly like
// the notify:prune command body.
package cachebumpshapes
