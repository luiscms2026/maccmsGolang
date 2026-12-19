// Package mediarelatedpanel implements the PageBuilder component
// "media_related_panel" (详情/播放页相关推荐), the Go-native counterpart of the
// v11 component
// page-builder-kit/components/detail/media_related_panel/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:      page-builder-kit/components/detail/media_related_panel/template.twig
//   - props schema:  page-builder-kit/components/detail/media_related_panel/component.json
//   - styles:        page-builder-kit/components/detail/media_related_panel/style.css
//   - script:        page-builder-kit/components/detail/media_related_panel/script.js
//   - fixture:       page-builder-kit/components/detail/media_related_panel/fixtures/default.json
//   - cover orient:  app/common/util/TypeCover.php (mac_type_cover)
//   - shared macros: page-builder-kit/shared/macros.twig (pb_list_type_id,
//     pb_cover_classes, pb_cover_style)
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props (Props) with defaults/validation and the component.json-equivalent
// schema (Schema/Meta), the feed-query contract the template consumes
// (FeedArgs mirroring mac_vod/mac_art/mac_manga args), and the Go html/template
// render entrypoint (Render) that reproduces the v11 markup: the section shell
// with the cover-ratio classes, the panel title, the bind/layout/context list
// container, the per-item wrapper, and the empty-state wrapper.
//
// Faithful to the v11 template:
//   - layout defaults to "rows" when bind==art and "grid" otherwise;
//   - context=="play" filters by the subject's own category and excludes the
//     subject id; otherwise relation==true prefers the subject's rel key, then
//     its category, and finally the prop's category filter (pb_list_type_id:
//     "current"/0 follow the subject's category, a positive id is verbatim);
//   - the section cover classes/style are derived from the subject's category
//     cover (mac_type_cover) when present, else from the card/ratio props
//     (pb_cover_classes / pb_cover_style);
//   - the title carries data-lang only when title_lang is set and the i18n key
//     is known (mac_i18n_key);
//   - bind==art&&layout=="rows" renders the art_row list (compact/text_only
//     forwarded), bind==manga renders the manga grid, everything else renders
//     the vod grid (a play context adds bili-grid--play);
//   - an empty item list renders the empty_state wrapper with the fixed
//     {title:"", title_lang:"string_no_have", preset:""} props.
//
// Out of scope (integrator / shared infrastructure). The shared card partials
// (page-builder-kit/shared/{vod_card,manga_card,art_row}.twig) and the empty
// state partial (page-builder-kit/components/list/empty_state/template.twig) are
// page-level shared components, not this component's own template; they are
// intentionally not duplicated here and are injected through Resolvers.Card /
// Resolvers.Empty. The actual mac_vod/mac_art/mac_manga data fetch is an
// SSR/shared concern: this package renders the already-resolved item slice and
// the already-resolved subject handed to Render. The component is not wired
// into any shared registry, route, menu or the pagebuilder sanitizer (whose
// media_related_panel schema lives in server/service/builder/pagebuilder), and
// it performs no network/database/cache/filesystem access, so it builds and
// tests in a --network none container with GOPROXY=off.
package mediarelatedpanel
