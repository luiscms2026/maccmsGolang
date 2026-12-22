// Package websitelist is the Go rendering component for the v11 page-builder-kit
// website_list list block (PB66).
//
// website_list renders a website row list (palette:false, kind content, styleMode
// peer_only): a rows wrapper with cover classes/style (with the type-cover
// override), one site_row per website, and the shared list_footer (empty state
// or paging). It is also the delegated child list for content_feed's bind
// "website".
//
// Scope: this package owns the typed Props (type / num / by / order / paging /
// pageurl / card / ratio), the type-cover override, the rows render entry,
// Schema/Component metadata and component-level tests. The website data
// (mac_website), cover macros and the shared card/footer partials are injected
// through Items and Resolvers; nil seams degrade rather than fabricating data.
//
// The component id ("website_list") and its props schema already exist in the
// pagebuilder kitdata (knownComponentIDs and componentSchemas); scaffold.go
// references website_list as the content_feed "website" bind target. This
// package does not wire the runtime registry, page tree, presets, SSR
// first-paint, migrations, or shared partials — those are the integration
// owner's (W07) concern.
package websitelist
