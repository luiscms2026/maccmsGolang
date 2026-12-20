// Package themeads implements the Page Builder component "theme_ads"
// (主题广告位), the Go-native counterpart of the v11 component
// page-builder-kit/components/chrome/theme_ads/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/chrome/theme_ads/template.twig
//   - props schema: page-builder-kit/components/chrome/theme_ads/component.json
//   - styles:       page-builder-kit/components/chrome/theme_ads/style.css
//   - script:       page-builder-kit/components/chrome/theme_ads/script.js
//     (close handlers for double/bottom, icon1 marquee centering; never inlined)
//   - helpers:      app/common/service/ThemeAdsService.php
//     (codeOrPicHtml / doubleHtml / rowHtml / slotRows / visible) and
//     app/common/twig/ThemeExtension.php
//     (ad_code_html / ad_double_html / ad_pic_html / ad_slot_rows / ad_slot_html
//     / ads_visible).
//
// Scope. This package owns exactly one designer block (组件不等于整站): the
// chrome ad-block markup plus the component identity metadata (Component) and
// the designer props schema (Schema). The v11 template is a slot dispatcher —
// it reads props.slot and props.marquee, then for the selected slot emits a
// container that wraps a resolved ad payload ("code or picture", code first,
// picture fallback, see ThemeAdsService::codeOrPicHtml) with the structural
// markup (links, titles, close buttons, marquee/grid layout).
//
// Data split. The bridge/SSR resolves the runtime inputs and hands them to
// Render through Config:
//   - Config.Visible is the resolved ads_visible() result (v11
//     ThemeAdsService::visible, the global ads.btn tri-state with VIP hiding);
//   - Config.Ads is theme('ads') — the per-slot groups the template reads
//     (all/vod_w/vod_r/art_w/art_r/double/play/search_v);
//   - Config.Slots carries the already-filtered structured rows
//     (ad_slot_rows('banner1'|'icon1'|'bottom'|'sitejs')) — the active/expiry/
//     required-field filtering and order sorting stay in the bridge, exactly as
//     channel_strip receives pre-resolved type rows.
//
// What this package reproduces (the template's own logic, not the bridge's):
// the slot dispatch, the per-slot visibility gating (visible && group.btn &&
// payload non-empty), and the three ad-image format helpers the template calls
// inline with raw fields — codeOrPicHTML (ad_code_html), doubleHTML
// (ad_double_html) and picHTML/rowHTML (ad_pic_html, the 640px
// <picture>/<img> output with code-first fallback and lazy loading). The
// img_url bridge prefix is not reproduced: relative image paths are normalized
// to "/path" (ThemeAdsService::imageSrc default); absolute http(s) URLs pass
// through; any other scheme or a protocol-relative "//" is rejected.
//
// Faithful to the v11 template:
//   - twelve slots (all/vod_w/art_w/vod_r/art_r/double/play/banner1/icon1/
//     search_v/bottom/sitejs); an empty or unknown slot renders nothing;
//   - code slots render only when visible, the group btn is on and the resolved
//     payload is non-empty;
//   - double renders two floating rails with close buttons, size falling back
//     to 100px/300px, only LeftDiv carrying data-component/data-slot;
//   - play/search_v render the picture-or-text ad with the 广告 badge and the
//     resolved href/title (html/template URL-scheme filtering neutralizes a
//     javascript: link);
//   - banner1 renders one centered banner per row (width capped by
//     var(--wrap, 1400px));
//   - icon1 renders the marquee (props.marquee, or variant=inline with more
//     than 4 rows) or the grid (channel/grid4/inline modifier), the marquee
//     emitting the two-copy aria-hidden track;
//   - bottom renders the close button plus the row's code (or picture) HTML;
//   - sitejs emits each row's code (or picture) verbatim, no wrapper.
//
// Deliberate deviation. The v11 bottom slot picks a row with random(); the Go
// component picks the first row deterministically, because the anonymous page
// is cached and deterministic SSR output is required — ad rotation across
// multiple bottom rows is a bridge/SSR concern.
//
// Out of scope (integrator / shared infrastructure). The ads_visible()
// computation, the ad_slot_rows filtering/sorting, the img_url bridge, the
// style.css/script.js asset serving, and any registry/route/menu/sanitizer
// wiring. The component performs no network, database, cache or filesystem
// access, so it builds and tests in a --network none container with
// GOPROXY=off.
package themeads
