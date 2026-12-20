// Package memberprofilecard implements the Page Builder component
// "member_profile_card" (会员侧栏身份卡), the Go-native counterpart of the v11
// component page-builder-kit/components/member/member_profile_card/template.twig
// plus its component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/member/member_profile_card/template.twig
//   - props schema: page-builder-kit/components/member/member_profile_card/component.json
//   - styles:       page-builder-kit/components/member/member_profile_card/style.css
//   - script:       page-builder-kit/components/member/member_profile_card/script.js
//   - fixture:      page-builder-kit/components/member/member_profile_card/fixtures/default.json
//   - shared avatar partial (include): page-builder-kit/shared/user_avatar.twig
//     (synced to page-builder-components/_shared/user_avatar.twig)
//   - bridge: app/common/twig/PageBuilderMacBridge.php (mac_url) and the
//     user/* fixed route table (mac_url('user/info') → "/user/info").
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props/Schema/Component, mirroring component.json — which
// declares no designer props, props = {}), and the Go html/template render
// entrypoint (Render) reproducing the v11 markup: a logged-in branch (an
// <a class="member-profile" data-component="member_profile_card"> linking to
// mac_url('user/info') with the avatar, the user name and the group name) and
// a guest branch (a <div class="member-profile member-profile--guest"> carrying
// the 请先登录 prompt).
//
// Faithful to the v11 template:
//   - the login guard is exactly `user.user_id|default(0)` truthiness: a
//     non-zero user_id renders the logged-in <a>; a zero user_id (or an unset
//     user) renders the guest <div>;
//   - the logged-in link carries the static data-lang-title="user_zlxg" and
//     title="资料修改" attributes and its href is mac_url('user/info')
//     (default "/user/info");
//   - the avatar is the shared user_avatar.twig partial invoked with the fixed
//     args {uid: user.user_id, class: 'member-profile__avatar', size: 44} (no
//     alt), injected through Resolvers.Avatar with nil meaning "no avatar
//     markup" (the same contract as the member_shell sibling);
//   - the <strong class="member-profile__name"> and <span
//     class="member-profile__group"> meta always render (the group label is
//     user.group.group_name with the empty-string default, so an empty group
//     renders an empty label);
//   - the guest branch is the static <div class="member-profile
//     member-profile--guest"><p class="member-profile__guest" data-lang=
//     "user_please_login">请先登录</p></div>.
//
// Out of scope (integrator / shared infrastructure). The avatar portrait
// resolution (user upload > theme default_avatar > site touxiang > inline SVG
// fallback) lives in the shared page-builder-kit/shared/user_avatar.twig
// partial — a separate shared/SSR concern (not bundled here) — so this package
// receives the already-rendered avatar HTML through Resolvers.Avatar and
// degrades to no avatar markup when the resolver is absent. The
// mac_url('user/info') result is supplied through Resolvers.URL (or
// DefaultURL "/user/info"). The style.css/script.js static assets are
// catalogued in the component.json metadata but not bundled here. The props
// sanitizer already registers member_profile_card with an empty schema
// (server/service/builder/pagebuilder kitdata.go
// componentSchemas["member_profile_card"]); this package does not touch that
// shared registry, any route, menu or migration, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package memberprofilecard
