// Package usermallpanel implements the Page Builder component
// "user_mall_panel" (金币商城), the Go-native counterpart of the v11 component
// page-builder-kit/components/member/user_mall_panel/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/member/user_mall_panel/template.twig
//   - props schema: page-builder-kit/components/member/user_mall_panel/component.json
//   - styles:       page-builder-kit/components/member/user_mall_panel/style.css
//   - script:       page-builder-kit/components/member/user_mall_panel/script.js
//   - fixture:      page-builder-kit/components/member/user_mall_panel/fixtures/default.json
//   - bridge:       mac_url('user/ajax_mall_exchange' | 'user/ajax_mall_goods' |
//     'user/ajax_mall_orders' | 'user/checkin' | 'user/buy' | 'user/upgrade')
//     (the controller that assigns user.user_points / goods_list / __PAGING__ /
//     param.type / param.page / param.limit for the /user/mall page).
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props / Schema / Component, mirroring component.json — which
// declares no designer props, props = {}), the render-time default chain
// (Normalize) plus strict validation (Validate), and the Go html/template render
// entrypoint (Render) reproducing the v11 markup: the shell (data-component /
// data-mac-user-mall with the points/type/page/limit/pagecount/url data
// attributes), the member-card header (title + the "兑换记录" orders trigger),
// the points hero (balance, checkin / card-redeem / recharge actions), the four
// filter tabs (全部 / VIP天数 / 充值卡密 / 下载额度), the goods grid (per-card
// type tag, name, coin cost, exchange vs sold-out button), the empty state, the
// Ajax goods pager, and the four static modals (confirm / success / orders /
// card-redeem).
//
// Faithful to the v11 template:
//   - the wrapper carries data-component="user_mall_panel" and
//     data-mac-user-mall, with data-user-points/data-type/data-page/
//     data-pagecount/data-limit and the five resolved route URLs;
//   - data-pagecount mirrors `paging.page_total|default(1)` (0/empty → 1),
//     data-page mirrors `param.page|default('1')` ("1"), and data-limit
//     mirrors `param.limit|default(20)` (20);
//   - the four tabs are hardcoded: the "全部" tab has data-um-tab="" and is
//     active when param.type is empty; the vip/card/download_quota tabs are
//     active when param.type equals their value (aria-selected + .active);
//   - the card type tag derives from mall_goods_type: vip → 视频天数
//     (mall_type_vip), card → 充值卡密 (mall_type_card), download_quota →
//     下载额度 (mall_type_download_quota); any other type renders verbatim
//     with no data-lang;
//   - stock <= 0 adds the is-soldout modifier and swaps the exchange button
//     (data-um-exchange with data-id/name/type/points/stock) for a disabled
//     "已售罄" button;
//   - the empty state (data-um-empty, "暂无商品") is hidden when goods exist;
//   - the goods pager renders only when page_total > 1 and is an in-place Ajax
//     pager (href="javascript:;" + data-um-goods-page), with the first/prev
//     links disabled on page 1 and the next/last links disabled on the last
//     page; page_prev/page_next default to 1;
//   - the four modals are static, data-independent markup (the script.js
//     hydrates their data-um-* contract at runtime).
//
// Fidelity notes (non-functional, semantic-equivalent differences from the
// literal v11 markup):
//   - the resolved route URLs (mac_url) are supplied through Config.URLs and
//     degrade to empty hrefs when unavailable (the v11 script toasts "请求失败"
//     when it needs a missing URL); they are server-controlled route paths, not
//     user data;
//   - html/template URL-sanitizes any non-http(s)/relative scheme in href
//     context (javascript: → #ZgotmplZ), which the v11 Twig + SafeHttpClient
//     equivalent also refuses.
//
// Out of scope (integrator / shared infrastructure). The route URL resolution
// (mac_url), the goods list / user points / paging assignment, and the
// style.css/script.js static assets are SSR/theme/shared concerns and are not
// bundled here (the assets are catalogued only). The component performs no
// network/database/cache/filesystem access and is not wired into any shared
// registry, route, menu or migration, so it builds and tests in a --network
// none container with GOPROXY=off.
package usermallpanel
