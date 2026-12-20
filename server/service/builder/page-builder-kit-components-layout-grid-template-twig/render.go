package grid

import (
	"bytes"
	"embed"
	"html/template"
	"io"
	"strconv"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the grid template. The only dynamic value the component itself owns
// is MinW (a CSS custom-property value, rendered in the style attribute where
// html/template applies CSS-context escaping); each child's HTML is injected
// verbatim because the shared block dispatcher escapes its own output (the
// media_related_panel convention).
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// Item is one slots.children entry (a raw child block). The grid reads nothing
// from it — the shared page_builder/block.twig dispatcher does — so it is
// passed through opaquely, exactly like the v11
// `{% include "page_builder/block.twig" with {block: child, ...} %}`.
type Item = any

// BlockRenderer renders one child block via the shared page_builder/block.twig
// dispatcher (SSR/shared concern). It must write already-escaped HTML; grid
// injects the result verbatim. path is the child's pb_path
// (Config.PbPath + "/children/" + index) and preview is pb_preview, both
// forwarded unchanged from the grid's own render context.
type BlockRenderer func(w io.Writer, child Item, path string, preview bool) error

// Config is the full render input for grid: the designer props, the positional
// children slot, the block path/context, and the injected block dispatcher.
type Config struct {
	Props Props `json:"props"`

	// Children are the slots.children entries (the implicit positional
	// children slot), in declaration order.
	Children []Item `json:"children,omitempty"`

	// PbPath is the grid block's own pb_path; child paths are
	// PbPath + "/children/" + index, mirroring the v11
	// `pb_path ~ '/children/' ~ j`.
	PbPath string `json:"pb_path,omitempty"`

	// Preview is pb_preview (the designer preview flag), forwarded to the block
	// renderer.
	Preview bool `json:"preview,omitempty"`

	// Block renders one child block via the shared block dispatcher; nil (or a
	// renderer error) yields an empty slot, mirroring a slot with no child.
	// Not part of the JSON contract.
	Block BlockRenderer `json:"-"`
}

// DefaultConfig returns the kit defaults: the component.json props, no children
// and an empty pb_path.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}

// view is the fully-resolved template data model. Children hold the
// pre-rendered child HTML (already escaped by the block dispatcher), in slot
// order.
type view struct {
	Rankmods bool
	MinW     string
	Children []template.HTML
}

// Render executes the grid template into w for cfg. It mirrors the v11
// template: the props default chain is applied, the variant selects the
// rankmods (child-wrapping) or auto branch, and every child is rendered
// through the injected block dispatcher with its computed pb_path. It performs
// no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	cfg = normalizeConfig(cfg)
	return tmpl.Execute(w, buildView(cfg))
}

// normalizeConfig fills empty render inputs with the kit defaults.
func normalizeConfig(cfg Config) Config {
	cfg.Props = NormalizeProps(cfg.Props)
	return cfg
}

// buildView resolves the whole render model: the variant branch flag, the
// CSS minimum and the pre-rendered children.
func buildView(cfg Config) view {
	children := make([]template.HTML, 0, len(cfg.Children))
	for j, child := range cfg.Children {
		children = append(children, renderBlock(cfg.Block, child, childPath(cfg.PbPath, j), cfg.Preview))
	}
	return view{
		Rankmods: cfg.Props.Variant == VariantRankmods,
		MinW:     cfg.Props.Min,
		Children: children,
	}
}

// childPath mirrors the v11 `pb_path ~ '/children/' ~ j` concatenation.
func childPath(base string, j int) string {
	return base + "/children/" + strconv.Itoa(j)
}

// renderBlock invokes the shared block dispatcher; nil (or an error) renders an
// empty slot.
func renderBlock(block BlockRenderer, child Item, path string, preview bool) template.HTML {
	if block == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := block(&buf, child, path, preview); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}
