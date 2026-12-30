// Package artlist implements the Page Builder component "art_list" (文章列表),
// the Go-native counterpart of the v11 component
// page-builder-kit/components/list/art_list/template.twig plus its component.json
// props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/list/art_list/template.twig
//   - props schema: page-builder-kit/components/list/art_list/component.json
//   - fixture:      page-builder-kit/components/list/art_list/fixtures/default.json
//   - styles:       page-builder-kit/components/list/art_list/style.css
//   - script:       page-builder-kit/components/list/art_list/script.js (no-op)
//   - shared:       page-builder-kit/shared/macros.twig (pb_list_type_id /
//     pb_grid_paging_num / pb_cover_classes / pb_cover_style),
//     page-builder-kit/shared/{art_row,art_book_card,novel_home_zone_text_cols,
//     list_footer}.twig
//   - bridge:       app/common/twig/PageBuilderMacTwigExtension.php
//     (mac_type_cover / mac_type_layout / mac_layout_mode) and mac_art /
//     mac_paging.
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props (Props/Schema/Component), the query derivation (Query) and the render
// entrypoint (Render) reproducing the v11 markup. art_list renders an article
// list in one of three layouts — grid (cover cards), list (text rows), or the
// cross-category split (cover grid + text columns) — and delegates each item to
// a shared card/row partial via Resolvers.
//
// Faithful to the v11 template:
//   - by/order prefer the request params (param.by / param.order, lowercased
//     order) and fall back to the props defaults;
//   - num defaults to 8, and when paging is on and render != "list" it is
//     rounded up to a multiple of 60 (pb_grid_paging_num) with a floor of 60;
//   - type resolves via pb_list_type_id (0/"current" follow the subject's
//     category, a positive id is verbatim);
//   - text_only uses `is defined` semantics (props.text_only, else
//     render == "list"); an undefined text_only with a non-list render and a
//     positive type_id consults mac_type_layout + mac_layout_mode, which can
//     force text mode;
//   - list layout (render == "list" or text_only) renders art_row rows, adding
//     rows--art-novel-home when list_variant == "novel-home" or layout_mode
//     forced text;
//   - cross-category (type_id == 0 and text_only undefined) splits items by
//     mac_type_layout(type_id) into a cover grid (art_book_card) and a text
//     column block (novel_home_zone_text_cols);
//   - otherwise a cover grid (art_book_card) is rendered;
//   - the list_footer is always rendered (paging + empty-state) with the
//     resolved empty_title/empty_title_lang.
//
// Out of scope (integrator / shared infrastructure). The actual mac_art /
// mac_paging data fetch, mac_type_cover / mac_type_layout / mac_layout_mode and
// the shared card/row/text-cols/empty/paging partials are SSR/shared concerns,
// injected through Resolvers (nil = degraded, empty output). The component is
// not wired into any shared registry, route, menu or migration (its id and
// props schema already live in pagebuilder/kitdata.go and scaffold_defaults.go),
// and performs no network/database/cache/filesystem access, so it builds and
// tests in a --network none container with GOPROXY=off.
package artlist
