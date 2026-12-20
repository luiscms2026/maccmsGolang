package columns

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func render(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return buf.String()
}

// fixedBlock returns a BlockRenderer that writes html verbatim for every child.
func fixedBlock(html string) BlockRenderer {
	return func(w io.Writer, _ Block, _ string, _ bool) error {
		_, err := io.WriteString(w, html)
		return err
	}
}

// ---- schema fidelity -------------------------------------------------------

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "columns" {
		t.Fatalf("ID = %q, want columns", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_columns" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "layout" || m.Kind != "columns" {
		t.Fatalf("Category/Kind = %q/%q, want layout/columns", m.Category, m.Kind)
	}
	if m.StyleMode != "component" {
		t.Fatalf("StyleMode = %q, want component", m.StyleMode)
	}
	if m.Palette {
		t.Fatalf("Palette = true, want false")
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("Assets = %v", m.Assets)
	}
	if len(m.PeerStyles) != 0 {
		t.Fatalf("PeerStyles = %v, want empty", m.PeerStyles)
	}
	if len(m.Slots) != 2 || len(m.Slots["0"]) != 0 || len(m.Slots["1"]) != 0 {
		t.Fatalf("Slots = %v, want {0:[],1:[]}", m.Slots)
	}
	if got := m.Context.PageTypes; len(got) != 4 || got[0] != "home" || got[1] != "list" || got[2] != "detail" || got[3] != "sidebar" {
		t.Fatalf("PageTypes = %v, want [home list detail sidebar]", got)
	}
	if len(m.Context.Requires) != 0 {
		t.Fatalf("Requires = %v, want empty", m.Context.Requires)
	}
	wantEditor := []string{"col_left", "col_right", "stack_at"}
	if strings.Join(m.Data.EditorProps, ",") != strings.Join(wantEditor, ",") {
		t.Fatalf("EditorProps = %v, want %v", m.Data.EditorProps, wantEditor)
	}
	wantRuntime := []string{"cols", "stack_at"}
	if strings.Join(m.Data.RuntimeProps, ",") != strings.Join(wantRuntime, ",") {
		t.Fatalf("RuntimeProps = %v, want %v", m.Data.RuntimeProps, wantRuntime)
	}
}

func TestSchemaPropsMirrorComponentJSON(t *testing.T) {
	s := Schema()
	if len(s) != 3 {
		t.Fatalf("schema prop count = %d, want 3", len(s))
	}

	left := s["col_left"]
	if left.Type != "number" || left.Trait != "col_left" {
		t.Fatalf("col_left schema = %+v", left)
	}
	if left.Default != 8 {
		t.Fatalf("col_left default = %v, want 8", left.Default)
	}
	if left.Min == nil || *left.Min != 1 || left.Max == nil || *left.Max != 12 {
		t.Fatalf("col_left min/max = %v/%v, want 1/12", left.Min, left.Max)
	}

	right := s["col_right"]
	if right.Type != "number" || right.Trait != "col_right" {
		t.Fatalf("col_right schema = %+v", right)
	}
	if right.Default != 4 {
		t.Fatalf("col_right default = %v, want 4", right.Default)
	}
	if right.Min == nil || *right.Min != 1 || right.Max == nil || *right.Max != 12 {
		t.Fatalf("col_right min/max = %v/%v, want 1/12", right.Min, right.Max)
	}

	stack := s["stack_at"]
	if stack.Type != "number" || stack.Trait != "stack_at" {
		t.Fatalf("stack_at schema = %+v", stack)
	}
	if stack.Default != 720 {
		t.Fatalf("stack_at default = %v, want 720", stack.Default)
	}
	if stack.Min == nil || *stack.Min != 320 || stack.Max == nil || *stack.Max != 1600 {
		t.Fatalf("stack_at min/max = %v/%v, want 320/1600", stack.Min, stack.Max)
	}

	// cols is runtime-injected and must not leak into the designer schema.
	if _, ok := s["cols"]; ok {
		t.Fatalf("schema must not declare cols (runtime prop)")
	}
}

// ---- default render --------------------------------------------------------

func TestRenderDefaultStructure(t *testing.T) {
	out := render(t, DefaultConfig())
	if !strings.Contains(out, `<div class="bili-columns" style="--pb-cols: 8fr 4fr; --pb-stack-at: 720px;">`) {
		t.Fatalf("default render missing wrapper/style: %q", out)
	}
	// production + no children => no column wrappers
	if strings.Contains(out, `class="bili-columns__col"`) {
		t.Fatalf("default render must not emit columns when there are no children")
	}
}

func TestRenderDefaultPropsFromZeroValue(t *testing.T) {
	// A zero-value Props (col_left/col_right/stack_at all 0) must fall back to
	// the component.json defaults via the `|default` chain.
	out := render(t, Config{Props: Props{}})
	if !strings.Contains(out, `--pb-cols: 8fr 4fr; --pb-stack-at: 720px;`) {
		t.Fatalf("zero-value props must default to 8fr 4fr / 720px: %q", out)
	}
}

// ---- column layout ---------------------------------------------------------

func TestRenderColsOverride(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Cols = []int{6, 3, 3}
	cfg.Preview = true
	out := render(t, cfg)
	if !strings.Contains(out, `--pb-cols: 6fr 3fr 3fr; --pb-stack-at: 720px;`) {
		t.Fatalf("cols override must set --pb-cols 6fr 3fr 3fr: %q", out)
	}
	// three columns in preview mode
	if got := strings.Count(out, `<div class="bili-columns__col"`); got != 3 {
		t.Fatalf("preview column count = %d, want 3", got)
	}
}

func TestRenderColLeftRightOverride(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.ColLeft = 9
	cfg.Props.ColRight = 3
	cfg.Preview = true
	out := render(t, cfg)
	if !strings.Contains(out, `--pb-cols: 9fr 3fr;`) {
		t.Fatalf("col_left/col_right override must set --pb-cols 9fr 3fr: %q", out)
	}
}

func TestRenderStackAt(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.StackAt = 500
	out := render(t, cfg)
	if !strings.Contains(out, `--pb-stack-at: 500px;`) {
		t.Fatalf("stack_at=500 must set --pb-stack-at 500px: %q", out)
	}
}

func TestRenderStackAtZeroFallsBack(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.StackAt = 0
	out := render(t, cfg)
	if !strings.Contains(out, `--pb-stack-at: 720px;`) {
		t.Fatalf("stack_at=0 must fall back to 720px: %q", out)
	}
}

// ---- preview vs production ------------------------------------------------

func TestRenderPreviewEmitsEmptyColumns(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Preview = true
	cfg.Slots = [][]Block{
		{"left"},
		nil, // empty right column
	}
	cfg.Block = fixedBlock(`<p>x</p>`)
	out := render(t, cfg)
	if got := strings.Count(out, `<div class="bili-columns__col"`); got != 2 {
		t.Fatalf("preview must emit both columns (incl. empty), got %d: %q", got, out)
	}
}

func TestRenderProductionSkipsEmptyColumns(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Preview = false
	cfg.Slots = [][]Block{
		{"left"},
		nil, // empty right column
	}
	cfg.Block = fixedBlock(`<p>x</p>`)
	out := render(t, cfg)
	if got := strings.Count(out, `<div class="bili-columns__col"`); got != 1 {
		t.Fatalf("production must skip the empty column, got %d: %q", got, out)
	}
	if !strings.Contains(out, `<p>x</p>`) {
		t.Fatalf("non-empty column children must render")
	}
}

func TestRenderProductionSkipsWhitespaceOnlyColumn(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Preview = false
	cfg.Slots = [][]Block{
		{"left"},
		{"right"},
	}
	// the second column's children render to whitespace only -> trimmed empty
	cfg.Block = func(w io.Writer, block Block, _ string, _ bool) error {
		if block == "right" {
			_, _ = io.WriteString(w, "   \n\t  ")
			return nil
		}
		_, _ = io.WriteString(w, "<p>x</p>")
		return nil
	}
	out := render(t, cfg)
	if got := strings.Count(out, `<div class="bili-columns__col"`); got != 1 {
		t.Fatalf("whitespace-only column must be skipped, got %d: %q", got, out)
	}
}

// ---- child block rendering -------------------------------------------------

func TestRenderPassesPathAndPreview(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Preview = true
	cfg.Path = "root"
	cfg.Slots = [][]Block{
		{"a", "b"},
	}
	var gotPaths []string
	var gotPreviews []bool
	cfg.Block = func(w io.Writer, _ Block, path string, preview bool) error {
		gotPaths = append(gotPaths, path)
		gotPreviews = append(gotPreviews, preview)
		_, _ = io.WriteString(w, "<b>c</b>")
		return nil
	}
	render(t, cfg)
	if len(gotPaths) != 2 || gotPaths[0] != "root/0/0" || gotPaths[1] != "root/0/1" {
		t.Fatalf("child paths = %v, want [root/0/0 root/0/1]", gotPaths)
	}
	for i, p := range gotPreviews {
		if !p {
			t.Fatalf("child %d preview = false, want true", i)
		}
	}
}

func TestRenderNilBlockRendersEmptyColumns(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Preview = true
	cfg.Slots = [][]Block{{"MARKER_CHILD"}}
	cfg.Block = nil
	out := render(t, cfg)
	if got := strings.Count(out, `<div class="bili-columns__col"`); got != 2 {
		t.Fatalf("preview with nil block must emit 2 empty columns, got %d", got)
	}
	if strings.Contains(out, "MARKER_CHILD") {
		t.Fatalf("nil block must render no children")
	}
}

func TestRenderBlockErrorSkipsChild(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Preview = false
	cfg.Slots = [][]Block{{"ok", "boom"}}
	cfg.Block = func(w io.Writer, block Block, _ string, _ bool) error {
		if block == "boom" {
			return errors.New("boom")
		}
		_, _ = io.WriteString(w, "<p>ok</p>")
		return nil
	}
	out := render(t, cfg)
	if !strings.Contains(out, "<p>ok</p>") {
		t.Fatalf("non-error child must render")
	}
	if strings.Contains(out, "boom") {
		t.Fatalf("error child must be skipped")
	}
}

func TestRenderInjectsChildrenVerbatim(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Preview = false
	cfg.Slots = [][]Block{{"a"}}
	cfg.Block = fixedBlock(`<a href="/type/1">电影</a>`)
	out := render(t, cfg)
	// Already-escaped child HTML is injected verbatim (not double-escaped).
	if !strings.Contains(out, `<a href="/type/1">电影</a>`) {
		t.Fatalf("children must be injected verbatim: %q", out)
	}
	if strings.Contains(out, `&lt;a href=`) {
		t.Fatalf("children must not be double-escaped: %q", out)
	}
}

func TestRenderColumnOrderPreserved(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Preview = false
	cfg.Slots = [][]Block{{"L"}, {"R"}}
	cfg.Block = func(w io.Writer, block Block, _ string, _ bool) error {
		_, _ = io.WriteString(w, block.(string))
		return nil
	}
	out := render(t, cfg)
	il := strings.Index(out, "L")
	ir := strings.Index(out, "R")
	if il < 0 || ir < 0 || il > ir {
		t.Fatalf("column order must be L then R, got L@%d R@%d", il, ir)
	}
}

// ---- validation ------------------------------------------------------------

func TestValidateRanges(t *testing.T) {
	cases := []struct {
		name string
		p    Props
		ok   bool
	}{
		{"defaults", DefaultProps(), true},
		{"zero unset", Props{}, true},
		{"col_left min", Props{ColLeft: 1}, true},
		{"col_left max", Props{ColLeft: 12}, true},
		{"col_left below", Props{ColLeft: 0}, true}, // 0 = unset
		{"col_left negative", Props{ColLeft: -1}, false},
		{"col_left above", Props{ColLeft: 13}, false},
		{"col_right below min", Props{ColRight: -2}, false},
		{"col_right above", Props{ColRight: 13}, false},
		{"stack_at min", Props{StackAt: 320}, true},
		{"stack_at max", Props{StackAt: 1600}, true},
		{"stack_at below", Props{StackAt: 319}, false},
		{"stack_at above", Props{StackAt: 1601}, false},
		{"cols positive", Props{Cols: []int{6, 3, 3}}, true},
		{"cols zero", Props{Cols: []int{8, 0}}, false},
		{"cols negative", Props{Cols: []int{8, -4}}, false},
	}
	for _, c := range cases {
		err := c.p.Validate()
		if c.ok && err != nil {
			t.Fatalf("%s: unexpected error %v", c.name, err)
		}
		if !c.ok && err == nil {
			t.Fatalf("%s: expected error, got nil", c.name)
		}
	}
}

// ---- hygiene ---------------------------------------------------------------

func TestRenderDeterministic(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Preview = true
	cfg.Slots = [][]Block{{"a"}, {"b"}}
	cfg.Block = fixedBlock(`<p>x</p>`)
	first := render(t, cfg)
	for i := 0; i < 3; i++ {
		if got := render(t, cfg); got != first {
			t.Fatalf("render not deterministic on call %d", i+2)
		}
	}
}

func TestRenderHasNoTemplateArtifacts(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Preview = true
	cfg.Slots = [][]Block{{"a"}}
	cfg.Block = fixedBlock(`<p>x</p>`)
	out := render(t, cfg)
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?", "<?php", "pb_path", "mac_"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("render must not contain %q: %q", forbidden, out)
		}
	}
}
