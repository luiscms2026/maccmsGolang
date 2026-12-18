// Package content implements the D17 「对外内容检索（只读）」 orchestration
// slice: the Content index/show controller that dispatches the OpenAPI v1
// `:type` path segment (`vod|art|manga`) to the matching public read model
// (reference/domains/17-open.md §A5; v11 app/openapi/controller/Content.php).
//
//	GET /openapi/v1/content/{vod|art|manga}        → Content.index (list)
//	GET /openapi/v1/content/{vod|art|manga}/{id}   → Content.show (detail)
//
// It is a pure orchestration dispatch: the three content types reuse exactly
// the same read models as the front-site endpoints — service/vod/public for
// vod, service/catalog/publicapi for art/manga — so no query/filter/sort/
// visibility rule is duplicated or added here. The `:type` segment is normally
// constrained by the route pattern (`pattern(['type' => 'vod|art|manga'])`);
// the `default` branch still throws an explicit 404 `not_found` (never a 500)
// so a future route-pattern breakage degrades to "this type does not exist"
// instead of an internal error (the v11 fault-injection finding, recorded in
// Content.php's doc block).
//
// The list returns the pagination envelope {items, pagination} and carries the
// Content-Language value (the site language set, v11 Lang::getLangSet()); the
// HTTP adapter turns Language into the `Content-Language` response header and
// wraps the payload in the standard {status, data, trace_id} envelope (v11
// ApiResponse::paginated / ApiResponse::ok).
//
// The Endpoint wires the application-level OpenAPI authentication + quota chain
// in the fixed order the spec requires: HMAC signature + scope content:read
// (service/openapi/auth) first, then the rate-limit + daily-quota gate
// (service/openapi/quota) — mounted after auth — and only then the dispatch.
// The concrete GORM/Valkey adapters, the route registration and the trace-id /
// Content-Language header emission are the integrator's serial wiring
// (组件不等于整站).
//
// # Query boundary (art/manga list)
//
// For the art/manga dispatch, parseCatalogList enforces the v11 list contract
// at the shape/boundary layer (the Validate class + assertNoUnknownKeys):
//
//   - unknown top-level keys fail 422 (validation_failed) — the whitelists
//     mirror ArtPublicService::ALLOWED_QUERY_KEYS and
//     MangaPublicService::ALLOWED_QUERY_KEYS;
//   - page (1..1e9), per_page (1..100), type_id (1..MaxInt32), order (the v11
//     order set), sort (asc/desc) and level (v10_level) are parsed strictly —
//     a malformed or out-of-range value fails 422 rather than being truncated
//     into a different value (the first delivery's int8/int32 casts silently
//     mapped level=257 to level=1 and type_id=4294967297 to type_id=1 and
//     returned a wrong content set).
//
// # Read-model gaps (N035 service/catalog/publicapi)
//
// The public read model for art/manga (service/catalog/publicapi, task N035)
// models only a single-level filter, a subset of the v11 order values and none
// of the letter/class/tag/author/ids/tid/name/is_vip/age_rating filters. The
// content adapter accepts these v11-legal inputs at the shape layer and maps
// them as follows, so a v11-legal request is not rejected with a misleading 422
// and no value is silently truncated:
//
//   - level "all" and the multi-value level form ("1,2") map to "no level
//     filter" — the read model's single-Level filter cannot express an IN-list;
//   - order "level" and "rnd" fall back to the default order (updated_at) — the
//     read model's order whitelist does not include them;
//   - letter/class/tag/author/ids/tid/name/is_vip/age_rating are accepted but
//     not extracted (the read model does not apply them).
//
// These are N035 read-model limitations, not content-orchestration defects;
// when N035 extends ListFilter.Level to an IN-list and its order whitelist to
// level/rnd, parseCatalogList can be tightened without touching any other
// package.
//
// # Out of scope for this slice and left to the integrator
//
//   - route registration (/openapi/v1/content/:type[/:id]) and the
//     pattern(['type' => 'vod|art|manga']) constraint — the second defence line
//     is this package's default-branch 404;
//   - the app identity resolution for the quota stage (appID + daily_quota via
//     credentials.GetEffective) — expressed as the AppResolver boundary;
//   - the client identity for art/manga detail (v11 ClientIdentity::resolve),
//     passed through as the Show `identity` input;
//   - the trace-id and the {status, data, trace_id} + Content-Language header
//     rendering — the HTTP adapter's concern.
package content
