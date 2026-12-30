// Package paging is the Go rendering component for the v11 page-builder-kit
// paging fragment (PB59).
//
// paging renders the shared pagination nav (edge first/last, prev/next arrows,
// numbered pages with ellipsis, and a jump field). It reads the mac_paging
// result (Pg) and the per-page URL (mac_url_page); the chevron icons are
// inlined (the component ships its own chevron-right icon).
//
// Scope: this package owns the typed Props (class), the numbered-page list
// (with leading/trailing ellipsis), the render entry, Schema/Component metadata
// and component-level tests. The mac_paging result and mac_url_page are injected
// through Config.Pg and Resolvers; nil seams degrade rather than fabricating
// data.
//
// The component id ("paging") and its props schema (class) already exist in the
// pagebuilder kitdata (knownComponentIDs and componentSchemas). It is a shared
// fragment consumed by list_footer, not placed by the scaffold. This package
// does not wire the runtime registry, page tree, presets, SSR first-paint,
// migrations, or shared partials — those are the integration owner's (W07)
// concern.
package paging
