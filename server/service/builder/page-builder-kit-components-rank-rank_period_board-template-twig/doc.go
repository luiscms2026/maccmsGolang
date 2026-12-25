// Package rankperiodboard is the Go rendering component for the v11
// page-builder-kit rank_period_board rank block (PB107).
//
// rank_period_board renders a day/week/month tab switcher plus three rank_list
// panels (one per period).
//
// Scope: this package owns the typed Props (title / type / num / period / mid /
// hide_title), the period clamp + tab/panel dispatch, Schema/Component metadata
// and component-level tests. The rank base URL (mac_url('label/rank')) and the
// rank_list panels are injected through Resolvers; nil seams degrade rather than
// fabricating data. The three period panels delegate to the rank_list component
// (PB106).
//
// The component id ("rank_period_board") and its props schema already exist in
// the pagebuilder kitdata (knownComponentIDs and componentSchemas). This package
// does not wire the runtime registry, page tree, presets, SSR first-paint,
// migrations, or shared partials — those are the integration owner's (W07)
// concern.
package rankperiodboard
