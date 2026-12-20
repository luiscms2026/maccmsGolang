// Package artdetailtemplate implements the Page Builder kit component
// "art_detail" (文章详情 hero + 目录 + 剧情介绍), the Go-native,
// self-contained counterpart of the v11 designer-block template
// page-builder-kit/components/detail/art_detail/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:  page-builder-kit/components/detail/art_detail/template.twig
//   - component: page-builder-kit/components/detail/art_detail/component.json
//   - assets:    style.css (linked by the template) and script.js (declared in
//     component.json)
//   - shared:    page-builder-kit/shared/macros.twig (pb_cover_classes /
//     pb_cover_style), page-builder-kit/shared/chapter_remarks.twig,
//     page-builder-kit/shared/component_icon.twig,
//     page-builder-kit/shared/book_cover_empty.twig
//   - bridge:    app/common/twig/PageBuilderMacBridge.php (mac_txt_merge /
//     mac_url_img / mac_url / mac_url_type / mac_day / mac_module_label /
//     mac_user_fav_id / mac_user_like_id / mac_content_like_count),
//     app/common/util/TypeCover.php (mac_type_cover), V10UrlBuilder / artReadLink.
//
// Scope of this slice (组件不等于整站 — a component is not the whole site):
//
//   - the component identity (id/label_key/category/kind/palette/peer_styles/
//     assets) and the props schema (show_toc/show_intro booleans default true,
//     card enum poster-h/poster-v default poster-v, ratio string default
//     "default"), mirroring component.json field-for-field;
//   - Resolve, which turns designer props + the resolved obj context + the ad
//     slot HTML + the breadcrumb/site crumb + the optional mac_* bridges into
//     the render model, reproducing the template.twig `{% set %}` chain
//     (page_total, read_url, show_cover/has_cover/cover, intro_raw, keyword
//     tags, hero_stats, hero_meta, favourite/like state, cover classes/style);
//   - Render, which executes a restricted Go html/template producing the
//     `<div class="pb-art-detail cinema-stage …" data-component="art_detail">`
//     fragment: the cinema hero (poster/backdrop, breadcrumb, title, type +
//     keyword tags, stats, meta, intro teaser, read progress, read/favourite/
//     like actions), the four theme_ads slots, the 剧情介绍 panel and the
//     chapter TOC (or the raw body when there is no page list).
//
// Faithful to the v11 template:
//   - the component renders nothing when obj.art_id is 0 (the outer
//     `{% if obj.art_id|default(0) %}` guard);
//   - show_toc / show_intro / show_cover use `is defined ? value : true` (not
//     `|default`), so an explicit false turns the section off while an absent
//     key defaults on;
//   - the hero stats are built in order hits (阅读) → ch (章); there is no "up"
//     stat — the like count lives in the separate like button;
//   - the keyword tags are mac_txt_merge(art_class, art_tag) split on comma,
//     sliced to the first 4, trimmed, and drop empty/duplicate-of-type_name
//     entries;
//   - the teaser is the plain-text intro sliced to 200 runes with a trailing
//     "…" when longer;
//   - the cover frame follows mac_type_cover(obj.type_id) when the type has a
//     configured cover, otherwise the props fall back to poster-v / 3-4 (the
//     template's `p.card|default('poster-v')` / `p.ratio|default('3-4')` chain
//     — note the ratio fallback is 3-4, NOT the component.json "default");
//   - the read link is the v11 fixed route mac_url('art/read', {id, page}) →
//     "/art/{id}/{page}" (page clamped to >= 1), and the art index link is the
//     fixed "/art" (V10UrlBuilder FIXED map); neither varies with url_rule;
//   - the favourite control reflects mac_user_fav_id(obj.art_id, 2) and the
//     like control reflects mac_user_like_id / mac_content_like_count.
//
// Out of scope / not wired here (deferred to the integrator; the component only
// renders the resolved data it is handed):
//
//   - the four theme_ads includes — v11 template.twig `{% include
//     "page-builder-components/theme_ads/template.twig" with {props:{slot:…}} %}`
//     for slots icon1/all/art_w/banner1 — are the theme_ads component's own
//     slice (a separate task). This package accepts the already-rendered,
//     escaped HTML as Ads and emits it verbatim, mirroring Twig's safe-Markup
//     capture semantics;
//   - mac_url_img (image-URL normalisation), mac_url_type, mac_day,
//     mac_user_fav_id / mac_user_like_id / mac_content_like_count: shared/bridge
//     concerns; Resolve takes CoverURL/ReadURL/TypeCover as optional functions
//     (with fixed defaults for the read/index routes) and expects TypeURL/FavID/
//     LikeID/LikeCount/ArtTime to be pre-resolved by the SSR/theme layer;
//   - the channel-art play icon's mode=img `<img>` wrapper and the
//     maccms.path_tpl asset base live in the shared component_icon.twig wrapper
//     (and the icon fragment itself is a separate task); this package renders
//     the `<img>` with the PathTpl-prefixed src;
//   - style.css / script.js: the peer assets are not embedded here (they are
//     static resources, never executed server-side);
//   - the designer catalog / block sanitizer registration: the component id and
//     props schema already live in pagebuilder/kitdata.go (knownComponentIDs +
//     componentSchemas["art_detail"]); this package is the render/schema twin
//     and touches no shared registry, menu, route or migration.
//
// The schema and renderer are pure in-memory (deterministic, no
// network/filesystem/database/cache access), so they run in a --network none
// container with GOPROXY=off.
package artdetailtemplate
