// Package favslisttemplate implements the Page Builder component "favs_list"
// (我的收藏列表), the Go-native counterpart of the v11 component
// page-builder-kit/components/member/favs_list/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/member/favs_list/template.twig
//   - props schema: page-builder-kit/components/member/favs_list/component.json
//   - styles:       page-builder-kit/components/member/favs_list/style.css
//   - script:       page-builder-kit/components/member/favs_list/script.js
//   - fixture:      page-builder-kit/components/member/favs_list/fixtures/default.json
//   - icons:        page-builder-kit/components/member/favs_list/icons/*.inline.twig
//     (icon-trash / icon-play-line / chevron-right / icon-fav)
//   - shared macros: page-builder-kit/twig/components.twig (lazy_img, paging)
//   - shared partials: page-builder-kit/shared/empty_state_art.twig,
//     page-builder-kit/shared/book_cover_empty.twig
//   - bridge: app/common/twig/PageBuilderMacBridge.php (mac_url_img /
//     mac_module_label / mac_type_cover / mac_day / mac_url_page),
//     app/common/twig/PageBuilderMacPaging.php (pageParam / urlPage),
//     app/common/util/TypeCover.php (mac_type_cover), and
//     app/common/service/UserRecordMemberTwigService.php (the controller that
//     assigns list / __PAGING__ / param for the /user/favs page).
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props / Schema / Component, mirroring component.json — which
// declares no designer props, props = {}), the render-time default chain
// (Normalize) plus strict validation (Validate), and the Go html/template render
// entrypoint (Render) reproducing the v11 markup: the section shell, the
// member-card header (title, record count, the clear-all button), the per-row
// member-fav list items (link, cover, type tag, title, fav-at date, the
// "go" CTA and the unfav button) and the empty state, plus the shared paging
// footer.
//
// Faithful to the v11 template:
//   - the wrapper carries data-component="favs_list" and gains the
//     favs-list--empty modifier when there are no rows;
//   - show_clear is the template's hardcoded `{% set show_clear = true %}`, so
//     the clear-all button renders whenever rows exist (and record_total's
//     count badges render whenever record_total > 0);
//   - a removed/unknown fav (empty item.name) falls back to the literal
//     "内容已下架" with data-lang/data-lang-title "content_removed", and its
//     link falls back to the literal href="javascript:;";
//   - the type tag text derives from item.type.type_name, else the module
//     default: mid 1 → 视频 (string_vod), mid 3 → 专题 (string_topic), mid 8 →
//     演员 (site_map_actor), mid 2/12 → mac_module_label(2/12) (default 小说
//     string_art / 漫画 string_manga);
//   - the per-row fav_kind class (vod/novel/manga/default), portrait modifier
//     and aspect-ratio style derive from mac_type_cover(item.type.type_id) for
//     mids 1/2/12; mid 1 additionally renders the play badge + shade and
//     data-cover-auto="shape", a resolved cover sets data-cover-auto="fit";
//   - mid 2 rows with a cover wrap the lazy image in the book-cover shell and
//     inline the book_cover_empty placeholder SVG;
//   - the fav-at date reproduces <time datetime="…date('c')…"> with the
//     mac_day visible text (Y-m-d H:i:s), both supplied through resolvers
//     (UTC default);
//   - the unfav button carries the static aria/data-* contract
//     (data-member-history-del, data-ulog-type="2", data-aria-label
//     "pb_unfav_named") and a data-lang-vars JSON payload {"name": …};
//   - the empty state inlines the shared empty_state_art SVG with the static
//     title/hint/CTA data-lang keys and links to maccms.path (default "/");
//   - the paging footer reproduces the shared paging macro with the fixed
//     favs_list opts (class "pg member-pg member-pg--favs", item_class
//     "member-pg__nav", num_class "member-pg__num", active_class "on"), shown
//     only when record_total > 0 and page_total > 1.
//
// Deliberately not modeled: the template reads param.mid into the local
// `cur_mid` (param.mid|default(0)) but never uses it — a v11 dead variable —
// so it carries no schema field here.
//
// Fidelity notes (non-functional, semantic-equivalent differences from the
// literal v11 markup):
//   - empty data-lang / data-lang-title attributes are omitted instead of
//     emitted as data-lang="" (the convention the other Go page-builder
//     components already follow; the i18n runtime treats both identically);
//   - dates default to UTC (v11's config default is Asia/Shanghai); the SSR
//     bridge supplies the site timezone through the DayFmt / ISOFmt resolvers;
//   - html/template escapes the RFC3339 offset "+" and the JSON double quotes
//     in attribute values ("&#43;", "&#34;"), which the browser decodes back to
//     the same bytes when reading the attribute.
//
// Out of scope (integrator / shared infrastructure). The resolved image URL
// (mac_url_img), the lazy placeholder (mac_lazy_placeholder), the category
// cover (mac_type_cover), the module label (mac_module_label), the date
// formatting (mac_day / |date('c')) and the page URL builder (mac_url_page)
// are SSR/theme/shared concerns: they are supplied through Resolvers and
// degrade gracefully when nil (image unchanged, empty placeholder, no cover,
// the built-in module-label defaults, UTC dates, the built-in urlPage). The
// style.css/script.js static assets and the four inline icon SVGs are
// catalogued/reproduced from the v11 sources but are not bundled as separate
// icon components here. The component is not wired into any shared registry,
// route, menu or migration, and performs no network/database/cache/filesystem
// access, so it builds and tests in a --network none container with
// GOPROXY=off.
package favslisttemplate
