// Package authpage is the Go rendering component for the v11 page-builder-kit
// auth_page member block (PB68).
//
// auth_page renders the unified login / register / find-password page
// (palette:false, kind member, styleMode peer_only): a full-page layout with
// hero (split), mobile banner, language dropdown and three panels (login /
// findpass / findpass_msg).
//
// Scope: this package owns the typed Props (panel / expand_invite / hero_* /
// show_hero / layout), the page-title/desc resolution, the banner resolution,
// Schema/Component metadata and component-level tests. The form bodies
// (auth_form + auth_findpass_form / auth_findpass_msg), the i18n/lang helpers
// (front_langs / mac_i18n_key), and the msg-channels / mac_url / mac_url_img
// helpers are injected through Resolvers; nil seams degrade rather than
// fabricating data.
//
// The component id ("auth_page") and its props schema already exist in the
// pagebuilder kitdata (knownComponentIDs and componentSchemas); scaffold.go
// places auth_page on member login/findpass pages. This package does not wire
// the runtime registry, page tree, presets, SSR first-paint, migrations, or
// shared partials — those are the integration owner's (W07) concern.
package authpage
