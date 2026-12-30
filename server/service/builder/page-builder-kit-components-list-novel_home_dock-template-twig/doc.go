// Package novelhomedock is the Go rendering component for the v11
// page-builder-kit novel_home_dock list block (PB55).
//
// novel_home_dock renders the novel home quick-entry dock (kind content, no
// designer props): a 排行榜 card (anchor to #nv-rank) and a 分类 card (href
// resolved from mac_top_types → mac_url_type / mac_url).
//
// Scope: this package owns the (empty) Props, the two-card render entry,
// Schema/Component metadata and component-level tests. The 分类 href is
// injected through Resolvers; nil degrades to an empty href.
//
// The component id ("novel_home_dock") already exists in the pagebuilder kitdata
// (knownComponentIDs; its props schema is empty). This package does not wire the
// runtime registry, page tree, presets, SSR first-paint, migrations, or shared
// partials — those are the integration owner's (W07) concern.
package novelhomedock
