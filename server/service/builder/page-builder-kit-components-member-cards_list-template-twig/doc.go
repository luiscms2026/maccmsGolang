// Package cardslisttemplate implements the Page Builder "member" component
// cards_list (卡密充值：兑换表单 + 使用记录 / card-key recharge: redeem form +
// usage records), the Go-native counterpart of the v11 designer-block template
// page-builder-kit/components/member/cards_list/template.twig.
//
// v11 reference (read-only PHP, not executed):
//   - template:  page-builder-kit/components/member/cards_list/template.twig
//   - component: page-builder-kit/components/member/cards_list/component.json
//   - script:    page-builder-kit/components/member/cards_list/script.js
//     (drives [data-mac-user-cards]: form submit → payment/use_card, list fill
//     → payment/get_cards, pager rebinding; loaded by the template's <script
//     src> tag, not executed here)
//   - styles:    page-builder-kit/components/member/cards_list/style.css
//     (declared in component.json assets.css, linked out-of-band by the shell)
//
// Scope. This package owns exactly one designer block (组件不等于整站): the
// static member-block markup of the card redeem form + usage-record list, plus
// the component identity metadata (Component) and the designer props schema
// (Schema). The v11 component.json declares "props": {} — cards_list has no
// designer-configurable props — so Schema returns an empty map by construction.
// The only dynamic slots in the template are render-time context, not designer
// props:
//   - data-api-base = trim(maccms.path, '/') + "/api.php" (the JS endpoint
//     base; the script appends /payment/get_cards and /payment/use_card);
//   - the <script src> = maccms.path_tpl + "page-builder-components/cards_list/
//     script.js" (maccms.path_tpl defaults to "" — unlike notify_bell there is
//     no "/template/_shared/starter/" fallback in this template).
//
// Both values are supplied by the SSR/bridge in Context and are HTML-escaped by
// html/template (attribute-context escaping plus URL-scheme filtering for the
// script src), so there is no injection surface.
//
// Faithful to the v11 template:
//   - the root <div class="mac-cards" data-component="cards_list"
//     data-mac-user-cards data-api-base="..."> (data-mac-user-cards is the
//     script.js driver hook);
//   - a <header> with an <h2 class="member-card__title" data-lang=
//     "string_user_card">卡密充值</h2>;
//   - a <form class="mac-cards__form" data-mac-card-form autocomplete="off">
//     with two labelled fields (card_no / card_pwd, both maxlength=64,
//     required, data-lang + data-lang-placeholder) and a submit button
//     (data-mac-card-submit, data-lang="user_tj");
//   - a <h3 class="mac-cards__list-title" data-lang="user_czkjz">充值卡记录</h3>,
//     a loading <p class="mac-cards-loading muted" data-lang=
//     "string_topic_feed_loading">加载中…</p>, an empty
//     <ul class="order__list clearfix member-rows"> and an empty
//     <div class="member-page"> (the pager mount);
//   - the trailing <script src defer> loading script.js.
//
// All data-lang / data-lang-placeholder i18n keys and the visible Chinese text
// are static in the v11 template and are reproduced verbatim (they are not
// gated by mac_i18n_key in this template).
//
// Out of scope (integrator / shared infrastructure). The script.js-driven
// [data-mac-user-cards] runtime behavior (form submit, list fill, pagination,
// the payment/use_card + payment/get_cards endpoints), the style.css/script.js
// asset serving, the maccms.path / maccms.path_tpl bridge values themselves
// (05-ssr), the i18n key resolution, and any registry/route/menu/sanitizer
// wiring. The shared registry already lists cards_list with an empty props
// schema (server/service/builder/pagebuilder kitdata.go componentSchemas), so
// this package does not touch it or any shared registry, route, menu or
// migration, and performs no network, database, cache or filesystem access —
// it builds and tests in a --network none container with GOPROXY=off.
package cardslisttemplate
