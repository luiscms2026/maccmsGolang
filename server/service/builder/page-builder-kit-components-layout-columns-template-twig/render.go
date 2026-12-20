package columns

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the columns template. The only dynamic values are the style custom
// properties (built from integer column fractions via buildStyle) and the
// already-escaped child HTML (injected verbatim as template.HTML), so there is
// no user-controlled string for html/template to escape here.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// Block is one child block datum passed opaquely to the BlockRenderer.
type Block = any

// BlockRenderer renders one child block (the page_builder/block.twig include
// equivalent). It receives the block datum, the pb_path prefix for the slot
// position (pb_path/i/j) and whether preview is on, and must write
// already-escaped HTML; columns injects the result verbatim.
type BlockRenderer func(w io.Writer, block Block, path string, preview bool) error

// Config is the full render input for columns: the designer props, the preview
// flag and the slot children. The Block renderer is an SSR/theme-layer concern;
// nil renders no children (empty columns).
type Config struct {
	Props   Props `json:"props"`
	Preview bool  `json:"preview"`
	// Slots is the positional slot list: Slots[i] is the child blocks of column
	// i (v11 slots[i] / slots["i"]). The caller (SSR/pagebuilder) resolves the
	// block's slots map/list into this positional form.
	Slots [][]Block `json:"slots,omitempty"`
	// Path is the pb_path prefix (v11 pb_path ~ '/' ~ i ~ '/' ~ j).
	Path string `json:"path,omitempty"`
	// Block renders one child block (the page_builder/block.twig include).
	Block BlockRenderer `json:"-"`
}

// DefaultConfig returns the kit defaults: the component.json props, no
// preview, no slot children and no path/block renderer.
func DefaultConfig() Config {
	return Config{
		Props:   DefaultProps(),
		Preview: false,
		Slots:   nil,
		Path:    "",
		Block:   nil,
	}
}

// view is the fully-resolved template data model.
type view struct {
	Style   template.CSS // the --pb-cols/--pb-stack-at custom property value (int-derived, safe)
	Columns []columnView // the emitted column wrappers (preview: all; prod: non-empty only)
}

// columnView is one <div class="bili-columns__col"> wrapper.
type columnView struct {
	Children template.HTML // already-rendered child blocks
}

// Render executes the columns template into w for cfg. It mirrors the v11
// template: the cols/stack_at default chain is applied, each column's children
// are rendered through the Block renderer, preview emits every column while
// production emits only non-empty columns. It performs no I/O beyond writing
// to w.
func Render(w io.Writer, cfg Config) error {
	return tmpl.Execute(w, buildView(cfg))
}

// resolveCols mirrors the template's cols chain:
// props.cols (non-empty) → [props.col_left|default(8), props.col_right|default(4)].
func resolveCols(p Props) []int {
	if len(p.Cols) > 0 {
		return append([]int{}, p.Cols...)
	}
	left := p.ColLeft
	if left == 0 {
		left = ColLeftDefault
	}
	right := p.ColRight
	if right == 0 {
		right = ColRightDefault
	}
	return []int{left, right}
}

// resolveStackAt mirrors props.stack_at|default(720).
func resolveStackAt(p Props) int {
	if p.StackAt == 0 {
		return StackAtDefault
	}
	return p.StackAt
}

// buildStyle builds the --pb-cols/--pb-stack-at custom property value: each
// column fraction c becomes "cfr" and is joined with a space. The result is
// int-derived (no user strings), so it is safe to interpolate into style="".
func buildStyle(cols []int, stackAt int) string {
	parts := make([]string, len(cols))
	for i, c := range cols {
		parts[i] = strconv.Itoa(c) + "fr"
	}
	return fmt.Sprintf("--pb-cols: %s; --pb-stack-at: %dpx;", strings.Join(parts, " "), stackAt)
}

func buildView(cfg Config) view {
	cols := resolveCols(cfg.Props)
	stackAt := resolveStackAt(cfg.Props)

	columns := make([]columnView, 0, len(cols))
	for i := range cols {
		html := renderColumn(cfg, i)
		if !cfg.Preview && strings.TrimSpace(string(html)) == "" {
			// template.twig `{% if _pb_col_html|trim is not empty %}`: production
			// skips columns whose rendered children are empty.
			continue
		}
		columns = append(columns, columnView{Children: html})
	}
	return view{Style: template.CSS(buildStyle(cols, stackAt)), Columns: columns}
}

// renderColumn renders the child blocks of column i into a buffer via the Block
// renderer. A nil Block (or a renderer error) contributes no children for that
// block, mirroring the role_detail card degradation.
func renderColumn(cfg Config, i int) template.HTML {
	if i >= len(cfg.Slots) {
		return ""
	}
	var buf bytes.Buffer
	for j, block := range cfg.Slots[i] {
		if cfg.Block == nil {
			continue
		}
		path := cfg.Path + "/" + strconv.Itoa(i) + "/" + strconv.Itoa(j)
		if err := cfg.Block(&buf, block, path, cfg.Preview); err != nil {
			continue
		}
	}
	return template.HTML(buf.String())
}
