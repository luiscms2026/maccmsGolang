package usersub

import (
	"embed"
	"html/template"
	"io"
)

//go:embed findpass_msg.html
var findpassMsgFS embed.FS

var findpassMsgTemplates = template.Must(template.ParseFS(findpassMsgFS, "findpass_msg.html"))

// defaultFindpassMsgOK is the v11 i18n.twig findpass_msg_ok (zh-Hans) fallback
// shown in the status slot when the page API surfaces no message.
const defaultFindpassMsgOK = "若账号存在，重置指引已发送或已生效。"

// FindpassMsgPage renders GET /user/findpass-msg, the phone/email
// verification-code find-password result/status shell. v11
// (UserAuthPage::findpassMsg) renders this page unconditionally — guests and
// signed-in members both see the same shell — so the model carries only the
// shared envelope plus the optional status message. Like FindpassPage it has
// no Canonical field: member pages never emit page.canonical (08-member.md E +
// G08) and never enter the page cache.
type FindpassMsgPage struct {
	Envelope
	// PageTitle is the panel heading (v11 T.t('findpass_title', lang)); empty
	// defaults to "找回密码".
	PageTitle string `json:"page_title,omitempty"`
	// Msg is the status/result message shown in the k-auth-panel__desc slot
	// (v11 `msg|default(findpass_msg_ok)`). Empty renders the v11 default
	// findpass_msg_ok; a non-empty value is the failure/custom branch.
	Msg string `json:"msg,omitempty"`
	// Ac is the verification channel: "phone" or "email" (v11
	// UserAuthPage::findpassMsg reads ?ac= and passes it into the template
	// envelope). It is part of the wire contract for the page API, but the
	// v11 twig does not render it on the first screen (the JS enhancement
	// later decides the input channel), so this field never reaches the HTML.
	Ac string `json:"ac,omitempty"`
}

// DocTitle builds the document <title> for the /user/findpass-msg shell.
func (p FindpassMsgPage) DocTitle() string { return p.Envelope.docTitle(p.PageTitle, defaultPageTitle) }

// LangAttr returns the html lang attribute value.
func (p FindpassMsgPage) LangAttr() string { return p.Envelope.langAttr() }

// Heading returns the panel heading, defaulting to "找回密码".
func (p FindpassMsgPage) Heading() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultPageTitle
}

// Message returns the status/result message, defaulting to the v11
// findpass_msg_ok when Msg is empty.
func (p FindpassMsgPage) Message() string {
	if p.Msg != "" {
		return p.Msg
	}
	return defaultFindpassMsgOK
}

// RenderFindpassMsg executes the /user/findpass-msg template into w.
func RenderFindpassMsg(w io.Writer, p FindpassMsgPage) error {
	return findpassMsgTemplates.ExecuteTemplate(w, "findpass_msg.html", p)
}
