// Package plotlist is the Go rendering component for the v11 page-builder-kit
// plot_list list block (PB60).
//
// plot_list renders a grid of plot cards (thumb + episode badge + title) with
// optional paging, or an empty state (palette:false, kind list).
//
// Scope: this package owns the typed Props (num / paging *bool / pageurl), the
// card grid render entry, Schema/Component metadata and component-level tests.
// The plot data (mac_vod), card URL (mac_url_plot_detail), and the shared
// lazy-img / episode-remarks / paging / empty_state partials are injected
// through Items and Resolvers; nil seams degrade rather than fabricating data.
//
// The component id ("plot_list") and its props schema (num / paging / pageurl)
// already exist in the pagebuilder kitdata (knownComponentIDs and
// componentSchemas). This package does not wire the runtime registry, page
// tree, presets, SSR first-paint, migrations, or shared partials — those are the
// integration owner's (W07) concern.
package plotlist
