// Package usercheckinpaneltemplate implements the Page Builder component
// "user_checkin_panel" (每日签到), the Go-native counterpart of the v11
// component page-builder-kit/components/member/user_checkin_panel/template.twig
// plus its component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/member/user_checkin_panel/template.twig
//   - props schema: page-builder-kit/components/member/user_checkin_panel/component.json
//     (declares "props": {}, i.e. no designer props)
//   - fixture:      page-builder-kit/components/member/user_checkin_panel/fixtures/default.json
//     ({"props": {}, "context": []})
//   - styles:       page-builder-kit/components/member/user_checkin_panel/style.css
//   - script:       page-builder-kit/components/member/user_checkin_panel/script.js
//   - shared include: page-builder-kit/shared/user_avatar.twig (the
//     page-builder-components/_shared/user_avatar.twig avatar partial inlined
//     here), plus the _shared/img/ and the component assets/img/ asset bases.
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props / Schema / Component, mirroring component.json — which
// declares no designer props, props = {}), the render-time default chain
// (Normalize) plus strict validation (Validate), and the Go html/template render
// entrypoint (Render) reproducing the v11 markup.
//
// Faithful to the v11 template:
//   - the root carries id="mac-user-checkin-root" and
//     data-component="user_checkin_panel", with the two asset attributes
//     data-coin-img (the shared recharge-coin.png) and data-check-ico (the
//     component milestone-check.png) built from maccms.path_tpl;
//   - the hero card carries id="mac-user-checkin-hero" and
//     data-default-avatar (the component member/touxiang.png), and its avatar
//     is the shared user_avatar.twig include called with
//     {uid: user.user_id, class: 'uc-hero__avatar mac-avatar__img', size: 56};
//   - the cumulative-coin total (uc-hero__num) and the streak days
//     (mac-checkin-serial) are the v11 hardcoded "0" placeholders, and the
//     streak hint / milestones grid / CTA wrap / rules list are the v11 empty
//     containers — all populated client-side by script.js, not by the server
//     template;
//   - the static i18n keys (user_checkin_total_label, user_checkin_streak_*,
//     user_checkin_milestones_login, user_checkin_rules_title) and their
//     visible zh-Hans fallback text are reproduced verbatim.
//
// The shared user_avatar.twig chain is inlined (this package may not add a
// shared avatar package), resolving the portrait through the Portrait resolver
// and degrading exactly as the partial does: a logged-in user with a distinct
// uploaded portrait renders the <img>; a guest (uid 0) or a user whose portrait
// equals the site default renders the theme-design default_avatar when set, else
// the inline SVG fallback <span>. The theme-design default_avatar is used
// verbatim when absolute/scheme-relative (http://, https://, //, /) and passed
// through mac_url_img otherwise; "touxiang.png" marks the theme-avatar case.
//
// Fidelity notes (non-functional, semantic-equivalent differences from the
// literal v11 markup):
//   - html/template escapes the asset paths, the portrait src and the onerror
//     fallback URL contextually (attribute/CSS/URL/JS-string context), so a
//     hostile path or portrait URL cannot inject markup, a javascript: URL
//     scheme, or break out of the onerror JS string;
//   - the asset base default is "" (the v11 maccms.path_tpl defaulted to empty),
//     so with an unset PathTpl the asset attributes are the
//     page-builder-components/…-relative URLs the v11 template emits;
//   - the avatar alt is always "" (the include is called without an alt
//     parameter), so the <img> renders alt="" and the fallback <span> renders
//     aria-label="".
//
// Out of scope (integrator / SSR / shared infrastructure). The resolved portrait
// (mac_get_user_portrait), the theme-design default avatar (mac_theme_design)
// and the image URL builder (mac_url_img) are SSR/theme/shared concerns: they
// are supplied through Resolvers and degrade gracefully when nil. The
// style.css/script.js static assets are catalogued/reproduced from the v11
// sources but are not bundled here. The component is not wired into any shared
// registry, route, menu or migration, and performs no network/database/cache/
// filesystem access, so it builds and tests in a --network none container with
// GOPROXY=off.
package usercheckinpaneltemplate
