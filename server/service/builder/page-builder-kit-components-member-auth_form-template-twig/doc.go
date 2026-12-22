// Package authform is the Go rendering component for the v11 page-builder-kit
// auth_form member block (PB67).
//
// auth_form renders the unified login/register form (palette:false, kind member,
// category member): account + password (+ eye toggle) + optional invite code +
// submit, with a csrf token.
//
// Scope: this package owns the typed Props (expand_invite), the form render
// entry, Schema/Component metadata and component-level tests. The csrf token is
// injected through Context; the chevron-down icon and the eye/password icons are
// component-local and inlined.
//
// The component id ("auth_form") and its props schema (expand_invite) already
// exist in the pagebuilder kitdata (knownComponentIDs and componentSchemas).
// This package does not wire the runtime registry, page tree, presets, SSR
// first-paint, migrations, or shared partials — those are the integration
// owner's (W07) concern.
package authform
