// Package sitemap is the Go rendering component for the v11 page-builder-kit
// site_map list block (PB62).
//
// site_map renders the site map (palette:false, kind list): channel panels
// (影视/漫画/小说栏目 + 站点导航 + custom navbar links) as chip links, plus a
// 最近更新 media list.
//
// Scope: this package owns the typed Props (recent_num), the channel-panel and
// recent-media render entry, Schema/Component metadata and component-level
// tests. All channel/link/media data (mac_type / mac_vod / mac_theme_design
// navbar) and the shared theme_ads / lazy_img / vod_paytag partials are
// injected through Resolvers; nil seams degrade rather than fabricating data.
//
// The component id ("site_map") and its props schema (recent_num) already exist
// in the pagebuilder kitdata (knownComponentIDs and componentSchemas). This
// package does not wire the runtime registry, page tree, presets, SSR
// first-paint, migrations, or shared partials — those are the integration
// owner's (W07) concern.
package sitemap
