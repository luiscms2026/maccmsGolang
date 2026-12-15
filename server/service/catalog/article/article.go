// Package article implements the D03 article chapter/page read model: the
// v11 "$$$"-joined title/note/content column split, the page-count and
// pagination boundary logic, and the single-page read view served by
// GET /api/arts/{id}/pages/{page}.
//
// It is a pure, self-contained slice. Persistence, visibility and the
// identity-based access check (restricted) are expressed by callers; this
// package only derives the chapter structure and page views from the three
// text columns. Semantics mirror v11 ArtPublicService::splitPages /
// pageExists / pageFromDetail (app/common/service/ArtPublicService.php).
package article

import "strings"

// Separator is the v11 page delimiter inside the title/note/content columns.
const Separator = "$$$"

// Body is one page's raw triple after splitting the three columns.
type Body struct {
	Title   string
	Note    string
	Content string
}

// Split splits v11 "$$$"-joined columns into pages. The page count is the
// maximum number of segments across the three columns; an empty column
// contributes zero segments, so an article whose three columns are all empty
// has zero pages. A trailing separator yields a trailing empty segment,
// matching v11 explode semantics.
func Split(title, note, content string) []Body {
	titles := splitColumn(title)
	notes := splitColumn(note)
	contents := splitColumn(content)

	n := len(titles)
	if len(notes) > n {
		n = len(notes)
	}
	if len(contents) > n {
		n = len(contents)
	}

	bodies := make([]Body, n)
	for i := 0; i < n; i++ {
		bodies[i] = Body{
			Title:   segment(titles, i),
			Note:    segment(notes, i),
			Content: segment(contents, i),
		}
	}
	return bodies
}

// splitColumn mirrors v11: an empty column yields zero segments; otherwise it
// is exploded on Separator.
func splitColumn(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, Separator)
}

// segment returns parts[i], or "" when i is past the end of parts.
func segment(parts []string, i int) string {
	if i < len(parts) {
		return parts[i]
	}
	return ""
}

// Meta is the identity-independent public per-page descriptor returned in an
// article detail's `pages` field.
type Meta struct {
	Page          int
	Title         string
	TitleFallback bool
}

// Page is the assembled single-page read view for
// GET /api/arts/{id}/pages/{page}. Prev and Next are nil at the first and
// last page respectively, matching v11's nullable prev/next.
type Page struct {
	Page            int
	PageCount       int
	Title           string
	TitleFallback   bool
	Note            string
	Content         string
	ContentFallback bool
	Restricted      bool
	Prev            *int
	Next            *int
}

// Model is the identity-independent article chapter read model: the page
// bodies split from the columns plus the language-fallback flag.
type Model struct {
	bodies   []Body
	fallback bool
}

// New builds a Model from v11 "$$$"-joined columns. fallback marks a
// non-default language reading default-language pages (no per-page
// translation): TitleFallback and ContentFallback are then true.
func New(title, note, content string, fallback bool) *Model {
	return &Model{bodies: Split(title, note, content), fallback: fallback}
}

// Count returns the number of pages in the model.
func (m *Model) Count() int {
	return len(m.bodies)
}

// Fallback reports whether the model reads default-language pages for a
// non-default language (no per-page translation).
func (m *Model) Fallback() bool {
	return m.fallback
}

// Bodies returns a copy of the split page bodies.
func (m *Model) Bodies() []Body {
	return append([]Body(nil), m.bodies...)
}

// Meta returns the public per-page descriptors.
func (m *Model) Meta() []Meta {
	out := make([]Meta, len(m.bodies))
	for i, b := range m.bodies {
		out[i] = Meta{
			Page:          i + 1,
			Title:         b.Title,
			TitleFallback: m.fallback,
		}
	}
	return out
}

// InBounds reports whether page is a valid 1-based page number for the model.
func (m *Model) InBounds(page int) bool {
	return page >= 1 && page <= len(m.bodies)
}

// Page assembles the read view for a 1-based page number. restricted blanks
// note/content but preserves title, page_count and prev/next (v11 keeps the
// page structure and only empties the restricted text). ok is false when the
// page number is out of bounds; v11 returns 404 for both a missing article
// and an out-of-range page without distinguishing them.
func (m *Model) Page(page int, restricted bool) (Page, bool) {
	if !m.InBounds(page) {
		return Page{}, false
	}

	i := page - 1
	b := m.bodies[i]

	p := Page{
		Page:            page,
		PageCount:       len(m.bodies),
		Title:           b.Title,
		TitleFallback:   m.fallback,
		ContentFallback: m.fallback,
		Restricted:      restricted,
	}
	if !restricted {
		p.Note = b.Note
		p.Content = b.Content
	}
	if page > 1 {
		prev := page - 1
		p.Prev = &prev
	}
	if page < len(m.bodies) {
		next := page + 1
		p.Next = &next
	}
	return p, true
}

// LatestChapter returns the last non-empty trimmed segment of a "$$$"-joined
// title column — the v11 list-card "latest chapter" field. It returns "" for
// an empty title or a title with no non-empty segment.
func LatestChapter(title string) string {
	if title == "" {
		return ""
	}
	parts := strings.Split(title, Separator)
	for i := len(parts) - 1; i >= 0; i-- {
		if s := strings.TrimSpace(parts[i]); s != "" {
			return s
		}
	}
	return ""
}
