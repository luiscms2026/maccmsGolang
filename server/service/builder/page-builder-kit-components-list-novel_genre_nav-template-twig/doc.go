// Package novelgenrenav is the Go rendering component for the v11
// page-builder-kit novel_genre_nav list block (PB54).
//
// novel_genre_nav renders the novel channel capsule tab strip (palette:false,
// palette_inject:true, kind list): by default a 全部 / 小说 pair, or — when
// tabs_from_types is on and there are ≥2 top-level types — one tab per type.
//
// Scope: this package owns the typed Props (num / more_url / tabs_from_types +
// the runtime active override), the two-mode render entry, Schema/Component
// metadata and component-level tests. The top-type data (mac_top_types), tab
// URLs (mac_url_type / mac_url), the 全部 href and the module label
// (mac_module_label) are injected through Resolvers; nil seams degrade to the
// default pair.
//
// The component id ("novel_genre_nav") and its props schema (num / more_url /
// tabs_from_types) already exist in the pagebuilder kitdata (knownComponentIDs
// and componentSchemas); scaffold.go places novel_genre_nav in the novel index
// hero region. This package does not wire the runtime registry, page tree,
// presets, SSR first-paint, migrations, or shared partials — those are the
// integration owner's (W07) concern.
package novelgenrenav
