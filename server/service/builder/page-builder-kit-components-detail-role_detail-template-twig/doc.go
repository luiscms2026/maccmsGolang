// Package roledetail implements the Page Builder kit component "role_detail"
// (角色详情), the Go-native counterpart of the v11 component
// page-builder-kit/components/detail/role_detail/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:      page-builder-kit/components/detail/role_detail/template.twig
//   - props schema:  page-builder-kit/components/detail/role_detail/component.json
//   - styles:        page-builder-kit/components/detail/role_detail/style.css
//   - script:        page-builder-kit/components/detail/role_detail/script.js
//   - fixture:       page-builder-kit/components/detail/role_detail/fixtures/default.json
//   - shared macros: page-builder-kit/shared/macros.twig (pb_cover_classes /
//     pb_cover_style)
//   - shared partial: page-builder-kit/shared/vod_card.twig (each related vod)
//   - URL bridge:    app/common/twig/PageBuilderMacBridge.php::macUrlCreate
//     (mac_url_create(obj.role_actor, 'actor')) and the fixed
//     mac_url('role/index') → /role (app/common/service/template/v10compat/
//     V10UrlBuilder.php:32).
//
// Scope. This package owns exactly one component (组件不等于整站 — a component
// is not the whole site): the typed props schema (Props / Schema / Component,
// mirroring component.json), the designer-side strict validation (Validate) and
// the render-time default chain (NormalizeProps), and the Go html/template
// render entrypoint (Render) reproducing the v11 markup: the breadcrumb, the
// header (cover + title + actor/remarks meta), the optional intro panel, and
// the optional related-vod panel.
//
// Faithful to the v11 template:
//   - the whole fragment renders only when obj.role_id is non-zero
//     (template.twig `{% if obj.role_id|default(0) %}`), so a zero RoleID
//     writes nothing;
//   - show_intro is the props.show_intro defaulting to true, and the intro
//     panel only renders when obj.role_content trims non-empty; the content is
//     emitted raw (`{{ obj.role_content|raw }}`, a CMS-admin-authored rich
//     field — the same trust boundary as v11), while every other dynamic value
//     (role_name, role_pic, role_actor, role_remarks) is escaped contextually
//     by html/template;
//   - the related-vod feed is the fixed mac_vod({num, order:'desc', by:'hits'})
//     list, already resolved by the SSR layer and handed to Render; each item
//     is rendered by the shared vod_card partial (injected, not duplicated);
//   - the section cover classes are the constant
//     "pb-cover pb-cover--poster-h pb-cover--landscape": pb_cover_classes(props)
//     reads props.card/ratio which role_detail does not declare, so the macro
//     defaults (card="poster-h", ratio="default") apply and the landscape
//     marker is always set; pb_cover_style(props) is empty, so no inline style;
//   - the panel title carries data-lang only when vod_title_lang is non-empty
//     and mac_i18n_key(vod_title, vod_title_lang) reports the key known
//     (LangKnown resolver; nil = never);
//   - the breadcrumb home href is maccms.path (Path, default "/") and the role
//     index href is mac_url('role/index') (RoleIndexURL, default "/role").
//
// Out of scope (integrator / shared infrastructure). The resolved image URL
// (mac_url_img), the actor search-link HTML (mac_url_create), the i18n key
// lookup (mac_i18n_key) and the vod-card partial are SSR/theme/shared concerns:
// they are injected through Config (ImgURL / ActorLinks / LangKnown / Card) and
// degrade gracefully when nil (image unchanged, actor name escaped as text,
// no data-lang, empty card slots). The style.css/script.js static assets are
// catalogued in Component() but not bundled here. The shared sanitizer already
// declares role_detail in server/service/builder/pagebuilder (kitdata.go
// componentSchemas); this package is the render/schema twin and touches no
// shared registry, route, menu or migration, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package roledetail
