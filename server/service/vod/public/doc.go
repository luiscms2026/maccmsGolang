// Package public implements the D02 前台/内部 API 影片只读切片: the public
// film list and detail reads of VodPublicService (v11 app/common/service/
// VodPublicService.php ::list at :241 and ::detail at :301, domain spec
// domains/02-vod.md §F VodPublicService::List / Detail, and the trace.tsv
// entries V15498 GET /api/vods and V15716 GET /api/vods/{id}).
//
// It is a Store-interface + MemoryStore slice only: no HTTP adapter, no cache,
// no Meili, no GORM adapter. The GORM adapter (pushing visibility/filters/
// sort/pagination into SQL) belongs to the integrator, as do the HTTP handler
// and the DataCache read/write keyed by FilterCacheKey.
//
// Behaviour pinned here, mirroring v11:
//
//   - Visibility: only status==1 (已审) AND recycled_at IS NULL rows are ever
//     read. List silently excludes anything else; Detail returns ErrNotFound
//     (404 not_found) for both an unknown id and an invisible row — v11 does
//     not distinguish the two.
//   - List enforces the exact query-key whitelist (ALLOWED_QUERY_KEYS) and the
//     VodPublicListValidate shape rules (type_id>0, letter/level/year/tid
//     regex, order/sort enum, page 1..1e9, per_page 1..100): anything else is
//     ErrValidationFailed (422). It then filters, orders (order column +
//     id desc tiebreak, or rnd shuffle), and paginates, returning {items,
//     total, page, per_page}.
//   - The list cache key is FilterCacheKey: sha256 over the JSON of the
//     sorted normalized filter set + page + per_page — the "列表按过滤白名单
//     组键" contract (v11 filterCacheRest). The DataCache read/write and the
//     VOD_PUBLIC_MAX_TTL_SECONDS=600 hard cap are the integrator's wiring.
//   - i18n: name/sub/remarks (list) and content/blurb (detail) use v11 pick()
//     — a non-default language without a usable translation falls back to the
//     default language and sets the matching *_fallback flag to true.
//   - Detail assembles the visible main row plus persons (grouped by role),
//     plots (nid asc) and the i18n enrichment.
//
// Deferred to the integrator (out of this slice's data sources, recorded so a
// later wiring does not silently miss them):
//
//   - The type_id list gate (403 forbidden) — D08 member group UserAccessService.
//   - Visibility exclusions: disabled types (D03 TypeVisibilityService),
//     popedom_filter and the kanjutheme midnight category exclusion (D08/D07).
//   - class/tag cross-table filters and the Detail tags/classes fields — D03
//     taxonomy tables (content_class/class, content_tag/tag).
//   - The Meili recall path for the wd keyword and the 繁简变体 expansion
//     (ChineseVariants) — D04.
//   - Detail play_sources/down_sources (needs D03 player/downloader dict
//     enrichment and the D08/D18 present() access gating), access_restricted,
//     trysee_minutes and purchase — D03/D08/D18.
//   - The area/lang/state/version i18n overlay and tag/class i18n: those
//     columns exist on the v11 vod_i18n table (migration
//     20261010110001_add_v10_fields_to_content_i18n) but not yet on the shared
//     entity.VodI18n write model.
//   - DisplayText::decodePlainStoredEntities on sub (HTML-entity decode).
//   - appendCardPaytagFields (vod_points/vod_points_play/type_is_vip_exclusive)
//     — D18/D08.
//   - The rnd random window narrowing (ContentListRandom) — this slice does a
//     plain shuffle.
//   - 503 dependency_unavailable for storage/DataCache failures — the HTTP
//     adapter maps Store errors, which this slice propagates unchanged.
package public
