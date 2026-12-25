// Package rankthemeboards is the Go rendering component for the v11
// page-builder-kit rank_theme_boards rank block (PB108). rank_theme_boards
// renders a list of np2_rank_board sections, one per entry of the theme-design
// rank-boards config (mac_rank_boards). It has no designer props; the board list
// and each np2_rank_board section are injected through Resolvers. See doc.go for
// scope and W07 gaps.
package rankthemeboards

import "io"

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "rank_theme_boards"
	LabelKey    = "admin/themedesign/pb_block_rank_panel"
	Category    = "rank"
	Kind        = "rank"
	CSSAsset    = "style.css"
	JSAsset     = "script.js"
)

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"rank"}

// Requires are the component.json context.requires.
var Requires = []string{"maccms"}

// PeerStyles are the component.json peer_styles (empty).
var PeerStyles = []string{}

// Board is one mac_rank_boards() entry.
type Board struct {
	// Title is board.title.
	Title string `json:"title"`
	// TypeID is board.type_id.
	TypeID int `json:"type_id"`
	// Num is board.num.
	Num int `json:"num"`
	// Mid is board.mid (default 1).
	Mid int `json:"mid"`
}

// Props is empty: rank_theme_boards has no designer props.
type Props struct{}

// DefaultProps returns the (empty) component.json defaults.
func DefaultProps() Props { return Props{} }

// Validate performs a strict schema check (no props → always valid).
func (Props) Validate() error { return nil }

// PropSchema is one component.json props entry (none declared).
type PropSchema struct{}

// Schema returns the props schema as data (empty).
func Schema() map[string]PropSchema { return map[string]PropSchema{} }

// ContextSchema mirrors component.json context.
type ContextSchema struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta mirrors the component.json-equivalent definition.
type Meta struct {
	ID         string                `json:"id"`
	LabelKey   string                `json:"label_key"`
	Category   string                `json:"category"`
	Kind       string                `json:"kind"`
	StyleMode  string                `json:"style_mode,omitempty"`
	PeerStyles []string              `json:"peer_styles"`
	Assets     map[string]string     `json:"assets"`
	Props      map[string]PropSchema `json:"props"`
	Context    ContextSchema         `json:"context"`
}

// Component returns the full component.json-equivalent metadata.
func Component() Meta {
	return Meta{
		ID:         ComponentID,
		LabelKey:   LabelKey,
		Category:   Category,
		Kind:       Kind,
		StyleMode:  "component",
		PeerStyles: append([]string{}, PeerStyles...),
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: ContextSchema{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}

// Resolvers bundles the SSR/shared concerns the template delegates to.
type Resolvers struct {
	// Boards resolves mac_rank_boards() (the theme-design rank-boards list).
	Boards func() []Board
	// Board renders one np2_rank_board section.
	Board func(w io.Writer, b Board) error
}

// Config is the full render input for rank_theme_boards.
type Config struct {
	Props     Props      `json:"props"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}
