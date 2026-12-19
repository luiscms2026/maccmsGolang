// Package adsgrid implements the PageBuilder component "ads_grid" (广告 · 十宫
// 格), the Go-native counterpart of the v11 component
// page-builder-kit/components/chrome/ads_grid/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:      page-builder-kit/components/chrome/ads_grid/template.twig
//   - props schema:  page-builder-kit/components/chrome/ads_grid/component.json
//   - styles:        page-builder-kit/components/chrome/ads_grid/style.css
//   - script:        page-builder-kit/components/chrome/ads_grid/script.js
//     (markup-driven; no runtime behaviour, see script.js comment)
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props (Props) with defaults/validation, the component.json-equivalent schema
// (Schema/Meta/Component), and the Go html/template render entrypoint (Render)
// that reproduces the v11 markup for the ads grid.
//
// Faithful to the v11 template:
//   - variant==splash with no items (or an explicit empty array) falls back to
//     the theme-level partial html/lib/np2_home_ads.twig in v11; that partial
//     is a shared theme bundle, not this component's own template, so it is
//     intentionally not duplicated here and renders nothing at this level;
//   - items unset (nil) falls back to the ten built-in example slots (empty
//     cover, with lang keys); an explicit empty slice renders nothing;
//   - at most 10 items are iterated (v11 `items|slice(0, 10)`); items whose
//     label and cover are both empty are skipped (and do not advance the tile
//     colour cycle, mirroring `{% set n = n + 1 %}` only on rendered items);
//   - href "/" is treated as empty; an empty href resolves from the item id to
//     a fixed route (user/index, label/rank, manga/index, art/index, user/buy,
//     vod/index), or in splash mode from the topic/type feed at the loop index;
//   - a non-splash caption longer than 4 runes is truncated to 4 runes; a
//     caption is only emitted when the label is non-empty;
//   - http:// and https:// hrefs get target="_blank" rel="noopener noreferrer";
//   - the tile colour cycles c1..c5 by rendered-item count ((n%5)+1);
//   - covers keep http/https/"/"/asset/page-builder-components prefixes, are
//     prefixed with the theme asset base for the asset-like prefixes, and go
//     through the image URL resolver otherwise;
//   - data-lang is emitted only for the built-in example slots whose caption
//     was not truncated and whose i18n key exists (v11 mac_i18n_key).
//
// Out of scope (integrator / shared infrastructure). The v11 template delegates
// to shared helpers: the splash fallback partial html/lib/np2_home_ads.twig,
// mac_url / mac_url_img / mac_url_topic_detail / mac_url_type / mac_i18n_key,
// and the theme asset base maccms.path_tpl. These are SSR/theme/i18n concerns,
// not this component's own template, so they are supplied through Resolvers at
// render time (nil means "shared data unavailable", the same degraded fallback
// the v11 template produces with empty feed data). The component is not wired
// into any shared registry, route, menu or the pagebuilder sanitizer (whose
// ads_grid schema lives in server/service/builder/pagebuilder/kitdata.go and
// sanitizeAdsGridItems in sanitize.go), and it performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package adsgrid
