package pagebuilder

import (
	"io"

	iconbellinline "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-notify_bell-icons-icon-bell-inline-twig"
	notifybelltemplate "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-notify_bell-template-twig"
)

// This file is the pagebuilder runtime entry for the notify_bell chrome widget
// (PB02). notify_bell is not a palette block and never lives in a page-tree
// region: in v11 it is included by the shared site header bar
// (page-builder-kit/shared/site_header_bar.twig:118), gated on the
// authenticated user (site_header_bar.twig:117 {% if user.user_id %}). This
// entry therefore renders the widget directly from a resolved runtime context
// (not from a JSON block), reusing the notifybelltemplate component verbatim.

// NotifyBellRuntime is the resolved runtime context the notify_bell widget
// needs. It mirrors the two values the v11 template reads from the shared Twig
// context — maccms.path_tpl and mac_url('user/notify') — plus the login gate
// that the site header bar applies before the include.
type NotifyBellRuntime struct {
	// PathTpl is maccms.path_tpl (the theme asset base). Empty falls back to
	// the v11 default "/template/_shared/starter/".
	PathTpl string
	// NotifyURL is mac_url('user/notify') (the notify-center link). Empty falls
	// back to the v11 default "/user/notify".
	NotifyURL string
	// LoggedIn is the v11 user.user_id truthiness (site_header_bar.twig:117):
	// the bell is rendered only for authenticated users. It defaults to false,
	// so an anonymous request renders no bell (no leak of the notify chrome).
	LoggedIn bool
}

// RenderNotifyBell renders the notify_bell chrome widget for rt. When
// rt.LoggedIn is false it writes nothing (the v11 site header only includes
// the bell for authenticated users); otherwise it writes the bell markup, with
// empty PathTpl / NotifyURL falling back to the v11 defaults. It performs no
// I/O beyond writing to w.
func RenderNotifyBell(w io.Writer, rt NotifyBellRuntime) error {
	if !rt.LoggedIn {
		return nil
	}
	return notifybelltemplate.Render(w, notifybelltemplate.Context{
		PathTpl:   rt.PathTpl,
		NotifyURL: rt.NotifyURL,
	})
}

// RenderNotifyBellIcon renders the inline icon-bell fragment (the v11
// icon-bell.inline.twig body) to w, wired to the notify_bell icon slice. The
// bell icon is rendered in mode "inline" by the notify_bell template — the
// .svg img variant is never referenced at runtime — so no separate static
// asset is served for the glyph; the style.css / script.js assets (declared in
// Component()) are served out-of-band by the theme asset path, not here.
func RenderNotifyBellIcon(w io.Writer) error {
	return iconbellinline.Render(w)
}
