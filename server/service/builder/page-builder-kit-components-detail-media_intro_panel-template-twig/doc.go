// Package mediaintropanel implements the Page Builder kit component
// "media_intro_panel" (详情/播放页剧情简介), the Go-native counterpart of the
// v11 component
// page-builder-kit/components/detail/media_intro_panel/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:  page-builder-kit/components/detail/media_intro_panel/template.twig
//   - component: page-builder-kit/components/detail/media_intro_panel/component.json
//   - assets:    style.css and script.js (component.json assets; script.js is a
//     one-line comment stub and is never inlined by the template)
//   - fixture:   page-builder-kit/components/detail/media_intro_panel/fixtures/default.json
//   - bridge:    app/common/twig/PageBuilderMacBridge.php::mac_i18n_key (the
//     data-lang gate)
//
// Scope. This package owns exactly one component (组件不等于整站 — a component
// is not the whole site): the typed props schema (Props / Schema / Component,
// mirroring component.json), the render-time default chain (NormalizeProps),
// and the Go html/template render entrypoint (Render) reproducing the v11
// markup: the section shell with the fixed
// "pb-media-intro media-panel media-panel--cinema" classes and the section id,
// the panel title (with data-lang only for a known i18n key), and the intro
// body.
//
// Faithful to the v11 template:
//   - the intro content is the subject's vod_content, falling back to
//     art_content and then manga_content (`obj.vod_content ?: obj.art_content
//     ?: obj.manga_content`); the whole component renders nothing when the
//     resolved content is empty (`{% if content %}`);
//   - the content is emitted raw (`{{ content|raw }}`), a CMS-admin-authored
//     rich field — the same trust boundary as v11 — while the title, title_lang
//     and section id are escaped contextually by html/template;
//   - the section id is `p.id|default('media-intro')`; id is read by the
//     template but is NOT declared in component.json props, so it is modeled as
//     Props.ID (default "media-intro") and excluded from Schema();
//   - the title defaults to "剧情简介" and title_lang to "string_vod_synopsis"
//     (component.json defaults); the panel title carries data-lang only when
//     title_lang is non-empty and mac_i18n_key(title, title_lang) reports the
//     key known (LangKnown resolver; nil = never);
//   - the v11 template does not emit a data-component attribute (its style.css
//     keys off the pb-media-intro class), so neither does this package.
//
// Out of scope (integrator / SSR). The i18n key lookup (mac_i18n_key) is an
// SSR/theme concern and is injected through Resolvers.LangKnown; nil degrades
// to "no data-lang". The style.css/script.js static assets are catalogued in
// Component() but not bundled here. The shared sanitizer already declares
// media_intro_panel in server/service/builder/pagebuilder (kitdata.go
// componentSchemas and scaffold_defaults.go); this package is the render/schema
// twin and touches no shared registry, route, menu or migration, and performs
// no network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package mediaintropanel
