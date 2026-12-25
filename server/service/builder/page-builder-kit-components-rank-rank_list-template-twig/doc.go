// Package ranklist is the Go rendering component for the v11 page-builder-kit
// rank_list rank block (PB106).
//
// rank_list renders a ranked content list (top cover cards for vod/manga,
// text-only rows for art) plus an optional "点赞最多" fill grid (vod/manga only).
//
// Scope: this package owns the typed Props (title / type / num / period / fill /
// fill_num / mid + runtime hide_title/title_lang/type_name), the period→sort-key
// and title default chains, the ranked-ol + fill-grid render entry,
// Schema/Component metadata and component-level tests. The ranked data
// (mac_vod / mac_art / mac_manga), card URLs (mac_url_vod_click /
// mac_url_art_detail / mac_url_manga_detail), cover (mac_url_img /
// mac_type_cover) and the shared chapter/episode-remarks partials are injected
// through Items and Resolvers; nil seams degrade rather than fabricating data.
//
// The component id ("rank_list") and its props schema already exist in the
// pagebuilder kitdata (knownComponentIDs and componentSchemas); scaffold.go
// places rank_list via sectionWithRank. This package does not wire the runtime
// registry, page tree, presets, SSR first-paint, migrations, or shared partials
// — those are the integration owner's (W07) concern.
package ranklist
