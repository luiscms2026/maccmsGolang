// Package carouselcompact implements the PageBuilder component
// "carousel-compact" (轮播 · 紧凑横条), the Go-native counterpart of the v11
// component page-builder-kit/components/carousel/carousel-compact/template.twig
// plus its component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:      page-builder-kit/components/carousel/carousel-compact/template.twig
//   - props schema:  page-builder-kit/components/carousel/carousel-compact/component.json
//   - styles:        page-builder-kit/components/carousel/carousel-compact/style.css
//   - script:        page-builder-kit/components/carousel/carousel-compact/script.js
//   - fixture:       page-builder-kit/components/carousel/carousel-compact/fixtures/default.json
//   - feed:          app/common/service/pagebuilder/PageBuilderPbFeed.php (mac_pb_feed)
//   - cover orient:  app/common/util/TypeCover.php (mac_type_cover)
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props (Props) with defaults/validation and the component.json-equivalent
// schema (Schema/Meta), the feed contract the template consumes (Item,
// FeedQuery/FeedResult mirroring mac_pb_feed), and the Go html/template render
// entrypoint (Render) that reproduces the v11 markup for the compact carousel.
//
// Faithful to the v11 template:
//   - empty item list renders nothing (v11 `{% if items is not empty %}`);
//   - bind==art emits `data-cover-kind="book"` on the section;
//   - bind==manga or bind==art marks every slide `data-cover-orient="v"`;
//     bind==vod only marks a slide vertical when its category cover orient is
//     vertical (v11 mac_type_cover), via the injected CoverResolver;
//   - the first slide carries `is-on` and `fetchpriority="high"`; the footer
//     label is the first item's name; one dot per item with `data-i`,
//     `data-title` and `aria-label` bound to the item name.
//
// Out of scope (integrator / shared infrastructure). The v11 template includes
// the shared partial page-builder-components/_shared/cover_fit_prepaint.twig;
// that is a page-level shared bundle (like pb_bundles.twig), not this
// component's own template, so it is intentionally not duplicated here. The
// image URL resolution done by mac_url_img (protocol/proxy/upload rewrite) and
// the actual mac_pb_feed data fetch are SSR/shared concerns: this package
// renders the already-resolved Item slice handed to Render. The component is
// not wired into any shared registry, route, menu or the pagebuilder sanitizer
// (whose carousel-compact schema lives in server/service/builder/pagebuilder),
// and it performs no network/database/cache/filesystem access, so it builds and
// tests in a --network none container with GOPROXY=off.
package carouselcompact
