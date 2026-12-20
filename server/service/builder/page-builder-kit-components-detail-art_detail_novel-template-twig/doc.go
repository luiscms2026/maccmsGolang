// Package artdetailnoveltemplate implements the Page Builder kit component
// "art_detail_novel" (文章详情·小说版 hero + 目录 + 简介), the Go-native,
// self-contained counterpart of the v11 designer-block template
// page-builder-kit/components/detail/art_detail_novel/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:  page-builder-kit/components/detail/art_detail_novel/template.twig
//   - component: page-builder-kit/components/detail/art_detail_novel/component.json
//   - assets:    style.css (linked by the template) and script.js (declared in
//     component.json; it only contains the comment "/* art_detail_novel */")
//   - bridge:    app/common/twig/PageBuilderMacBridge.php (mac_txt_merge /
//     mac_url_img / mac_user_fav_id), ThemeExtension.php (plain_text),
//     DisplayText::plain, V10UrlBuilder/artReadLink.
//
// Scope of this slice (组件不等于整站 — a component is not the whole site):
//
//   - the component identity (id/label_key/category/kind/palette/peer_styles/
//     assets) and the props schema (show_toc/show_intro, boolean, default true,
//     traits show_toc/show_intro), mirroring component.json field-for-field;
//   - Resolve, which turns designer props + the resolved obj context + the ad
//     slot HTML + the optional mac_* bridges into the render model, reproducing
//     the template.twig `{% set %}` chain (page_total, read_url, cover,
//     plain_text, mac_txt_merge keyword tags, hero_stats, author/day fallback,
//     favourite state);
//   - Render, which executes a restricted Go html/template producing the
//     `<div class="pb-art-detail cinema-stage cinema-stage--novel">` fragment:
//     the cinema hero (poster/play link, title, type+keyword tags, author/day
//     meta, stats, intro teaser, read/favourite actions), the four theme_ads
//     slots (icon1/all/art_w/banner1), the chapter TOC (or the raw body when
//     there is no page list) and the intro panel.
//
// Faithful to the v11 template:
//   - the component renders nothing when obj.art_id is 0 (the outer
//     `{% if obj.art_id|default(0) %}` guard);
//   - show_toc / show_intro use `is defined ? value : true` (not `|default`), so
//     an explicit false turns the section off while an absent key defaults on;
//   - the hero stats are built in order hits (阅读) → up (点赞) → ch (章), the
//     last only when a page list exists;
//   - the keyword tags are mac_txt_merge(art_class, art_tag) split on comma,
//     sliced to the first 4, trimmed, and drop empty/duplicate-of-type_name
//     entries;
//   - the teaser is the plain-text of the blurb (or the body when there is no
//     page list), sliced to 160 runes with a trailing "…" when longer;
//   - the read link is the v11 fixed route mac_url('art/read', {id, page}) →
//     "/art/{id}/{page}" (page clamped to >= 1), which does not vary with
//     url_rule (app/common/service/legacyapi/LegacyApiSupport.php::artReadLink);
//   - the favourite control reflects mac_user_fav_id(obj.art_id, 2): 0 renders
//     "收藏" (data-uid empty, aria-pressed=false), non-zero renders "已收藏"
//     plus the is_fav modifier and data-uid=<id>.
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
//   - mac_url_img (image-URL normalisation) and mac_url_type / mac_user_fav_id
//     / `obj.art_time|date('Y-m-d')`: these are shared/bridge concerns; Resolve
//     takes CoverURL/ReadURL as optional functions (with a fixed default for the
//     read route) and expects TypeURL/FavID/ArtTime to be pre-resolved by the
//     SSR/theme layer on Art;
//   - style.css / script.js: the peer assets are not embedded here (they are
//     static resources, never executed server-side);
//   - the designer catalog / block sanitizer registration: the component id and
//     props schema already live in pagebuilder/kitdata.go (knownComponentIDs +
//     componentSchemas["art_detail_novel"]); this package is the render/schema
//     twin and touches no shared registry, menu, route or migration.
//
// The schema and renderer are pure in-memory (deterministic, no
// network/filesystem/database/cache access), so they run in a --network none
// container with GOPROXY=off.
package artdetailnoveltemplate
