// Package contentfeed implements the PageBuilder component "content_feed"
// (统一内容列表), the Go-native counterpart of the v11 component
// page-builder-kit/components/list/content_feed/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/list/content_feed/template.twig
//   - props schema: page-builder-kit/components/list/content_feed/component.json
//   - styles:       page-builder-kit/components/list/content_feed/style.css
//   - script:       page-builder-kit/components/list/content_feed/script.js
//   - fixture:      page-builder-kit/components/list/content_feed/fixtures/default.json
//   - icon:         page-builder-kit/components/list/content_feed/icons/refresh.inline.twig
//     (the "换一换" refresh glyph, owned by the sibling
//     page-builder-kit-components-list-content_feed-icons-refresh-inline-twig
//     package, reproduced verbatim in the refresh button markup)
//   - bridge:       app/common/twig/PageBuilderMacBridge.php (mac_type_cover),
//     app/common/service/pagebuilder/PageBuilderPbFeed.php, and the shared
//     page-builder-components/_shared/macros.twig pb_list_type_id macro.
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props/Schema, component.json "props"), the component.json-
// equivalent metadata (Component()), and the Go html/template render entrypoint
// (Render) reproducing the v11 markup. content_feed is a dispatcher: it
// resolves the bind/num/type/by/refresh context and delegates the actual list
// markup to the bind-specific list component (vod_list/manga_list/art_list/
// topic_list/live_list/website_list/actor_list/role_list/gbook_list), optionally
// wrapping it in the "换一换" refresh container.
//
// Faithful to the v11 template:
//   - bind defaults to "vod" and selects the delegated list component;
//   - the feed body is the already-rendered output of the bind-specific list
//     component (Resolvers.Child), injected verbatim — exactly the v11
//     `{% include "<bind>_list/template.twig" with {props: p} %}` capture;
//   - type_id resolves props.type through the shared pb_list_type_id macro:
//     "current" → the current category id (Context.CurTypeID), 0/"0" with a
//     positive current id → the current id, anything else → the raw value
//     cast to int;
//   - use_refresh is true only when refresh is truthy (true / 1 / "1" / "true",
//     already coerced to a Go bool by the sanitizer) AND paging/relation are
//     off AND bind != "gbook"; the refresh container carries data-bind/num/
//     type/by/start="0"/span="6" plus data-type-cover="W/H:orient" from
//     mac_type_cover(type_id) when available;
//   - the refresh button inlines the refresh glyph and the "换一换" label
//     (data-lang="content_guess_refresh").
//
// Out of scope (integrator / other component tasks). The actual list rendering
// behind each bind-specific list component and mac_type_cover are SSR/shared
// concerns: Render receives the feed body through Resolvers.Child and the cover
// classification through Resolvers.TypeCover (nil = no data-type-cover). The
// component is not wired into any shared registry, route, menu or migration;
// the component id and props schema already live in
// server/service/builder/pagebuilder kitdata.go and scaffold_defaults.go. It
// performs no network/database/cache/filesystem access, so it builds and tests
// in a --network none container with GOPROXY=off.
package contentfeed
