// Package section implements the Page Builder kit component "section"
// (分区容器 + 标题/图标/排序/更多 头), the Go-native, self-contained
// counterpart of the v11 designer-block template
// page-builder-kit/components/layout/section/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:  page-builder-kit/components/layout/section/template.twig
//   - component: page-builder-kit/components/layout/section/component.json
//   - assets:    style.css (declared in component.json assets.css, loaded
//     out-of-band by the page shell) and script.js (a static `(function(){})()`
//     stub, never executed server-side)
//   - head:      page-builder-kit/shared/sec_head.twig (title/icon/more/sort
//     header, inlined below)
//   - icon:      page-builder-kit/shared/component_icon.twig (mode "img" for
//     the head icon, mode "inline" for the sort-link icons)
//   - macro:     page-builder-kit/shared/macros.twig pb_section_more_url
//     (derives the 更多 link from the first body child block)
//   - bridge:    app/common/twig/PageBuilderMacBridge.php (mac_url / mac_url_type
//     / mac_top_types / mac_lang_default / mac_i18n_key),
//     app/common/twig/ThemeExtension.php (type_vod_length_sort), and the shared
//     page_builder/block.twig include (renders each body child block).
//
// Scope of this slice (组件不等于整站 — a component is not the whole site):
//
//   - the component identity (id/label_key/category/kind/palette/styleMode/
//     peer_styles/slots/assets) and the props schema (title, title_mode,
//     title_key, icon, variant, more_url, show_more, head_sort, sort_route),
//     mirroring component.json field-for-field;
//   - Render, which turns designer props + the resolved obj/param context +
//     the body child blocks into the render model, reproducing the
//     template.twig `{% set %}` chain (variant, title_mode/title, sec_id,
//     the more-link derivation, the sort-link list, the icon mapping);
//   - the `<section class="bili-sec[--card]">` fragment: the optional
//     `<h2 class="bili-sec__head">` (icon + title + sort nav or 更多 link) and
//     the `<div class="bili-sec__body">` that mounts each body child block.
//
// Faithful to the v11 template:
//   - the head renders only when the section title is non-empty or an icon is
//     set (the outer `{% if _sec_title or show_icon %}` guard);
//   - variant defaults to "plain" and adds the bili-sec--card modifier when
//     "card" (props.variant|default('plain'));
//   - title_mode defaults to "custom"; when "type_name" the title resolves to
//     obj.type_name, falling back to the custom title, then to the literal
//     "分类内容" (with the fallback i18n key string_type_content) when all are
//     empty, and the section id becomes the constant "pb-type"; otherwise the
//     id is "pb-" + (title || title_key || "sec") with spaces → "-" and
//     lowercased;
//   - show_more uses `is defined ? value : true` (not `|default`), so an
//     explicit false turns the 更多 link off while an absent key defaults on;
//   - the 更多 link is derived first from body[0] via pb_section_more_url
//     (Resolvers.MoreURL), then from props.more_url via mac_url (Resolvers.URL),
//     with the art/show + art/type special case (mac_top_types(2,1) first →
//     mac_url_type(.../show) else mac_url('art/search')); it renders only when
//     no sort links are present and the title is non-empty (sec_head's
//     `{% elseif more_url and title %}`);
//   - head_sort ∈ {vod_show, vod_index, content_show} builds the sort nav:
//     the hits_week/hits_month (and hits for vod_show/content_show) options,
//     plus the episodes/duration option appended per type_vod_length_sort
//     (Resolvers.LengthSort: "episodes"/"duration", "hide" suppresses it);
//     each link's active state is cur_by == option value and the order toggles
//     desc↔asc, defaulting to desc (param.by/param.order);
//   - the head icon maps fire→star, book→channel-manga, collection→channel-topic,
//     bar-chart→channel-rank, newspaper→channel-gbook, broadcast→channel-live
//     (with the icon modifier type/hot/art/c2), rendered in "img" mode from
//     path_tpl + page-builder-components/section/icons/<name>.svg; the sort
//     icons are inlined "inline" SVG bodies (sort-hits-week/month/hits/duration/
//     episodes) taken verbatim from their .inline.twig files.
//
// Out of scope / not wired here (deferred to the integrator):
//
//   - the actual URL shapes behind mac_url / mac_url_type / mac_top_types and
//     the type_vod_length_sort result are SSR/bridge concerns, injected through
//     Resolvers (nil resolver = shared data unavailable: empty more-link/hrefs,
//     no length-sort option, no i18n key resolution — the same degradation
//     contract as channel_strip/actor_detail);
//   - pb_section_more_url (macros.twig) is a shared macro, injected through
//     Resolvers.MoreURL rather than re-implemented here;
//   - the child blocks are rendered by the shared page_builder/block.twig
//     include, injected through Resolvers.RenderChild (which owns escaping and
//     must emit already-safe HTML; its output is injected verbatim);
//   - mac_lang_default / mac_i18n_key (strings_zh lookups) are shared i18n
//     concerns, injected through Resolvers.LangDefault / Resolvers.I18nKey;
//   - style.css / script.js are static peer assets, never executed or bundled
//     here;
//   - the designer catalog / block sanitizer registration: the component id and
//     props schema already live in pagebuilder/kitdata.go (knownComponentIDs +
//     componentSchemas["section"]) and scaffold_defaults.go ("section" =>
//     {"variant":"plain","title":"","more_url":"vod/index"}); this package is the
//     render/schema twin and touches no shared registry, menu, route or
//     migration.
//
// The schema and renderer are pure in-memory (deterministic, no
// network/filesystem/database/cache access), so they build and test in a
// --network none container with GOPROXY=off.
package section
