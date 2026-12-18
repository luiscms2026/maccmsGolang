// Package respcache implements the D04 search response-cache Valkey adapter:
// the real production wiring for service.ResponseCache (v11
// SearchService::search's dataCache->get/put over the domain-cache key,
// app/common/service/SearchService.php:317/321/329). It is the missing
// first-level (Valkey) cache of TestD04/G03 — the second-level vod_search cache
// (l2cache) and the orchestration slice (service) already exist, but until this
// package there was no Valkey adapter and the service degraded to the in-memory
// test double (service.nopCache) or the integrator's Cache:nil (contract1104).
//
// The adapter is a narrow Get/Set boundary: the orchestrator owns the JSON
// encode/decode, the key normalization (lang + normalized wd/module/page/
// per_page hashed by service.responseCacheKey) and the TTL decision
// (min(VOD_PUBLIC_MAX_TTL_SECONDS, data_ttl) via service.responseTTL). This
// package adds the two version segments the orchestrator deliberately leaves to
// the integrator (service.service.go:116 "with the content-domain version
// suffix"), plus the Valkey I/O with the fail-silent degradation contract.
//
// Key format (v11 CacheKey::make, app/common/util/CacheKey.php):
//
//	<prefix>search:v<ver>:<lang>:index:<sha256>:cv<contentHash>
//
// The orchestrator hands over the version-less suffix
// "search:<lang>:index:<sha256>" (service.responseCacheKey). This package then:
//
//  1. reads the search domain's cache version (GET cachever:search, the same
//     cachever read as recommendflow.RedisVersion.Version) and re-emits the key
//     with the v<ver> segment inserted — a bumpDomain('search') (v11 #1700 type
//     status change, appendCollectedVod) invalidates every response-cache entry
//     for that domain on the next read; and
//  2. reads the seven content-domain cache versions (cachever:vod, cachever:art,
//     cachever:manga, cachever:topic, cachever:actor, cachever:role,
//     cachever:website — v11 SearchService::MODULES / issue #1698
//     versions($modules)) and folds them into the :cv<contentHash> suffix — a
//     bumpDomain on any content domain therefore invalidates the search response
//     cache, exactly as v11 #1698 requires ("内容写操作 bumpDomain 即失效").
//
// Both version reads reuse the recommendflow.Version interface (satisfied by
// recommendflow.RedisVersion) so the integrator shares one cachever reader
// across the search slices instead of building a second reader here. The search
// domain version slots into the v<ver> position; the content-domain versions are
// folded into a sha256 suffix because the orchestrator's hash is already fixed
// (the raw wd/modules/page/per_page are not visible to this boundary, so the
// versions cannot be re-hashed inside service.responseCacheKey's payload — the
// same invalidation outcome is achieved by suffixing the key).
//
// Failure contract (v11 CacheKey::get/put/currentVersion degrade, CacheKey.php
// class doc):
//
//   - Get: a missing key (redis.Nil) and any Valkey failure both report
//     found=false with no error, so the orchestrator falls through to the MySQL
//     rebuild (v11 "读失败按未命中处理，交由调用方直接查库").
//   - Set: a Valkey failure is logged and silently abandoned — the already
//     computed response is never blocked (v11 "写失败静默放弃，不阻断响应").
//   - Version read: a failure or non-positive value reads as the safe baseline
//     1 and never writes back (v11 currentVersion degrade; the read path never
//     writes back).
//
// Wiring is the integrator's job (component ≠ whole site). This package does
// not: register routes/HTTP adapters, construct the shared go-redis client or
// the project/environment/site prefix, call bumpDomain (the write side), batch
// the per-domain version reads into one MGET (v11 versions() does one round
// trip; here each domain is one GET via the shared Version reader), or memoize
// the version read at the request level (v11 #1824 L0). Those remain serial
// integrator work outside this package's write scope.
package respcache
