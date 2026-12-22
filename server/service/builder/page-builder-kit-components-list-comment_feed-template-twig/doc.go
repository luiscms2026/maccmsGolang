// Package commentfeed implements the Page Builder component "comment_feed"
// (评论列表), the Go-native counterpart of the v11 component
// page-builder-kit/components/list/comment_feed/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/list/comment_feed/template.twig
//   - props schema: page-builder-kit/components/list/comment_feed/component.json
//   - styles:       page-builder-kit/components/list/comment_feed/style.css
//   - script:       page-builder-kit/components/list/comment_feed/script.js (no-op)
//   - shared:       page-builder-kit/shared/paging.twig,
//     page-builder-kit/components/list/empty_state/template.twig,
//     page-builder-kit/twig/components.twig (c.lazy_img)
//   - bridge:       app/common/twig/PageBuilderMacTwigExtension.php
//     (mac_get_user_portrait / mac_em_replace) and mac_comment / mac_paging.
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props (num/paging/pageurl), the component.json-equivalent metadata and the
// render entrypoint reproducing the v11 markup: a <div class="pb-comment-feed">
// wrapper with a comment list (avatar + name/time + body + nested replies), a
// paging footer, or an empty-state.
//
// Faithful to the v11 template:
//   - num defaults to comment.pagesize, then 20 (p.num|default(
//     comment.pagesize|default(20)));
//   - paging uses `is defined` semantics (default true), pageurl defaults to
//     "comment/index";
//   - an empty name renders the 匿名 fallback;
//   - the time renders via date('Y-m-d H:i') (DateFmt resolver);
//   - the body and reply content go through mac_em_replace (EmReplace resolver,
//     safe HTML);
//   - an empty list renders the empty_state with 还没有评论;
//   - paging renders the shared paging partial when paging is on.
//
// Out of scope (integrator / shared infrastructure). The actual mac_comment /
// mac_paging fetch, mac_get_user_portrait / mac_em_replace / date and the
// shared paging/empty_state/lazy_img partials are SSR/shared concerns, injected
// through Resolvers (nil = degraded, empty output). The component is not wired
// into any shared registry, route, menu or migration (its id and props schema
// already live in pagebuilder/kitdata.go and scaffold_defaults.go), and
// performs no network/database/cache/filesystem access, so it builds and tests
// in a --network none container with GOPROXY=off.
package commentfeed
