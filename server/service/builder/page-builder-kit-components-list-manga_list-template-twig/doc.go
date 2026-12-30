// Package mangalist is the Go rendering component for the v11 page-builder-kit
// manga_list list block (PB52).
//
// manga_list renders a manga cover grid (or slider row) (palette:false, kind
// content, styleMode component), optionally with a search-count header, plus the
// shared list_footer (empty state or paging). It is also the delegated child
// list for content_feed's bind "manga".
//
// Scope: this package owns the typed Props (num / type / by / order / render /
// paging / pageurl / card / ratio / empty_title / empty_title_lang), the
// by/order request-param resolution, the type-cover override, the grid/slider
// render entry, Schema/Component metadata and component-level tests. The manga
// data (mac_manga), card (manga_card), cover macros (pb_cover_classes /
// pb_cover_style), type-cover (mac_type_cover) and footer (list_footer) are
// injected through Items and Resolvers; nil seams degrade rather than
// fabricating data.
//
// NOTE: the v11 template.twig uses `props.num|default(12)` and
// `props.render|default('slider')` (and fixtures/default.json reflects that),
// which diverges from component.json (num 10, render grid) and this tree's
// scaffold_defaults (num 10, render grid). This package follows component.json +
// scaffold_defaults; the divergence is flagged for W07.
//
// The component id ("manga_list") and its props schema already exist in the
// pagebuilder kitdata (knownComponentIDs and componentSchemas); scaffold.go
// references manga_list as the content_feed "manga" bind target. This package
// does not wire the runtime registry, page tree, presets, SSR first-paint,
// migrations, or shared partials — those are the integration owner's (W07)
// concern.
package mangalist
