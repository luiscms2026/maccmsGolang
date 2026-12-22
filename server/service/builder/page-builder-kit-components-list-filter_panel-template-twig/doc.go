// Package filterpanel is the Go rendering component for the v11
// page-builder-kit filter_panel list block (PB46).
//
// filter_panel is the unified list/detail filter component. A preset (vod_show
// / art_show / manga_show / vod_type / map_index / vod_search) — or a custom
// props.rows override — selects which filter rows render; each row is one of
// six types (subtype / field / top_types / links / sort / custom) rendered as a
// bili-filter chip row. It also supports an advanced panel (more_toggle +
// advanced_rows + advanced_fields) and a 清除筛选 reset link (reset_url +
// has_active).
//
// Scope: this package owns the typed Props (preset enum + show_letter, plus the
// runtime-injected rows/advanced_rows/advanced_fields/more_toggle/reset_url/
// wrapper_class overrides), the preset → default-row mapping, the six row
// renderers, Schema/Component metadata and component-level tests. The dynamic
// option data (mac_type, mac_class, mac_area, mac_lang, mac_year, mac_letter,
// mac_top_types) and the URL/active helpers (mac_filter_row_url, mac_url_type,
// mac_url, mac_i18n_key) are runtime concerns injected through Resolvers; nil
// seams degrade to "no row" rather than fabricating data.
//
// The component id ("filter_panel") and its props schema (preset enum with the
// four component.json values, show_letter boolean) already exist in the
// pagebuilder kitdata (knownComponentIDs and componentSchemas) and in
// scaffold_defaults ("preset": "vod_show"); scaffold.go places filter_panel on
// vod/art/manga show and vod search pages. This package does not wire the
// runtime registry, page tree, presets, SSR first-paint, migrations, or shared
// partials — those are the integration owner's (W07) concern.
package filterpanel
