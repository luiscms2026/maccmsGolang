// Package gbooklist is the Go rendering component for the v11
// page-builder-kit gbook_list list block (PB48).
//
// gbook_list is the guestbook message list (palette:false, palette_inject:true,
// kind content). It renders a header (title + count), one item per message
// (avatar with portrait/letter, name, relative time, content, optional official
// reply), an inline empty state, and an optional paging footer.
//
// Scope: this package owns the typed Props (title / num / paging / pageurl +
// the runtime hide_title override), the item/empty/paging render entry,
// Schema/Component metadata and component-level tests. The runtime message data
// (mac_gbook), paging (mac_paging), avatar URL (mac_url_img) and relative-time
// formatter (mac_day) are injected through Items, Context and Resolvers; nil
// seams degrade rather than fabricating data.
//
// The component id ("gbook_list") and its props schema (title / num / paging /
// pageurl) already exist in the pagebuilder kitdata (knownComponentIDs and
// componentSchemas) and in scaffold_defaults; scaffold.go places gbook_list on
// gbook pages. This package does not wire the runtime registry, page tree,
// presets, SSR first-paint, migrations, or shared partials — those are the
// integration owner's (W07) concern.
package gbooklist
