// Package mangagenrenav is the Go rendering component for the v11
// page-builder-kit manga_genre_nav list block (PB50).
//
// manga_genre_nav renders the manga genre capsule strip (palette:false,
// palette_inject:true, kind list): a nav of genre pills (one per manga type)
// plus a trailing "全部 ›" more pill.
//
// Scope: this package owns the typed Props (num / more_url), the pill-nav render
// entry, Schema/Component metadata and component-level tests. The genre list
// (mac_type, child → parent fallback) and the "全部" href (mac_top_types →
// mac_url_type / mac_url) are runtime concerns injected through Items and
// Resolvers; nil seams degrade to no output rather than fabricating data.
//
// The component id ("manga_genre_nav") and its props schema (num / more_url)
// already exist in the pagebuilder kitdata (knownComponentIDs and
// componentSchemas); scaffold.go places manga_genre_nav in the manga index hero
// region. This package does not wire the runtime registry, page tree, presets,
// SSR first-paint, migrations, or shared partials — those are the integration
// owner's (W07) concern.
package mangagenrenav
