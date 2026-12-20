// Package filmstiplayout implements the Page Builder component
// "filmstrip_layout" (环绕布局：左轮播 + 右列表), the Go-native counterpart of
// the v11 component
// page-builder-kit/components/layout/filmstrip_layout/template.twig plus its
// component.json props/slots schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:      page-builder-kit/components/layout/filmstrip_layout/template.twig
//   - props schema:  page-builder-kit/components/layout/filmstrip_layout/component.json
//   - styles:        page-builder-kit/components/layout/filmstrip_layout/style.css
//   - script:        page-builder-kit/components/layout/filmstrip_layout/script.js
//   - fixture:       page-builder-kit/components/layout/filmstrip_layout/fixtures/default.json
//   - compiler:      app/common/service/pagebuilder/PageBuilderTwigPageCompiler.php
//     compileFilmstripLayout + inheritSurroundType (issue #1473)
//   - acceptance:    tests/Feature/Theme/TypeCoverThemeIssue1473HttpTest.php
//   - child blocks:  page-builder-kit/components/carousel/vod_carousel/template.twig
//     page-builder-kit/components/list/vod_list/template.twig
//     page-builder-kit/components/list/content_feed/template.twig
//   - category fallback: the template's mac_type({mid:1, parent:0, num:1,
//     order:'asc', by:'sort'}).list|first.type_id.
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props/Schema, component.json "props"), the slots schema
// (Slots, component.json "slots"), the component.json-equivalent metadata
// (Component()), and the Go html/template render entrypoint (Render)
// reproducing the v11 markup: the <section class="bili-feed pb-cf"
// data-pb-surround-layout> wrapper with the optional data-pb-surround-type,
// the banner/feed children, and the layout-type resolution + child type
// inheritance.
//
// Faithful to the v11 template (template.twig + compileFilmstripLayout):
//   - layout_type resolves props.type (max(0, int)); when unset it falls back
//     to the first top-level vod category id (mac_type), else 0;
//   - the section carries data-pb-surround-layout always, and
//     data-pb-surround-type="<layout_type>" only when layout_type is non-zero;
//   - a banner child is always included as vod_carousel; a feed child is
//     included as vod_list, or as content_feed when its component is exactly
//     "content_feed" (the template's `child.component|default('vod_list') ==
//     'content_feed'` branch);
//   - a child whose props.type is unset, 0, "0", "" or null inherits the
//     layout type (child_props|merge({type: layout_type})); a child with an
//     explicit non-zero type is passed through unchanged;
//   - the source template.twig emits data-lang-aria-label="string_vod_recommend";
//     the front-end compiler (compileFilmstripLayout) drops it — this package
//     mirrors the source template.twig, which is the named v11 reference.
//
// Out of scope (integrator / other component tasks). The actual child component
// rendering (vod_carousel / vod_list / content_feed) and the mac_type category
// fetch are SSR/shared concerns: Render receives the resolved first top-level
// vod category id (Config.TopTypeID) and delegates each child to
// Resolvers.Child with the inherited type already applied, exactly the
// injection pattern of media_related_panel's Resolvers. The editor preview
// markers (the .pb-surround-slot wrapper divs emitted by the PHP compiler when
// previewMarkers is on) are a compiler/editor concern, not part of the source
// template, so they are not reproduced here. The style.css/script.js static
// assets are catalogued in the metadata but not bundled. The shared registry
// already declares filmstrip_layout (server/service/builder/pagebuilder
// kitdata.go componentSchemas["filmstrip_layout"] and scaffold_defaults.go);
// this package does not touch it or any shared registry, route, menu or
// migration, and performs no network/database/cache/filesystem access, so it
// builds and tests in a --network none container with GOPROXY=off.
package filmstiplayout
