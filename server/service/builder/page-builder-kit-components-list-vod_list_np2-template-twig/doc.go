// Package vodlistnp2 is the Go rendering component for the v11 page-builder-kit
// vod_list_np2 list block (PB65).
//
// vod_list_np2 is the np2-theme "热门推荐" row (palette:true, kind list,
// styleMode component): a section head (title + icon + 查看更多) and a card
// grid/hscroll/cols3 layout, with an optional 换一换 shuffle button.
//
// Scope: this package owns the typed Props (12 props), the type-pick / icon
// resolution, the card layout dispatch, the component-local icon SVG + card
// markup, Schema/Component metadata and component-level tests. The video data
// (mac_vod), the category pick (mac_top_types / pb_list_type_id), and the card
// helpers (mac_url_vod_click / mac_url_img / mac_friend_date / vod_paytag) are
// injected through Resolvers; nil seams degrade rather than fabricating data.
//
// The component id ("vod_list_np2") and its props schema already exist in the
// pagebuilder kitdata (knownComponentIDs and componentSchemas). This package
// does not wire the runtime registry, page tree, presets, SSR first-paint,
// migrations, or shared partials — those are the integration owner's (W07)
// concern.
package vodlistnp2
