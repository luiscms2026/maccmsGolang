// Member account-binding page (v11 GET /user/bind, UserBindPage::bind,
// theme/kanju/html/user/bind.twig) rendered as a server-side, JavaScript-free
// first screen.
//
// Faithful to v11: the first screen is the back bar (绑定手机/绑定邮箱), the
// binding form (to + verification code + current password) or the already-bound
// readonly state. The send-code / bind submit actions are progressive
// enhancement (data-k-* hooks, POST /api/user/bind/*) and intentionally absent
// here.
package user

import (
	"embed"
	"html/template"
	"io"
)

//go:embed bind.html
var bindFS embed.FS

var bindTmpl = template.Must(template.ParseFS(bindFS, "bind.html"))

// BindPage is the typed model for the account-binding first screen.
type BindPage struct {
	Envelope
	// AC is the account type to bind: "phone" or "email" (default "email").
	AC string `json:"ac,omitempty"`
	// Readonly reports the already-bound state.
	Readonly bool `json:"readonly,omitempty"`
	// Phone / Email carry the already-bound value for the readonly state.
	Phone string `json:"phone,omitempty"`
	Email string `json:"email,omitempty"`
}

// IsPhone reports whether AC is "phone".
func (p BindPage) IsPhone() bool { return p.AC == "phone" }

// TitleOr returns the page title (绑定手机/绑定邮箱).
func (p BindPage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	if p.IsPhone() {
		return "绑定手机"
	}
	return "绑定邮箱"
}

// ValueOr returns the already-bound value for the readonly state.
func (p BindPage) ValueOr() string {
	if p.IsPhone() {
		return p.Phone
	}
	return p.Email
}

// LabelOr returns the field label (手机/邮箱).
func (p BindPage) LabelOr() string {
	if p.IsPhone() {
		return "手机"
	}
	return "邮箱"
}

// RenderBind executes the account-binding template into w.
func RenderBind(w io.Writer, p BindPage) error {
	return bindTmpl.Execute(w, p)
}
