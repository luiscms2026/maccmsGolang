// Package topicdetail implements the Page Builder kit component "topic_detail"
// (专题详情), the Go-native counterpart of the v11 component
// page-builder-kit/components/detail/topic_detail/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:      page-builder-kit/components/detail/topic_detail/template.twig
//   - props schema:  page-builder-kit/components/detail/topic_detail/component.json
//   - styles:        page-builder-kit/components/detail/topic_detail/style.css
//   - script:        page-builder-kit/components/detail/topic_detail/script.js
//     (client-side tab switching over [data-vod-sort] / [data-vod-sort-panel];
//     the server side only emits the three panels with the default visible)
//   - fixture:       page-builder-kit/components/detail/topic_detail/fixtures/default.json
//   - shared macros: page-builder-kit/shared/macros.twig (pb_cover_classes /
//     pb_cover_style)
//   - shared partials: page-builder-kit/shared/vod_card.twig,
//     page-builder-kit/shared/art_row.twig (text_only)
//   - ads partial:   page-builder-kit/components/chrome/theme_ads/template.twig
//     (slot "banner1")
//   - URL bridge:    mac_url('topic/index') → /topic
//     (app/common/service/template/v10compat/V10UrlBuilder.php:30) and
//     mac_user_fav_id(topic_id, 3) → the user's fav record id or 0
//     (app/common/twig/PageBuilderMacBridge.php:1247).
//
// Scope. This package owns exactly one component (组件不等于整站 — a component
// is not the whole site): the typed props schema (Props / Schema / Component,
// mirroring component.json), the designer-side strict validation (Validate) and
// the render-time default chain (NormalizeProps), and the Go html/template
// render entrypoint (Render) reproducing the v11 markup: the breadcrumb, the
// header (cover + title + subtitle + hit/up/down/count stats + follow button),
// the theme_ads banner1 slot, the optional intro panel, the related-vod panel
// (three-tab sort mode or single list), and the related-art panel.
//
// Faithful to the v11 template:
//   - the whole fragment renders only when obj.topic_id is non-zero
//     (template.twig `{% if obj.topic_id|default(0) %}`), so a zero TopicID
//     writes nothing;
//   - show_intro is props.show_intro defaulting to true, and the intro panel
//     only renders when obj.topic_content trims non-empty; the content is
//     emitted raw (`{{ obj.topic_content|raw }}`, a CMS-admin-authored rich
//     field — the same trust boundary as v11), while every other dynamic value
//     (topic_name, topic_sub, topic_pic, stats) is escaped contextually by
//     html/template;
//   - the three-tab sort mode only activates when props.vod_sort is on AND
//     obj.topic_rel_vod is non-empty; in that branch the template re-fetches
//     three lists via mac_vod({num, ids: rel_vod_ids, order: desc, by: k}) for
//     k ∈ [hits,time,duration] and shows the panel selected by
//     vod_sort_default (invalid values coerced to "hits"); otherwise the
//     component renders a single list (pre-filled obj.vod_list, re-fetched by
//     time when empty and rel ids present, sliced by num when positive);
//   - num default is 0 (unlimited): fetch_num becomes 999 and no slicing is
//     applied, while a positive num caps both the pre-filled and re-fetched
//     lists (and is schema-bounded [0,999]);
//   - the section cover classes are the constant
//     "pb-cover pb-cover--poster-h pb-cover--landscape": pb_cover_classes(props)
//     reads props.card/ratio which topic_detail does not declare, so the macro
//     defaults (card="poster-h", ratio="default") apply and the landscape
//     marker is always set; pb_cover_style(props) is empty, so no inline style;
//   - the vod/art panel titles carry data-lang only when their lang key is
//     non-empty and mac_i18n_key(title, lang) reports the key known (LangKnown
//     resolver; nil = never);
//   - the follow button carries is_fav / data-uid when mac_user_fav_id returns
//     a non-zero id (FavID resolver; nil = 0), with data-type="2" data-mid="3"
//     (ulog mid 3 = topic);
//   - the breadcrumb home href is maccms.path (Path, default "/") and the topic
//     index href is mac_url('topic/index') (TopicIndexURL, default "/topic").
//
// Out of scope (integrator / shared infrastructure). The resolved image URL
// (mac_url_img), the i18n key lookup (mac_i18n_key), the fav lookup
// (mac_user_fav_id), the theme_ads banner1 slot, and the vod_card / art_row /
// mac_vod / mac_art shared pieces are SSR/theme/shared concerns: they are
// injected through Config (ImgURL / LangKnown / FavID / Ads / Card / ArtRow /
// VodFeed / ArtFeed) and degrade gracefully when nil (image unchanged, no
// data-lang, no fav, no ads, empty card/row slots, no re-fetch). The
// style.css/script.js static assets are catalogued in Component() but not
// bundled here. The shared sanitizer already declares topic_detail in
// server/service/builder/pagebuilder (kitdata.go knownComponentIDs +
// componentSchemas, scaffold_defaults.go, scaffold.go detailContentBlocks
// "topic" case); this package is the render/schema twin and touches no shared
// registry, route, menu or migration, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package topicdetail
