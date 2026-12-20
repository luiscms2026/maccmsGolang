package userbindpanel

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the user_bind_panel template. Every dynamic value the component owns
// is escaped contextually by html/template: the phone/email bound value and the
// CSRF token in attribute (value) context, the ac hidden value, and the
// info/bind URLs in attribute/URL context, so hostile user data cannot inject
// markup, break out of an attribute, or smuggle an unsafe URL scheme. All other
// markup and the static data-lang / data-lang-placeholder / data-placeholder
// i18n keys are data-independent constants reproduced verbatim from the v11
// Twig source.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// view is the fully-resolved template data model. The v11 template has exactly
// three mutually exclusive body branches, selected in this order (Twig
// `{% if _ch_off %}…{% elseif bind_readonly %}…{% else %}…{% endif %}`):
// channel off, already bound (readonly), and the bind form.
type view struct {
	// ChannelOff is the `_ch_off` branch (selected channel unavailable).
	ChannelOff bool
	// Readonly is the `bind_readonly` branch (already bound).
	Readonly bool
	// Form is the bind-form branch (channel open and not yet bound).
	Form bool

	// IsPhone is bind_ac == 'phone' (drives phone vs email labels/placeholders
	// and the bound value field).
	IsPhone bool

	// DataURLInfo is mac_url('user/info') (data-url-info and the back link).
	DataURLInfo string
	// DataReadonly is bind_readonly rendered as "0"/"1" (data-readonly attr).
	DataReadonly string
	// FormAction is mac_url('user/bind') (the form action).
	FormAction string
	// CSRFToken is csrf_token (the hidden __token__ field).
	CSRFToken string
	// ACValue is bind_ac (the hidden ac field).
	ACValue string
	// BoundValue is the readonly input value: user.user_phone when phone,
	// else user.user_email.
	BoundValue string
}

// Render executes the user_bind_panel template into w for cfg. It mirrors the
// v11 template: the bind channel is defaulted (ac|default('email')), the
// channel-off / readonly / form branch is selected in the v11 precedence order,
// the info/bind URLs are resolved via mac_url (or DefaultURL), and every
// dynamic value is escaped by html/template. It performs no I/O beyond writing
// to w.
func Render(w io.Writer, cfg Config) error {
	return tmpl.Execute(w, buildView(cfg))
}

// buildView resolves the whole render model.
func buildView(cfg Config) view {
	ac := normalizeAC(cfg.AC)
	v := view{
		IsPhone:      isPhoneAC(ac),
		DataURLInfo:  resolveURL(cfg.Resolvers, "user/info"),
		DataReadonly: bool01(cfg.BindReadonly),
		FormAction:   resolveURL(cfg.Resolvers, "user/bind"),
		CSRFToken:    cfg.CSRFToken,
		ACValue:      ac,
	}

	switch {
	case channelOff(ac, cfg.Channels):
		v.ChannelOff = true
	case cfg.BindReadonly:
		v.Readonly = true
		if v.IsPhone {
			v.BoundValue = cfg.User.Phone
		} else {
			v.BoundValue = cfg.User.Email
		}
	default:
		v.Form = true
	}
	return v
}

// resolveURL resolves mac_url(model) via the resolver; a nil resolver falls
// back to DefaultURL.
func resolveURL(r *Resolvers, model string) string {
	if r != nil && r.URL != nil {
		return r.URL(model)
	}
	return DefaultURL(model)
}

// bool01 mirrors Twig rendering a PHP bool (bind_readonly) as "1"/"0".
func bool01(b bool) string {
	if b {
		return "1"
	}
	return "0"
}
