// Member "我的收藏" page (v11 GET /user/favs, UserRecords::favs,
// theme/kanju/html/user/favs.twig) rendered as a server-side, JavaScript-free
// first screen.
//
// Faithful to v11: the favorites list body is intentionally not SSR'd
// (issue #2156 — it is fetched by the Bearer API on the client), so the first
// screen renders the favorites chrome: the title bar, the count, the
// manage/clear tools, the search box and the loading placeholder, all bound to
// the same data-k-favs-* hooks v11 emits. The list/load-more behaviour is
// progressive enhancement (Alpine.js/htmx) and is intentionally absent here.
package user

import (
	"embed"
	"html/template"
	"io"
)

//go:embed favs.html
var favsFS embed.FS

var favsTmpl = template.Must(template.ParseFS(favsFS, "favs.html"))

const (
	// favsTitle is T.t('member_favs', 'zh-Hans') ("我的收藏").
	favsTitle = "我的收藏"
	// favsDefaultPerPage is the v11 records.per_page default (20).
	favsDefaultPerPage = 20
)

// FavsPage is the typed model for the "我的收藏" first screen. Every field
// that reaches the browser is escaped contextually by html/template.
type FavsPage struct {
	Envelope
	// Mid is the content-module filter (v11 mid, one of 1/2/3/8/12, else 0).
	Mid int `json:"mid,omitempty"`
	// PageN is the current page echoed into the data-k-favs-page-n hook.
	PageN int `json:"page_n,omitempty"`
	// PerPage is the page size echoed into the data-k-favs-per-page hook; 0
	// falls back to 20.
	PerPage int `json:"per_page,omitempty"`
}

// TitleOr returns the page title, defaulting to "我的收藏".
func (p FavsPage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return favsTitle
}

// PerPageOr returns the page size, defaulting to 20.
func (p FavsPage) PerPageOr() int {
	if p.PerPage > 0 {
		return p.PerPage
	}
	return favsDefaultPerPage
}

// PageNOr returns the current page, defaulting to 1.
func (p FavsPage) PageNOr() int {
	if p.PageN > 0 {
		return p.PageN
	}
	return 1
}

// RenderFavs executes the "我的收藏" template into w.
func RenderFavs(w io.Writer, p FavsPage) error {
	if p.Title == "" {
		p.Title = favsTitle
	}
	return favsTmpl.Execute(w, p)
}
