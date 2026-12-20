// Package secheading implements the Page Builder component "sec_heading"
// (分区标题), the Go-native counterpart of the v11 component
// page-builder-kit/components/layout/sec_heading/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/layout/sec_heading/template.twig
//   - props schema: page-builder-kit/components/layout/sec_heading/component.json
//   - styles:       page-builder-kit/components/layout/sec_heading/style.css
//   - script:       page-builder-kit/components/layout/sec_heading/script.js
//   - i18n bridge:  app/common/twig/PageBuilderMacBridge.php::macI18nKey
//     (data-lang is attached only when the text still equals the default
//     Chinese translation of its *_lang i18n key).
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props/Schema, component.json "props"), the component.json-
// equivalent metadata (Component()), and the Go html/template render entrypoint
// (Render) reproducing the v11 markup: an <h2 class="pb-sec-heading"> wrapping
// a title <span> (optionally data-lang) and an optional <small> total counter
// (total followed by a unit <span>, the unit optionally data-lang).
//
// Faithful to the v11 template:
//   - the root <h2> and the title <span> are always emitted (title defaults to
//     the empty string via `props.title|default`);
//   - unit defaults to "条" and unit_lang to "string_gbook_t" via the
//     template's `|default` chain; unit_lang and total are runtime-injected
//     props (not in component.json), like channel_strip's type_ids;
//   - the title span carries data-lang only when title_lang is non-empty AND
//     mac_i18n_key(title, title_lang) is non-empty (i.e. the text still equals
//     the default translation); the unit span behaves the same with unit_lang;
//   - the <small> total block is emitted only when props.total is defined and
//     non-empty (the Twig `props.total is defined and props.total != ""`).
//
// Out of scope (integrator / other component tasks). The mac_i18n_key
// resolution (the default-Chinese translation table) is a shared i18n concern;
// Render receives it through Resolvers.I18nKey and never attaches data-lang
// when it is nil. The style.css/script.js static assets are catalogued in the
// component.json metadata but not bundled here. The shared component registry
// already declares sec_heading with its props schema
// (server/service/builder/pagebuilder/kitdata.go componentSchemas["sec_heading"]
// and scaffold_defaults.go/scaffold.go); this package does not touch it or any
// shared registry, route, menu or migration, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package secheading
