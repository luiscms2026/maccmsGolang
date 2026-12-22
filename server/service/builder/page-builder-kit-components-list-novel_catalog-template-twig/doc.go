// Package novelcatalog is the Go rendering component for the v11
// page-builder-kit novel_catalog list block (PB53).
//
// novel_catalog is the novel channel home catalog: a top gradient big-category
// tab strip, a floating filter card (sub-category pills + sort row), an
// optional search form, an optional count line, and a horizontal list of novel
// book cards.
//
// Scope: this package owns the typed Props (num / default_by / show_search /
// show_count), the nv_url tab/pill/sort URL construction, the sort-item table,
// the render entry, Schema/Component metadata and component-level tests. The
// category/sub-category data (mac_top_types / mac_type), the novel rows
// (mac_art), and the shared card/footer partials are injected through Items and
// Resolvers; nil seams degrade rather than fabricating data.
//
// The component id ("novel_catalog") and its props schema (num / default_by /
// show_search / show_count) already exist in the pagebuilder kitdata
// (knownComponentIDs and componentSchemas). This package does not wire the
// runtime registry, page tree, presets, SSR first-paint, migrations, or shared
// partials — those are the integration owner's (W07) concern.
package novelcatalog
