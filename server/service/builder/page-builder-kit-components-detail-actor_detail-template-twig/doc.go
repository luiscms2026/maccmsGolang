// Package actordetail implements the Page Builder kit component "actor_detail"
// (演员详情：头像 + 资料 + 介绍 + 相关影片), the Go-native, self-contained
// counterpart of the v11 designer-block template
// page-builder-kit/components/detail/actor_detail/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:  page-builder-kit/components/detail/actor_detail/template.twig
//   - component: page-builder-kit/components/detail/actor_detail/component.json
//   - assets:    style.css (declared in component.json) and script.js (a static
//     stub; never executed server-side)
//   - peer css:  page-builder-kit/shared/css/entity_detail.css
//     (component.json styleMode="peer_only")
//   - shared card: page-builder-kit/shared/vod_card.twig (the vod grid items)
//   - bridge:    app/common/twig/PageBuilderMacBridge.php (mac_url_img,
//     mac_i18n_key, mac_url('actor/index') → "/actor"), and the shared
//     macros.twig pb_cover_classes / pb_cover_style.
//
// Scope of this slice (组件不等于整站 — a component is not the whole site):
//
//   - the component identity (id/label_key/category/kind/palette/styleMode/
//     peer_styles/assets) and the props schema (show_intro boolean, num number
//     [4,48], vod_title string, vod_title_lang string), mirroring component.json
//     field-for-field;
//   - Render, which turns designer props + the resolved actor object + the
//     pre-rendered vod cards into the render model, reproducing the
//     template.twig `{% set %}` chain (cover, title, show_intro, num,
//     vod_title/vod_title_lang, the cover classes, the vod list);
//   - the `<div class="pb-entity-detail" data-component="actor_detail">`
//     fragment: the breadcrumb (首页 / 明星 / actor_name), the entity header
//     (avatar, <h1> title, the 地区/性别/生日/身高/代表作 meta dl), the 介绍
//     panel (actor_content verbatim) and the 相关影片 vod grid.
//
// Faithful to the v11 template:
//   - the component renders nothing when obj.actor_id is 0 (the outer
//     `{% if obj.actor_id|default(0) %}` guard);
//   - show_intro uses `is defined ? value : true` (not `|default`), so an
//     explicit false turns the intro off while an absent key defaults on;
//   - num defaults to 12 (p.num|default(12)) and is bounded to [4,48] by the
//     schema; it is the mac_vod limit, not a slice this package applies (see
//     "Out of scope");
//   - vod_title defaults to "相关推荐" and vod_title_lang to "string_xgtj"
//     (p.vod_title|default('相关推荐') / p.vod_title_lang|default('string_xgtj'));
//     the panel title carries data-lang only when vod_title_lang is non-empty
//     and mac_i18n_key(vod_title, vod_title_lang) is non-empty (i.e. the text
//     still equals the key's default Chinese string);
//   - the intro panel renders only when show_intro is on and
//     obj.actor_content (defaulted to empty, then trimmed) is non-empty; the
//     body is emitted verbatim (v11 `obj.actor_content|raw`);
//   - the vod section (id="actor-vod") renders only when the vod list is
//     non-empty; its class list is the constant "pb-entity-detail__panel
//     pb-entity-detail__vod pb-cover pb-cover--poster-h pb-cover--landscape"
//     (actor_detail declares no card/ratio props, so pb_cover_classes(props)
//     always evaluates to the poster-h/landscape default frame and
//     pb_cover_style(props) to empty — no inline style);
//   - the 地区/性别/生日/身高/代表作 meta rows are each emitted only when the
//     corresponding obj.actor_* field is non-empty.
//
// Out of scope / not wired here (deferred to the integrator):
//
//   - the vod grid items come from mac_vod({num, actor, order:'desc',
//     by:'time'}).list and are rendered by the shared vod_card partial
//     (page-builder-kit/shared/vod_card.twig), which is its own component task;
//     this package renders the already-fetched item slice through
//     Resolvers.Card and injects each already-escaped card verbatim (the same
//     contract as media_related_panel's Resolvers.Card). num is validated and
//     defaulted here but the actual fetch/slicing is an SSR concern;
//   - mac_url_img (image-URL normalisation) and mac_i18n_key (strings_zh
//     properties lookup) are shared/bridge concerns, injected through
//     Resolvers with kit defaults (DefaultI18nKey knows the one key this
//     component references: string_xgtj → 相关推荐);
//   - style.css / script.js / entity_detail.css are static peer assets, never
//     executed or bundled here;
//   - the designer catalog / block sanitizer registration: the component id and
//     props schema already live in pagebuilder/kitdata.go (knownComponentIDs +
//     componentSchemas["actor_detail"]) and scaffold.go (actor preset
//     {"show_intro":true,"num":12}); this package is the render/schema twin and
//     touches no shared registry, menu, route or migration.
//
// The schema and renderer are pure in-memory (deterministic, no
// network/filesystem/database/cache access), so they build and test in a
// --network none container with GOPROXY=off.
package actordetail
