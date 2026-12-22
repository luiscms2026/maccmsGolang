// Package livelist is the Go rendering component for the v11 page-builder-kit
// live_list list block (PB49).
//
// live_list renders a live-stream grid (palette:false, kind content): a
// bili-grid wrapper with cover classes/style from the shared pb_cover_classes /
// pb_cover_style macros, one live_card per live stream, and the shared
// list_footer (empty state or paging). It is also the delegated child list for
// content_feed's bind "live".
//
// Scope: this package owns the typed Props (num / paging / pageurl / cate /
// card / ratio), the num-paging rounding and fetch-args helpers, the grid render
// entry, Schema/Component metadata and component-level tests. The live-stream
// data (mac_live_list), paging (mac_paging), cover macros and the shared
// card/footer partials are injected through Items and Resolvers; nil seams
// degrade rather than fabricating data.
//
// The component id ("live_list") and its props schema (card / cate / num /
// pageurl / paging / ratio) already exist in the pagebuilder kitdata
// (knownComponentIDs and componentSchemas) and in scaffold_defaults; scaffold.go
// references live_list as the content_feed "live" bind target. This package does
// not wire the runtime registry, page tree, presets, SSR first-paint,
// migrations, or shared partials — those are the integration owner's (W07)
// concern.
package livelist
