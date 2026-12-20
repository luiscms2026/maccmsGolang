// Package authmodals implements the Page Builder component "auth_modals"
// (全站登录 / 找回密码弹窗入口), the Go-native counterpart of the v11 component
// page-builder-kit/components/chrome/auth_modals/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:       page-builder-kit/components/chrome/auth_modals/template.twig
//   - props schema:   page-builder-kit/components/chrome/auth_modals/component.json
//   - styles:         page-builder-kit/components/chrome/auth_modals/style.css
//   - fixture:        page-builder-kit/components/chrome/auth_modals/fixtures/default.json
//   - shell partial:  page-builder-kit/shared/auth_modal.twig (only consumed by this component)
//   - visual partial: page-builder-kit/shared/auth_card_visual.twig (only consumed by auth_modal)
//   - foot partial:   page-builder-kit/shared/auth_modal_foot.twig (only consumed by auth_modal)
//   - config:         app/common/service/pagebuilder/PageBuilderAuthModalConfig.php
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// modal config (Config/ModalConfig) the template reads, the component.json-
// equivalent metadata and empty props schema (auth_modals declares no designer-
// configurable props — component.json "props": {}), and the Go html/template
// render entrypoint (Render) reproducing the v11 markup: the wrapper
// <div class="pb-auth-modals" data-component="auth_modals"> plus the two
// auth-modal shells (login and findpass) with their fixed ids/labels/lang keys
// and the site-wide text (welcome/hint/title/subtitle/hero) from the config.
//
// Faithful to the v11 template:
//   - the login shell renders the title/subtitle defaults and an empty footer
//     (v11 foot_mode 'unified' — auth_modal_foot emits no links for it);
//   - the findpass shell adds auth-modal__dialog--wide, auth-card--recovery and
//     auth-card__head--compact, renders no subtitle, and emits the "直接登录"
//     footer link (v11 foot_mode 'findpass');
//   - the visual block is lazy (data-pb-auth-hero-src / -srcset, no src) because
//     auth_modals always passes the default lazy_hero=true;
//   - an empty hero_image / hero_image_mobile keeps the --tint / --tint-m
//     classes and falls back to the default hero assets from Assets.
//
// Out of scope (integrator / other component tasks). The two modal bodies are
// separate page-builder-kit pieces — the login body is the auth_form component
// (page-builder-kit/components/member/auth_form/template.twig) and the findpass
// body is the shared partial page-builder-kit/shared/auth_recovery.twig — so
// Render receives their already-rendered HTML through the Body slot rather than
// duplicating their markup. Image URL resolution (maccms.path_tpl), the i18n
// layer (mac_i18n_key / data-lang translation) and the page-level base.twig
// include that mounts this component are SSR/shared concerns. The component is
// not wired into any shared registry, route, menu or the pagebuilder sanitizer
// (whose auth_modals entry already lives in
// server/service/builder/pagebuilder kitdata.go), and it performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package authmodals
