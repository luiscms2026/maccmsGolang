// Package query implements the D02 后台影片只读切片: the admin film list,
// detail and posters reads of VodService (v11 app/common/service/VodService.php
// ::list/detail/posters, domain spec domains/02-vod.md §F VodService::List /
// Detail plus the V12376 posters endpoint).
//
// It is the read half of VodService, kept in its own package so the write half
// (server/service/vod/entity.VodService, the single transaction owner) and this
// read half never share mutation state. The package is a Store-interface +
// MemoryStore slice only: no HTTP adapter, no cache, no Meili, no GORM adapter.
// The GORM adapter (pushing the filter into SQL) belongs to the integrator, as
// do the HTTP handler (GET /admin/vods, /admin/vods/posters, /admin/vods/{id})
// and permission checks.
//
// Behaviour pinned here, mirroring v11:
//
//   - List applies the filter whitelist (see NewFilter), excludes recycle-bin
//     rows by default (recycled_at IS NULL), sorts by the whitelisted order
//     columns (desc, id desc tiebreak), and paginates (page>=1, per_page 1..100).
//     With repeat=true the duplicate-name set is computed over the whole
//     non-recycled scope (independent of the filter), then applied on top of
//     the filtered rows — exactly v11's `name IN (SELECT name FROM vod WHERE
//     recycled_at IS NULL GROUP BY name HAVING COUNT(*) > 1)`.
//   - Detail assembles the main row plus the split tables (play/down sources
//     and urls, persons, plots, i18n) and returns 404 not_found for an unknown
//     id; a recycled row is still readable (v11: 回收站内也可读).
//   - Posters is the v11 list over status=1 && pic<>” && not recycled, filtered
//     by level scope, ordered level desc/hits desc, with the recommended_count
//     summary (per_page 1..200).
//
// Deferred to the integrator (out of this slice's data sources, recorded so a
// later wiring does not silently miss them):
//
//   - filter keys role (D03 role table), check (check_state column from a not
//     yet merged migration), pic=external (own-disk public URL prefix config)
//     and pic=sync_failed (image_sync_failure table) — see NewFilter.
//   - List item fields seo_ai_status / has_role / check_state / check_reason /
//     check_time and Detail fields tags / classes / relations (D03 taxonomy and
//     content-relation reads) — returned empty, see types.go.
//   - Detail.i18n carries only the five translatable columns present on the
//     shared entity.VodI18n model (name/sub/blurb/remarks/content); v11's
//     I18N_FIELDS adds tag/class/area/language/version/state once the write
//     model gains those columns.
//   - wd keyword matching uses a plain case-insensitive substring over name/sub
//     and actor names; the v11 繁简变体 expansion (ChineseVariants) and LIKE
//     wildcard escaping are not replicated.
//   - Detail.pic_screenshot is returned as the raw stored JSON string (the v11
//     PlayListCodec::screenshotItems decode is not replicated); Detail reuses
//     entity.Vod so a few derived columns (score/score_all/score_num/
//     share_count/hits_at/made_at) appear that v11's detail() omits.
package query
