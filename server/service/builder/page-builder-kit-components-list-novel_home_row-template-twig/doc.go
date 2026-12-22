// Package novelhomerow is the Go rendering component for the v11
// page-builder-kit novel_home_row list block (PB57).
//
// novel_home_row renders a horizontal novel row (palette:false,
// palette_inject:true, kind list) with presets hot / new / finish: a section
// header (title / subtitle / 更多 link) and a scrollable track of nv-book cards.
//
// Scope: this package owns the typed Props (preset / title / subtitle / num plus
// the runtime by / title_lang / subtitle_lang / section_id overrides), the
// per-preset config resolution, the card track render entry, Schema/Component
// metadata and component-level tests. The novel data (mac_art), card URLs
// (mac_url_art_detail / mac_url_img), the 更多 base href (mac_top_types →
// mac_url_type / mac_url) and the chapter-remarks partial are injected through
// Items and Resolvers; nil seams degrade rather than fabricating data.
//
// The component id ("novel_home_row") and its props schema (preset / title /
// subtitle / num) already exist in the pagebuilder kitdata (knownComponentIDs
// and componentSchemas). This package does not wire the runtime registry, page
// tree, presets, SSR first-paint, migrations, or shared partials — those are the
// integration owner's (W07) concern.
package novelhomerow
