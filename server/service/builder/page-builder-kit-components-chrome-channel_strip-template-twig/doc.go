// Package channelstrip implements the Page Builder component "channel_strip"
// (频道条), the Go-native counterpart of the v11 component
// page-builder-kit/components/chrome/channel_strip/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/chrome/channel_strip/template.twig
//   - props schema: page-builder-kit/components/chrome/channel_strip/component.json
//   - styles:       page-builder-kit/components/chrome/channel_strip/style.css
//   - script:       page-builder-kit/components/chrome/channel_strip/script.js
//   - fixture:      page-builder-kit/components/chrome/channel_strip/fixtures/default.json
//   - icon include: page-builder-kit/shared/component_icon.twig
//   - bridge:       app/common/twig/PageBuilderMacBridge.php
//     (mac_type / mac_top_types / mac_url / mac_url_type / mac_module_label)
//     and app/common/twig/ThemeExtension.php (mac_theme_design → navbar.type_ids,
//     channel_chip_limit).
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props/Schema, component.json "props"), the component.json-
// equivalent metadata (Component()), and the Go html/template render entrypoint
// (Render) reproducing the v11 markup: the <nav class="bili-channel"
// data-channel-nav> wrapper with a desktop row (five icon entries, the channel
// chip row, the "more" links) and a mobile tabbar + full-category overlay
// panel, plus the channel chip selection logic.
//
// Faithful to the v11 template:
//   - compact adds the bili-channel--compact modifier and switches the panel id
//     to channel-panel-compact (template.twig lines 1, 116, 119);
//   - chip_limit defaults to theme-design channel_chip_limit, then 11, and is
//     bounded to [3,20] by the props sanitizer (component.json min/max);
//   - show_icons / show_more / show_live / show_gbook / show_map default to
//     true / true / false / true / true and are distinguished by "is defined"
//     so a designer can turn them off (an explicit false is honored);
//   - type_ids (runtime-injected, not in component.json) is honored verbatim;
//     when empty it falls back to the theme-design navbar.type_ids, in which
//     case only second-level categories (type_pid > 0) occupy chip slots — the
//     top-level categories live in the top nav, not the chip row (issue #1684
//     comment in template.twig);
//   - when the selected list yields no second-level chip, the component falls
//     back to the top-level categories of module 1 (mac_top_types(1, chip_limit))
//     rather than rendering an empty strip;
//   - the current entry is marked with class "on" (and aria-current="page" on
//     the mobile tabs) by matching maccms.mid / maccms.aid / obj.type_id
//     (falling back to param.id);
//   - module entry text for 小说 / 漫画 follows the admin top-level category
//     rename via mac_module_label(mid 2 / mid 12) and drops its data-lang when
//     renamed.
//
// Icons. The five desktop icon entries use mode "img" (an <img> whose src is
// path_tpl + page-builder-components/channel_strip/icons/<name>.svg); the four
// inline fragments (chevron-down, channel-live, channel-gbook, channel-map)
// are static SVG bodies inlined here verbatim from their v11 .inline.twig
// files. Those inline fragments are also separate component slices
// (channel_strip-icons-*-inline-twig); this package does not import them —
// the template reproduces the exact wrapper markup that component_icon.twig
// emits (ts-icon ts-icon--img/inline ts-icon--<name> <class>). The five
// img-mode .svg files are embedded here (icons/*.svg, byte-faithful to the v11
// icons/*.svg) and reachable via IconSVG / DesktopIconNames / IconPaths; the
// SSR serves those bytes at /page-builder-components/channel_strip/icons/ (a
// separate Go module, so it carries its own byte-faithful copy).
//
// Out of scope (integrator / other component tasks). The actual URL shapes of
// mac_url()/mac_url_type() results, the theme design navbar/type resolution
// behind mac_type / mac_top_types / mac_theme_design, and the page-level base
// include that mounts this component are SSR/shared concerns, so Render
// receives their resolved values through Config (Types / TopTypes /
// ThemeDesign / Routes / ModuleLabels). The style.css/script.js static assets
// are catalogued in the component.json metadata but not bundled here. The props
// sanitizer already lives in server/service/builder/pagebuilder (kitdata.go
// componentSchemas["channel_strip"]); this package does not touch it or any
// shared registry, route, menu or migration, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package channelstrip
