// Member "我的动态/会话记录" page (v11 GET /user/dynamics,
// UserDynamics::dynamics, theme/kanju/html/user/dynamics.twig) rendered as a
// server-side, JavaScript-free first screen.
//
// Faithful to v11: the dynamics list body is not SSR'd (issue #2153 — it is
// fetched by the Bearer API on the client), so the first screen renders the
// sessions chrome: the title bar, the count, the clear tool, the search box and
// the empty state, all bound to the same data-k-* hooks v11 emits. The
// list/cloud behaviour is progressive enhancement and intentionally absent.
package user

import (
	"embed"
	"html/template"
	"io"
)

//go:embed dynamics.html
var dynamicsFS embed.FS

var dynamicsTmpl = template.Must(template.ParseFS(dynamicsFS, "dynamics.html"))

const (
	// dynamicsTitle is T.t('member_sessions', 'zh-Hans') ("会话记录").
	dynamicsTitle = "会话记录"
)

// DynamicsPage is the typed model for the "我的动态" first screen.
type DynamicsPage struct {
	Envelope
	// AIEnabled reports whether the "去AI聊天" entry renders (v11
	// ai_search_enabled).
	AIEnabled bool `json:"ai_search_enabled,omitempty"`
}

// TitleOr returns the page title, defaulting to "会话记录".
func (p DynamicsPage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return dynamicsTitle
}

// RenderDynamics executes the "我的动态" template into w.
func RenderDynamics(w io.Writer, p DynamicsPage) error {
	if p.Title == "" {
		p.Title = dynamicsTitle
	}
	return dynamicsTmpl.Execute(w, p)
}
