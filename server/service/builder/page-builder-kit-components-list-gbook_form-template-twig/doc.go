// Package gbookform is the Go rendering component for the v11
// page-builder-kit gbook_form list block (PB47).
//
// gbook_form is the guestbook compose form (palette:false, palette_inject:true,
// kind form). It renders the avatar (user portrait / letter / guest), the
// 我要留言 title, an optional hint, and a POST form with a csrf token, a
// gbook_content textarea, an optional captcha row (mac_verify_on) and the submit
// button.
//
// Scope: this package owns the typed Props (show_hint boolean, _uid), the
// avatar/title/hint/form render entry, Schema/Component metadata and
// component-level tests. The runtime user/guestbook/csrf state and the
// mac_url_img / mac_url / mac_verify_on helpers are injected through Context and
// Resolvers; nil seams degrade to safe empty values rather than fabricating
// data.
//
// The component id ("gbook_form") and its props schema (show_hint boolean)
// already exist in the pagebuilder kitdata (knownComponentIDs and
// componentSchemas) and in scaffold_defaults ("show_hint": true); scaffold.go
// places gbook_form on gbook pages. This package does not wire the runtime
// registry, page tree, presets, SSR first-paint, migrations, or shared
// partials — those are the integration owner's (W07) concern.
package gbookform
