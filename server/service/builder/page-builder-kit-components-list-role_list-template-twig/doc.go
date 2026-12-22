// Package rolelist is the Go rendering component for the v11 page-builder-kit
// role_list list block (PB61).
//
// role_list renders a role cover grid (palette:false, kind content): a bili-grid
// wrapper with cover classes/style from the shared pb_cover_classes /
// pb_cover_style macros, one role_card per role, and the shared list_footer
// (empty state or paging). It is also the delegated child list for content_feed's
// bind "role".
//
// Scope: this package owns the typed Props (num / by / order / paging / pageurl /
// card / ratio), the grid render entry, Schema/Component metadata and
// component-level tests. The role data (mac_role), cover macros and the shared
// card/footer partials are injected through Items and Resolvers; nil seams
// degrade rather than fabricating data.
//
// NOTE: the v11 template.twig uses `props.num|default(24)` and
// `props.pageurl|default('role/show')`, which diverge from component.json
// (num 12, pageurl vod/show) and fixtures/default.json. This package follows
// component.json + fixtures; the divergence is flagged for W07.
//
// The component id ("role_list") and its props schema (by / card / num / order /
// pageurl / paging / ratio) already exist in the pagebuilder kitdata
// (knownComponentIDs and componentSchemas); scaffold.go references role_list as
// the content_feed "role" bind target. This package does not wire the runtime
// registry, page tree, presets, SSR first-paint, migrations, or shared partials
// — those are the integration owner's (W07) concern.
package rolelist
