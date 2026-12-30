// Package rankthemeboards is the Go rendering component for the v11
// page-builder-kit rank_theme_boards rank block (PB108).
//
// rank_theme_boards renders a list of np2_rank_board sections, one per entry of
// the theme-design rank-boards config (mac_rank_boards). It has no designer
// props.
//
// Scope: this package owns the (empty) Props, the board-list render entry,
// Schema/Component metadata and component-level tests. The board list
// (mac_rank_boards) and each np2_rank_board section are injected through
// Resolvers; nil seams degrade rather than fabricating data.
//
// The component id ("rank_theme_boards") already exists in the pagebuilder
// kitdata (knownComponentIDs; its props schema is empty); scaffold.go places it
// on rank pages. This package does not wire the runtime registry, page tree,
// presets, SSR first-paint, migrations, or shared partials — those are the
// integration owner's (W07) concern.
package rankthemeboards
