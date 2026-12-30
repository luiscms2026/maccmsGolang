package authform

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// view is the template data model.
type view struct {
	ExpandInvite bool
	CSRF         string
}

// Render executes the auth_form template into w for cfg. It mirrors the v11
// template: the unified form (csrf, account, password + eye toggle, invite
// code, submit) with the expand_invite toggle state. It performs no I/O beyond
// writing to w.
func Render(w io.Writer, cfg Config) error {
	p := cfg.Props.Normalize()
	return tmpl.Execute(w, view{ExpandInvite: p.ExpandInvite, CSRF: cfg.Context.CSRF})
}
