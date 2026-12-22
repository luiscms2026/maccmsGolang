package filterpanel

import (
	"bytes"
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

func fieldResolver(fields map[string][]Option) func(string) []Option {
	return func(field string) []Option { return fields[field] }
}

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "filter_panel" {
		t.Fatalf("id = %q, want filter_panel", m.ID)
	}
	if m.Kind != "filter" {
		t.Fatalf("kind = %q, want filter", m.Kind)
	}
	if len(m.Props) != 2 {
		t.Fatalf("props len = %d, want 2", len(m.Props))
	}
}

func TestDefaultsAndValidate(t *testing.T) {
	p := DefaultProps()
	if p.Preset != "vod_show" {
		t.Fatalf("default preset = %q, want vod_show", p.Preset)
	}
	if got := (Props{}).Normalize(); got.Preset != "vod_show" {
		t.Fatalf("normalize empty preset = %q, want vod_show", got.Preset)
	}
	if err := (Props{Preset: "vod_search"}).Validate(); err != nil {
		t.Fatalf("validate vod_search: %v", err)
	}
	if err := (Props{Preset: "bogus"}).Validate(); err == nil {
		t.Fatal("validate bogus preset: want error")
	}
}

func TestDefaultRowsMapping(t *testing.T) {
	cases := []struct {
		preset    string
		showLet   bool
		wantTypes []RowType
		wantLen   int
	}{
		{"vod_show", false, []RowType{RowSubtype, RowField, RowField, RowField, RowField}, 5},
		{"vod_show", true, nil, 6}, // + letter
		{"art_show", false, []RowType{RowSubtype}, 1},
		{"art_show", true, nil, 2},
		{"manga_show", false, []RowType{RowSubtype, RowField}, 2},
		{"vod_type", false, []RowType{RowSubtype}, 1},
		{"map_index", false, []RowType{RowSort, RowTopTypes, RowField, RowField, RowField}, 5},
		{"vod_search", false, []RowType{RowSort}, 1},
		{"unknown", false, nil, 0},
	}
	for _, c := range cases {
		rows := DefaultRows(c.preset, c.showLet)
		if len(rows) != c.wantLen {
			t.Fatalf("%s showLetter=%v: len = %d, want %d", c.preset, c.showLet, len(rows), c.wantLen)
		}
		if c.wantTypes != nil {
			for i, wt := range c.wantTypes {
				if rows[i].Type != wt {
					t.Fatalf("%s row %d type = %q, want %q", c.preset, i, rows[i].Type, wt)
				}
			}
		}
	}
}

func TestRenderVodShow(t *testing.T) {
	fields := map[string][]Option{
		"class": {{Value: "喜剧"}, {Value: "动作"}},
		"area":  {{Value: "大陆"}},
		"lang":  {{Value: "国语"}},
		"year":  {{Value: "2024"}},
	}
	r := &Resolvers{
		Param:        map[string]string{"class": "喜剧"},
		FieldItems:   fieldResolver(fields),
		SubtypeItems: func() []TypeItem { return []TypeItem{{TypeID: 2, TypeName: "电影"}} },
		RowURL:       func(row Row, field, val string) string { return "/vod/" + field + "/" + val },
		LangKnown:    func(text, key string) bool { return true },
	}
	out := render(t, Config{Props: DefaultProps(), Resolvers: r})

	if !strings.Contains(out, "data-filter-collapse") {
		t.Fatalf("missing chip row: %s", out)
	}
	if !strings.Contains(out, "喜剧") || !strings.Contains(out, "大陆") || !strings.Contains(out, "国语") || !strings.Contains(out, "2024") {
		t.Fatalf("missing field options: %s", out)
	}
	// active class chip.
	if !strings.Contains(out, `class="bili-filter__chip on"`) {
		t.Fatalf("missing active chip: %s", out)
	}
	// label data-lang.
	if !strings.Contains(out, `data-lang="string_show_leixing"`) {
		t.Fatalf("missing label data-lang: %s", out)
	}
}

func TestRenderEmptyNoSeam(t *testing.T) {
	if out := render(t, Config{Props: DefaultProps()}); out != "" {
		t.Fatalf("nil resolvers must yield no output, got %q", out)
	}
}

func TestRenderCustomAndAdvanced(t *testing.T) {
	r := &Resolvers{
		Param: map[string]string{"version": "hd"},
	}
	cfg := Config{
		Props: Props{
			Preset:         "vod_show",
			Rows:           []Row{{Type: RowCustom, Label: "版本", Options: []Option{{Label: "HD", Href: "/hd", Active: true, LabelLang: "x"}}}},
			MoreToggle:     true,
			AdvancedRows:   []Row{{Type: RowCustom, Label: "高级", Options: []Option{{Label: "4K", Href: "/4k"}}}},
			AdvancedFields: []string{"version"},
			ResetURL:       "/reset",
			WrapperClass:   "extra",
		},
		Resolvers: r,
	}
	out := render(t, cfg)

	if !strings.Contains(out, "filters extra") {
		t.Fatalf("wrapper class missing: %s", out)
	}
	if !strings.Contains(out, "data-filter-panel") {
		t.Fatalf("data-filter-panel missing: %s", out)
	}
	if !strings.Contains(out, `data-lang="filter_more"`) {
		t.Fatalf("advanced toggle missing: %s", out)
	}
	if !strings.Contains(out, "bili-filter-panel__badge") || !strings.Contains(out, ">1<") {
		t.Fatalf("advanced badge missing: %s", out)
	}
	if !strings.Contains(out, `data-lang="filter_reset"`) || !strings.Contains(out, "/reset") {
		t.Fatalf("reset link missing: %s", out)
	}
	if !strings.Contains(out, "HD") || !strings.Contains(out, "4K") {
		t.Fatalf("custom chips missing: %s", out)
	}
}

func TestEscaping(t *testing.T) {
	r := &Resolvers{
		FieldItems: func(string) []Option { return []Option{{Value: `<script>alert(1)</script>`}} },
		RowURL:     func(Row, string, string) string { return `javascript:alert(1)` },
	}
	out := render(t, Config{Props: DefaultProps(), Resolvers: r})
	if strings.Contains(out, `<script>`) {
		t.Fatal("option value must be HTML-escaped")
	}
	if strings.Contains(out, `href="javascript:`) {
		t.Fatal("href must be URL-safe")
	}
}
