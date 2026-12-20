package userunbindpanel

import (
	"embed"
	"html/template"
	"io"
	"net/url"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the user_unbind_panel template. Every dynamic value the component
// owns is escaped contextually by html/template (the email/phone values in
// text context, the bind/unbind URLs in attribute/URL context), so a hostile
// value or URL cannot inject markup or an unsafe URL scheme. The data-lang keys
// and their zh fallback text are static template content reproduced verbatim
// from the v11 Twig.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// view is the fully-resolved template data model.
type view struct {
	URLUnbind string // data-url-unbind (mac_url('user/unbind'))
	// Email row.
	ShowEmail    bool   // msg_ch.email || u_email != ''
	EmailBound   bool   // u_email != ''
	Email        string // trimmed u_email
	URLBindEmail string // mac_url('user/bind', {ac: email})
	// Phone row.
	ShowPhone    bool   // msg_ch.phone || u_phone != ''
	PhoneBound   bool   // u_phone != ''
	Phone        string // trimmed u_phone
	URLBindPhone string // mac_url('user/bind', {ac: phone})
}

// Render executes the user_unbind_panel template into w for cfg. It mirrors the
// v11 template: the user email/phone are trimmed, the row-visibility rule
// (channel enabled OR value bound) is applied, the bind/unbind URLs are
// resolved, and each dynamic value is escaped by html/template. It performs no
// I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	return tmpl.Execute(w, buildView(cfg))
}

// buildView resolves the whole render model.
func buildView(cfg Config) view {
	email := strings.TrimSpace(cfg.User.Email)
	phone := strings.TrimSpace(cfg.User.Phone)

	return view{
		URLUnbind:    macURL(cfg.Resolvers, "user/unbind", nil),
		ShowEmail:    cfg.Channels.Email || email != "",
		EmailBound:   email != "",
		Email:        email,
		URLBindEmail: macURL(cfg.Resolvers, "user/bind", map[string]string{"ac": "email"}),
		ShowPhone:    cfg.Channels.Phone || phone != "",
		PhoneBound:   phone != "",
		Phone:        phone,
		URLBindPhone: macURL(cfg.Resolvers, "user/bind", map[string]string{"ac": "phone"}),
	}
}

// macURL resolves mac_url(action, params) via the resolver; a nil resolver
// falls back to DefaultURL.
func macURL(r *Resolvers, action string, params map[string]string) string {
	if r != nil && r.URL != nil {
		return r.URL(action, params)
	}
	return DefaultURL(action, params)
}

// DefaultURL returns the kit default href for mac_url(action, params),
// mirroring v11 mac_url for the fixed user/* routes (V10UrlBuilder FIXED
// table): "/" + action with the surrounding slashes trimmed, plus an
// http_build_query-style query string for any params.
func DefaultURL(action string, params map[string]string) string {
	base := "/" + strings.Trim(action, "/")
	if len(params) == 0 {
		return base
	}
	q := url.Values{}
	for k, v := range params {
		q.Set(k, v)
	}
	return base + "?" + q.Encode()
}
