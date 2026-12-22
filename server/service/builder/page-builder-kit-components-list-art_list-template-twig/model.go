package artlist

import "io"

// Item is one already-fetched art row (mac_art list element) passed opaquely to
// the card/row partials. The component never reads row fields except TypeID
// (for the cross-category split), so the concrete row type is owned by the card
// components and passed through here as-is.
type Item = any

// Context mirrors the request params the template reads for the by/order/paging
// filters plus the current category id.
type Context struct {
	// TypeID is the resolved current category id (type.id|default(obj.type_id)).
	TypeID int
	// By / Order are param.by / param.order ("" when absent).
	By    string
	Order string
	// Class / Letter / WD are the paging filters (param.*).
	Class  string
	Letter string
	WD     string
}

// RowOpts are the extra values forwarded to the art_row partial.
type RowOpts struct {
	TextOnly  bool
	NovelHome bool
}

// CardRenderer renders one art_book_card (cover grid item).
type CardRenderer func(w io.Writer, item Item) error

// RowRenderer renders one art_row (text-list item).
type RowRenderer func(w io.Writer, item Item, opts RowOpts) error

// TextColsRenderer renders the novel_home_zone_text_cols block for a text-item
// list (the cross-category split's text column).
type TextColsRenderer func(w io.Writer, items []Item, colNum int) error

// EmptyProps are the resolved empty-state props for the list_footer.
type EmptyProps struct {
	Preset    string
	Title     string
	TitleLang string
}

// EmptyRenderer renders the shared empty_state partial with EmptyProps.
type EmptyRenderer func(w io.Writer, p EmptyProps) error

// PagingRenderer renders the shared paging partial (mac_paging result).
type PagingRenderer func(w io.Writer) error

// CoverResolver resolves mac_type_cover(type_id).
type CoverResolver func(typeID int) *TypeCover

// TypeLayoutResolver resolves mac_type_layout(type_id) → "text"|"cover".
type TypeLayoutResolver func(typeID int) string

// LayoutModeResolver resolves mac_layout_mode(layout, items) → "text"|"cover".
type LayoutModeResolver func(layout string, items []Item) string

// Resolvers bundles the SSR/shared concerns the template delegates to. A nil
// Resolvers (or a nil field) means "shared data unavailable": the component
// degrades to no cover override, empty cards/rows and no footer content.
type Resolvers struct {
	Cover      CoverResolver
	TypeLayout TypeLayoutResolver
	LayoutMode LayoutModeResolver
	Card       CardRenderer
	Row        RowRenderer
	TextCols   TextColsRenderer
	Empty      EmptyRenderer
	Paging     PagingRenderer
}

// Config is the full render input for art_list.
type Config struct {
	Props     Props      `json:"props"`
	Context   Context    `json:"context"`
	Items     []Item     `json:"-"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}
