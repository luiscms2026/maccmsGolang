// Package vodlist is the Go rendering component for the v11 page-builder-kit
// vod_list list block (PB64).
//
// vod_list renders the video list (palette:false, kind content, styleMode
// component) in four layouts (grid / slider / list / filmstrip) with a
// cover-ratio override, optional paging, an empty state, and (on search pages)
// delegation to the art / manga / actor / website search lists. It is the
// delegated child list for content_feed's bind "vod".
//
// Scope: this package owns the typed Props (15 props incl. the scroll_arrows
// pointer), the cover override chain, the four-layout dispatch, Schema/Component
// metadata and component-level tests. The video data (mac_vod), cover macros and
// the shared card / scroll-row / paging / empty partials are injected through
// Items and Resolvers; nil seams degrade rather than fabricating data.
//
// The component id ("vod_list") and its props schema already exist in the
// pagebuilder kitdata (knownComponentIDs and componentSchemas); scaffold.go
// references vod_list as the content_feed "vod" bind target. This package does
// not wire the runtime registry, page tree, presets, SSR first-paint,
// migrations, or shared partials — those are the integration owner's (W07)
// concern.
package vodlist
