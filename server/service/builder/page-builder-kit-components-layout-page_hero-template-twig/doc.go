// Package pagehero implements the Page Builder component "page_hero"
// (页面头图), the Go-native counterpart of the v11 component
// page-builder-kit/components/layout/page_hero/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/layout/page_hero/template.twig
//   - props schema: page-builder-kit/components/layout/page_hero/component.json
//   - styles:       page-builder-kit/components/layout/page_hero/style.css
//   - script:       page-builder-kit/components/layout/page_hero/script.js
//   - i18n bridge:  app/common/twig/PageBuilderMacBridge.php::macI18nKey
//     (data-lang is attached only when the text still equals the default
//     Chinese translation of its *_lang i18n key).
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props/Schema, component.json "props"), the component.json-
// equivalent metadata (Component()), and the Go html/template render
// entrypoint (Render) reproducing the v11 markup: the
// <header class="pb-page-hero" data-component="page_hero"> wrapper with an
// optional kicker (<p class="pb-page-hero__kicker">), an optional heading
// (<h1 class="pb-page-hero__title">), an optional description
// (<p class="pb-page-hero__desc">) and an optional actions row
// (<div class="pb-page-hero__actions"> of <a class="pb-page-hero__btn"> links).
//
// Faithful to the v11 template:
//   - each optional block is emitted only when its prop is non-empty (Twig
//     `{% if %}` truthiness — a non-empty string / non-empty array), and the
//     root <header> is always emitted;
//   - kicker / title carry data-lang only when their *_lang key is non-empty
//     AND mac_i18n_key(text, key) is non-empty (i.e. the text still equals the
//     default translation); the action links carry data-lang verbatim from
//     a.lang (no mac_i18n_key involved);
//   - the title carries id from title_id when set;
//   - each action's href falls back to "#" and its variant to "primary"; only
//     variant "ghost" adds the pb-page-hero__btn--ghost modifier; rel is
//     emitted only when non-empty.
//
// Out of scope (integrator / other component tasks). The mac_i18n_key
// resolution (the default-Chinese translation table) is a shared i18n concern;
// Render receives it through Resolvers.I18nKey and never attaches data-lang
// when it is nil. The style.css/script.js static assets are catalogued in the
// component.json metadata but not bundled here. The shared component registry
// already declares page_hero with its props schema
// (server/service/builder/pagebuilder/kitdata.go componentSchemas["page_hero"]);
// this package does not touch it or any shared registry, route, menu or
// migration, and performs no network/database/cache/filesystem access, so it
// builds and tests in a --network none container with GOPROXY=off.
package pagehero
