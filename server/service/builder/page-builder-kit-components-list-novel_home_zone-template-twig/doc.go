// Package novelhomezone is the Go rendering component for the v11
// page-builder-kit novel_home_zone list block (PB58).
//
// novel_home_zone renders the home novel category zone (palette:false,
// palette_inject:true, kind list): a single section head (title + icon + 更多)
// and a body of per-category groups — cover groups (two-row book cover grid,
// with type-cover override) or text groups (multi-column numbered list).
//
// Scope: this package owns the typed Props (type_num / row_num / by + the
// runtime title / title_key / more_url / col_num overrides), the group dispatch
// (cover grid vs text cols), Schema/Component metadata and component-level
// tests. The per-category grouping (mac_top_types + mac_art + mac_layout_mode)
// is a data-fetch concern; the render side receives already-grouped rows and the
// shared sec_head / art_book_card / novel_home_zone_text_cols partials via
// Resolvers; nil seams degrade rather than fabricating data.
//
// The component id ("novel_home_zone") and its props schema (by / row_num /
// type_num) already exist in the pagebuilder kitdata (knownComponentIDs and
// componentSchemas). This package does not wire the runtime registry, page
// tree, presets, SSR first-paint, migrations, or shared partials — those are the
// integration owner's (W07) concern.
package novelhomezone
