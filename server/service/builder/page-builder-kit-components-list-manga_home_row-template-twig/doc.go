// Package mangahomerow is the Go rendering component for the v11
// page-builder-kit manga_home_row list block (PB51).
//
// manga_home_row renders a horizontal manga content row (palette:false,
// palette_inject:true, kind list): a section header (title / subtitle / 更多
// link) and a scrollable track of mc-poster cards (cover, name, meta). The
// per-by header/meta config (hits / hits_week / hits_month / time) is
// component-owned.
//
// Scope: this package owns the typed Props (by / title / subtitle / num plus the
// runtime preset / title_lang / subtitle_lang / more_url / section_id
// overrides), the by-config resolution, the card track render entry,
// Schema/Component metadata and component-level tests. The manga data
// (mac_manga), card URLs (mac_url_manga_detail / mac_url_img), the 更多 href
// (mac_top_types → mac_url_type) and the shared serial-tip / chapter-remarks
// partials are injected through Items and Resolvers; nil seams degrade rather
// than fabricating data.
//
// Note: the v11 template temporarily forces the hits_week row to an empty list
// (its "更多" target does not sort consistently); that is a data-fetch concern
// for the SSR side, not a render concern — see the W07 gaps.
//
// The component id ("manga_home_row") and its props schema (by / title /
// subtitle / num) already exist in the pagebuilder kitdata (knownComponentIDs
// and componentSchemas); scaffold.go places manga_home_row in the manga index
// content region. This package does not wire the runtime registry, page tree,
// presets, SSR first-paint, migrations, or shared partials — those are the
// integration owner's (W07) concern.
package mangahomerow
