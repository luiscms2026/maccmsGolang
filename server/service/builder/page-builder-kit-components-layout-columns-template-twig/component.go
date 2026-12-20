package columns

import "fmt"

// Component identity, mirroring v11
// page-builder-kit/components/layout/columns/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "columns"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_columns"
	// Category is the component category ("layout").
	Category = "layout"
	// Kind is the component kind ("columns").
	Kind = "columns"
	// StyleMode is the component.json styleMode ("component").
	StyleMode = "component"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
)

// Props defaults and bounds (component.json props).
const (
	ColLeftMin     = 1
	ColLeftMax     = 12
	ColLeftDefault = 8

	ColRightMin     = 1
	ColRightMax     = 12
	ColRightDefault = 4

	StackAtMin     = 320
	StackAtMax     = 1600
	StackAtDefault = 720
)

// PageTypes are the component.json context.pageTypes for columns.
var PageTypes = []string{"home", "list", "detail", "sidebar"}

// Requires are the component.json context.requires (empty for columns).
var Requires = []string{}

// PeerStyles are the component.json peer_styles (empty for columns).
var PeerStyles = []string{}

// SlotNames are the component.json slots keys (the two column slots the editor
// exposes).
var SlotNames = []string{"0", "1"}

// EditorProps / RuntimeProps are the component.json data.persist lists.
var (
	EditorProps  = []string{"col_left", "col_right", "stack_at"}
	RuntimeProps = []string{"cols", "stack_at"}
)

func intPtr(v int) *int { return &v }

// Props is the typed columns props. col_left / col_right / stack_at are the
// designer-facing component.json props; cols is the runtime compat prop
// (data.persist.runtimeProps) that overrides the two-column layout with an
// arbitrary column-fraction list (e.g. [6,3,3] for three columns).
type Props struct {
	// ColLeft is the first column fraction (component.json col_left, default 8).
	// 0 means "unset": the template falls back to 8.
	ColLeft int `json:"col_left"`
	// ColRight is the second column fraction (component.json col_right, default
	// 4). 0 means "unset": the template falls back to 4.
	ColRight int `json:"col_right"`
	// StackAt is the container query breakpoint below which the grid collapses
	// to a single column (component.json stack_at, default 720). 0 means
	// "unset": the template falls back to 720.
	StackAt int `json:"stack_at"`
	// Cols is the runtime compat column-fraction list (data.persist.runtimeProps
	// "cols"). When non-empty it overrides col_left/col_right entirely.
	Cols []int `json:"cols,omitempty"`
}

// DefaultProps returns the component.json props defaults (col_left 8,
// col_right 4, stack_at 720, cols empty).
func DefaultProps() Props {
	return Props{
		ColLeft:  ColLeftDefault,
		ColRight: ColRightDefault,
		StackAt:  StackAtDefault,
		Cols:     nil,
	}
}

// Validate performs a strict schema check on the designer-facing props,
// mirroring the drop conditions of the v11 props sanitizer (kitdata.go
// componentSchemas["columns"]): a number outside its min/max is dropped by the
// sanitizer (a data-loss signal), so it is reported as an error rather than
// silently clamped. Unset (0) values are valid here — the default chain applies
// them at render time, exactly like the template's `|default` chain. cols values
// must be positive integers (each becomes a "<n>fr" grid track).
func (p Props) Validate() error {
	if p.ColLeft != 0 && (p.ColLeft < ColLeftMin || p.ColLeft > ColLeftMax) {
		return fmt.Errorf("columns: col_left %d out of range [%d,%d]", p.ColLeft, ColLeftMin, ColLeftMax)
	}
	if p.ColRight != 0 && (p.ColRight < ColRightMin || p.ColRight > ColRightMax) {
		return fmt.Errorf("columns: col_right %d out of range [%d,%d]", p.ColRight, ColRightMin, ColRightMax)
	}
	if p.StackAt != 0 && (p.StackAt < StackAtMin || p.StackAt > StackAtMax) {
		return fmt.Errorf("columns: stack_at %d out of range [%d,%d]", p.StackAt, StackAtMin, StackAtMax)
	}
	for i, c := range p.Cols {
		if c <= 0 {
			return fmt.Errorf("columns: cols[%d] must be a positive integer, got %d", i, c)
		}
	}
	return nil
}

// PropSchema is one component.json props entry. Defaults are carried on Props
// (DefaultProps), not in the schema — the same split as the pagebuilder
// sanitizer (defaults live in scaffoldDefaults).
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Min     *int   `json:"min,omitempty"`
	Max     *int   `json:"max,omitempty"`
	Trait   string `json:"trait,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props
// field-for-field. The runtime cols prop is intentionally absent: it is not a
// designer-facing prop in component.json (it is a data.persist.runtimeProps
// entry), so it lives on Props but not in this schema.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"col_left":  {Type: "number", Default: ColLeftDefault, Min: intPtr(ColLeftMin), Max: intPtr(ColLeftMax), Trait: "col_left"},
		"col_right": {Type: "number", Default: ColRightDefault, Min: intPtr(ColRightMin), Max: intPtr(ColRightMax), Trait: "col_right"},
		"stack_at":  {Type: "number", Default: StackAtDefault, Min: intPtr(StackAtMin), Max: intPtr(StackAtMax), Trait: "stack_at"},
	}
}

// ContextSchema mirrors the component.json "context" block.
type ContextSchema struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// DataSchema mirrors the component.json "data.persist" block.
type DataSchema struct {
	EditorProps  []string `json:"editorProps"`
	RuntimeProps []string `json:"runtimeProps"`
}

// Meta is the component.json-equivalent definition for columns.
type Meta struct {
	ID         string                `json:"id"`
	LabelKey   string                `json:"label_key"`
	Category   string                `json:"category"`
	Kind       string                `json:"kind"`
	StyleMode  string                `json:"style_mode"`
	Palette    bool                  `json:"palette"`
	PeerStyles []string              `json:"peer_styles"`
	Slots      map[string][]any      `json:"slots"`
	Assets     map[string]string     `json:"assets"`
	Props      map[string]PropSchema `json:"props"`
	Context    ContextSchema         `json:"context"`
	Data       DataSchema            `json:"data"`
}

// Component returns the full component.json-equivalent metadata.
func Component() Meta {
	return Meta{
		ID:         ComponentID,
		LabelKey:   LabelKey,
		Category:   Category,
		Kind:       Kind,
		StyleMode:  StyleMode,
		Palette:    false,
		PeerStyles: append([]string{}, PeerStyles...),
		Slots:      map[string][]any{"0": {}, "1": {}},
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: ContextSchema{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
		Data: DataSchema{
			EditorProps:  append([]string{}, EditorProps...),
			RuntimeProps: append([]string{}, RuntimeProps...),
		},
	}
}
