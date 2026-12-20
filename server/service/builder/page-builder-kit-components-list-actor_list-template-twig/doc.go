// Package actorlist implements the PageBuilder component "actor_list"
// (演员列表：可配分类/排序/分页的演员卡片网格), the Go-native, self-contained
// counterpart of the v11 designer-block template
// page-builder-kit/components/list/actor_list/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:      page-builder-kit/components/list/actor_list/template.twig
//   - props schema:  page-builder-kit/components/list/actor_list/component.json
//   - styles:        page-builder-kit/components/list/actor_list/style.css
//   - script:        page-builder-kit/components/list/actor_list/script.js
//   - fixture:       page-builder-kit/components/list/actor_list/fixtures/default.json
//   - shared macros: page-builder-kit/shared/macros.twig (pb_list_type_id,
//     pb_cover_classes, pb_cover_style)
//   - shared card:   page-builder-kit/shared/actor_card.twig (the grid items)
//   - shared footer: page-builder-kit/shared/list_footer.twig (paging / empty
//     state, forwarding to page-builder-components/{paging,empty_state}/
//     template.twig)
//   - cover orient:  app/common/util/TypeCover.php (mac_type_cover)
//   - feed:          mac_actor(actor_args) and mac_paging(res)
//
// Scope of this slice (组件不等于整站 — a component is not the whole site):
//
//   - the component identity (id/label_key/category/kind/palette/peer_styles/
//     assets/context) and the props schema (type/num/by/order/paging/pageurl/
//     card/ratio), mirroring component.json field-for-field;
//   - the typed Props with the designer defaults (DefaultProps), the render
//     default chain (Normalize, mirroring the template's `props.x|default(...)`
//     set-chain) and the strict schema check (Validate, mirroring the v11
//     props sanitizer's drop conditions);
//   - the feed-query contract (ActorQuery/ActorArgs) the template builds for
//     mac_actor, including the paging grid rounding and the category resolution
//     (pb_list_type_id);
//   - the cover classification shared macros (pb_cover_classes /
//     pb_cover_style) and the category-cover override (mac_type_cover);
//   - Render, which turns the normalized props + the current category context +
//     the already-fetched actor rows + the resolved footer into the v11 markup:
//     the `<div class="bili-grid pb-actor-list ..." data-component="actor_list">`
//     grid (rendered only when the list is non-empty) with the per-item
//     actor cards, followed by the list_footer (paging when paging is on and
//     the list is non-empty, or the empty state when the list is empty).
//
// Faithful to the v11 template:
//   - num: the designer default is 12 (component.json / fixtures / scaffolder),
//     but the template's `props.num|default(24)` falls back to 24 only when the
//     num prop is absent/empty (an older saved block). Both are reproduced:
//     Schema() reports the component.json default 12, Normalize() applies the
//     render fallback 24. With paging on, num is grid-rounded up to a multiple
//     of 60 with a floor of 60 (the 2/3/4/5-column LCM, so the last row has no
//     gap);
//   - by/order/card/ratio/pageurl/paging use the template's `|default` chain
//     (empty -> "time"/"desc"/"poster-h"/"default"/"actor/show"/false);
//   - type is a category prop (mid 8): "current" or a non-negative id; the
//     resolved type_id follows pb_list_type_id ("current"/0 follow the current
//     page category when it is positive, a positive id is verbatim);
//   - when the resolved type_id is positive, mac_type_cover(type_id) overrides
//     the component's card/ratio with the category cover (orient "h" ->
//     "poster-h", otherwise "poster-v"; ratio/ratio_w/ratio_h reset) — the
//     方案 F / F5 category-cover override;
//   - the grid section renders only when the list is non-empty; each actor card
//     is injected verbatim (the shared actor_card.twig partial);
//   - the footer mirrors list_footer.twig: an empty list renders the empty
//     state with preset "" (paging off) or "filter" (paging on), title
//     "暂无演员" / "暂无符合条件的演员", title_lang "actor_empty_default" /
//     "actor_empty_filter"; a non-empty list with paging on renders the paging
//     partial.
//
// Out of scope / not wired here (deferred to the integrator):
//
//   - the actor card partial (page-builder-kit/shared/actor_card.twig) is a
//     page-level shared component, not this component's own template; it is
//     injected through Resolvers.Card and its output is emitted verbatim (the
//     same contract as media_related_panel's Resolvers.Card);
//   - the list footer partial (shared/list_footer.twig) and the paging /
//     empty_state partials it forwards to are likewise shared components,
//     injected through Resolvers.Paging / Resolvers.Empty;
//   - the actual mac_actor fetch, mac_paging and mac_type_cover are SSR/shared
//     concerns: this package renders the already-resolved item slice, the
//     already-resolved paging result and the already-resolved category cover;
//   - style.css / script.js are static peer assets, never executed or bundled
//     here;
//   - the designer catalog / block sanitizer registration: the component id and
//     props schema already live in pagebuilder/kitdata.go (knownComponentIDs +
//     componentSchemas["actor_list"]), which is a shared registry this package
//     deliberately does not touch; this package is the render/schema twin.
//
// The schema and renderer are pure in-memory (deterministic, no
// network/filesystem/database/cache access), so they build and test in a
// --network none container with GOPROXY=off.
package actorlist
