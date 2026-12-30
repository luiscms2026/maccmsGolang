// Package filterchips is the Go rendering component for the v11
// page-builder-kit filter_chips list block (PB45).
//
// filter_chips is a list block (palette: false, kind filter, styleMode
// peer_only) whose v11 template is a thin delegate:
//
//	{% include 'page-builder-components/filter_panel/template.twig' with {
//	  props: { preset: 'vod_type', flag: props.flag|default('show') }
//	} %}
//
// i.e. filter_chips = filter_panel with a forced preset "vod_type", which
// renders a single "subtype" row (the sub-category chips strip) with the flag
// carried from props.flag (show | type, default show). The shared
// bili-filter chip markup and the more-toggle button live in filter_panel;
// this package reproduces only the subtype-row output that filter_chips
// actually emits (it does not duplicate the full filter_panel component).
//
// Scope: this package owns the typed Props (flag), Schema/Component metadata,
// the render entry (全部 chip + subtype chips + soft 未分类 chips), and
// component-level tests. The runtime subtype data (mac_type), chip URLs
// (mac_url_type / mac_url) and active-state (obj + param) are injected through
// Resolvers; nil seams degrade to no output rather than fabricating data. The
// i18n of the fixed label is guarded by LangKnown.
//
// The component id ("filter_chips") and its props schema (flag enum
// show | type) already exist in the pagebuilder kitdata (knownComponentIDs and
// componentSchemas) and in scaffold_defaults ("flag": "show"); scaffold.go
// places filter_chips on vod/type pages. This package does not wire the
// runtime registry, page tree, presets, SSR first-paint, migrations, or shared
// partials — those are the integration owner's (W07) concern.
package filterchips
