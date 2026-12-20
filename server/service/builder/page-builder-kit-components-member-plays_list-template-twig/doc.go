// Package playslisttemplate implements the Page Builder component "plays_list"
// (播放记录列表), the Go-native counterpart of the v11 component
// page-builder-kit/components/member/plays_list/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/member/plays_list/template.twig
//   - props schema: page-builder-kit/components/member/plays_list/component.json
//   - styles:       page-builder-kit/components/member/plays_list/style.css
//   - script:       page-builder-kit/components/member/plays_list/script.js
//     (delete/clear are handled by mac-theme-chrome.js; no component script)
//   - fixture:      page-builder-kit/components/member/plays_list/fixtures/default.json
//     ({"props": {"show_clear": true}, "context": []})
//   - icons:        page-builder-kit/components/member/plays_list/icons/*.inline.twig
//     (icon-trash / icon-play-line / icon-book / icon-history)
//   - shared macros: page-builder-kit/twig/components.twig (lazy_img, paging)
//   - shared partial: page-builder-kit/shared/component_icon.twig (ts-icon wrapper)
//   - bridge: app/common/twig/PageBuilderMacBridge.php (mac_url_img /
//     mac_module_label / mac_type_cover / mac_day / mac_url_page),
//     app/common/twig/PageBuilderMacPaging.php (pageParam / urlPage),
//     app/common/util/TypeCover.php (mac_type_cover), and the controller that
//     assigns list / __PAGING__ for the /user/plays page.
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props / Schema / Component, mirroring component.json — a single
// show_clear boolean, default true), the render-time default chain (Normalize)
// plus strict validation (Validate), and the Go html/template render entrypoint
// (Render) reproducing the v11 markup: the section shell, the desktop header
// (title + the clear-all button), the per-row play-record items (thumb with
// the watch-percentage or the play badge, the title, the type tag, the
// "第N集 · 已看 M/N 集" episode badge, the mid 2/12 "第N章/第N话" ordinal,
// the position/time meta, the watch-progress bar, the continue/delete actions)
// and the empty state, plus the shared paging footer.
//
// Faithful to the v11 template:
//   - the wrapper carries data-component="plays_list";
//   - show_clear is the designer prop (component.json default true, read as
//     `p.show_clear is defined ? p.show_clear : true`), so the clear-all button
//     renders whenever rows exist and show_clear is not explicitly false;
//   - an unknown content (empty item.name) falls back to the literal "未知内容"
//     with data-lang/data-lang-title "unknown_content", and its link falls back
//     to the literal href="javascript:;";
//   - the type tag text derives from item.type.type_name, else the module
//     default: mid 1 → 视频 (string_vod), mid 3 → 专题 (string_topic),
//     mid 2/12 → mac_module_label(2/12) (default 小说 string_art / 漫画
//     string_manga). Unlike favs_list, plays_list does NOT map mid 8 (actor);
//   - the watch percentage (pct) is ulog_watch_progress when > 0, else
//     round(ulog_point*100 / ulog_duration) with the sub-1-percent floor of 1,
//     then clamped to [0, 100]; pct > 0 renders the thumb-progress and the
//     progress bar (role=progressbar, aria-valuenow, data-lang-vars {"pct"}),
//     a vod row with pct == 0 renders the play badge;
//   - when pct == 0 and ulog_point > 0, the position renders as the "已看
//     H:MM:SS / M:SS" text (no percentage), per the template's watched_at
//     derivation;
//   - the episode badge (issue #1640) renders only when episode.name is
//     non-empty and episode.total > 1, as "NAME · 已看 DONE/TOTAL 集" with
//     data-lang-vars {"done","total"} and done = episode_watched (explicit,
//     else episode.watched);
//   - the mid 12 "第N话" / mid 2 "第N章" ordinal renders only when
//     ulog_nid > 0 and not (single episode && nid <= 1);
//   - the play_kind class (vod/novel/manga/default), portrait modifier and
//     aspect-ratio style derive from mac_type_cover(item.type.type_id) for
//     mids 1/2/12; mid 1 additionally sets data-cover-auto="shape", a resolved
//     cover on another mid sets data-cover-auto="fit";
//   - the continue action uses the play icon + 继续播放 (string_jxbofang) for
//     mid 1, else the book icon + 继续阅读 (string_continue_read);
//   - the delete button carries data-member-history-del, data-ulog-id,
//     data-ulog-type="4", and a data-ulog-ids="a,b,c" attribute when
//     ulog_group_ids has more than one entry;
//   - the <time datetime> reproduces Twig |date('c') and the visible mac_day
//     text, both supplied through resolvers (UTC default);
//   - the empty state inlines the icon-history SVG with the static
//     title/hint/CTA data-lang keys and links to maccms.path (default "/");
//   - the paging footer reproduces the shared paging macro with the fixed
//     plays_list opts (class "pg member-pg member-pg--plays", item_class
//     "member-pg__nav", num_class "member-pg__num", active_class "on"), shown
//     only when rows exist and record_total > 0 and page_total > 1.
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
package playslisttemplate
