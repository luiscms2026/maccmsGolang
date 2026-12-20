// Package mangamosaichero implements the Page Builder kit component
// "manga_mosaic_hero" (v11 page-builder-kit/components/carousel/
// manga_mosaic_hero) as a Go-native, self-contained deliverable: the typed
// props schema mirrored from component.json and an html/template renderer for
// template.twig's markup, plus positive/negative example tests.
//
// Scope of this slice (组件不等于整站 — a component is not the whole site):
//
//   - the component identity (id/label_key/category/kind/styleMode/assets) and
//     the props schema (bind/type/num/by) with the component.json defaults,
//     enum values, category mid and number range;
//   - Normalize, which coerces/validates props against that schema (rejecting
//     an unknown enum value or an out-of-range num), applying the defaults;
//   - Render, which executes a restricted Go html/template producing the
//     section markup equivalent to template.twig (the mosaic viewport/track,
//     the group-of-six layout with tall/md/sm cards, the tall card's
//     shade/meta/thumb/tag/blurb, and the prev/next/dots chrome when more than
//     six items are present), using html/template's context-aware escaping for
//     every dynamic value;
//   - the feed item shape consumed by the template (name/url/pic/class/blurb)
//     resolved from mac_pb_feed upstream.
//
// Out of scope / not wired here (deferred to the integrator; the component only
// renders the resolved data it is handed):
//
//   - mac_pb_feed: the actual feed resolution ({bind,num,by,type} -> list) is
//     the SSR/data layer's job, not this template; Render receives the resolved
//     []Item;
//   - mac_url_img: image-URL normalisation is a shared helper; Render passes the
//     item Pic through unchanged (the caller supplies a ready URL);
//   - mac_i18n_key / data-lang / data-lang-aria-label: the i18n layer is not
//     wired; Render only emits the static lang-key attributes, it does not
//     translate;
//   - style.css / script.js: the component's peer assets are not embedded here
//     (they are static resources served by the template package, never
//     executed server-side); the interactive carousel behaviour (autoplay,
//     swipe, dots) is client-side only;
//   - the designer catalog / block sanitizer registration: the component id and
//     props schema already live in pagebuilder/kitdata.go (knownComponentIDs +
//     componentSchemas); this package is the render/schema twin, it touches no
//     shared registry, menu, route or migration.
//
// The schema and renderer are pure in-memory (deterministic, no
// network/filesystem/database/cache access), so they run in a --network none
// container with GOPROXY=off.
package mangamosaichero
