package novelcatalog

import (
	"bytes"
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

func cardResolver(t *testing.T) func(io.Writer, Item) error {
	return func(w io.Writer, it Item) error {
		_, err := w.Write([]byte("<card>"))
		return err
	}
}

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "novel_catalog" {
		t.Fatalf("id = %q, want novel_catalog", m.ID)
	}
	if len(m.Props) != 4 {
		t.Fatalf("props len = %d, want 4", len(m.Props))
	}
}

func TestDefaultsAndValidate(t *testing.T) {
	p := DefaultProps()
	if p.Num != 20 || p.DefaultBy != "time" {
		t.Fatalf("defaults = %+v, want num 20 default_by time", p)
	}
	if err := DefaultProps().Validate(); err != nil {
		t.Fatalf("validate defaults: %v", err)
	}
	if err := (Props{Num: 20, DefaultBy: "bogus"}).Validate(); err == nil {
		t.Fatal("validate bogus default_by: want error")
	}
	// num below 6 normalizes to 20.
	if got := (Props{Num: 3, DefaultBy: "time"}).Normalize(); got.Num != 20 {
		t.Fatalf("normalize num 3 = %d, want 20", got.Num)
	}
}

func TestNvURL(t *testing.T) {
	if got := nvURL("art/index", 0, 0, ""); got != "art/index" {
		t.Fatalf("nvURL empty = %q, want art/index", got)
	}
	if got := nvURL("art/index", 5, 0, "time"); got != "art/index?tid=5&by=time" {
		t.Fatalf("nvURL = %q", got)
	}
	if got := nvURL("art/index", 5, 7, ""); got != "art/index?tid=5&sub=7" {
		t.Fatalf("nvURL sub = %q", got)
	}
	if got := nvURL("art/index?a=1", 5, 0, ""); got != "art/index?a=1&tid=5" {
		t.Fatalf("nvURL query base = %q", got)
	}
}

func TestRender(t *testing.T) {
	cfg := Config{
		Props: DefaultProps(),
		Context: Context{
			Filter:    Filter{Tid: 2, Sub: 0, By: "time"},
			BaseURL:   "art/index",
			SearchURL: "art/search",
		},
		Items: []Item{1, 2},
		Total: 9,
		Resolvers: &Resolvers{
			TopTypes: func() []TypeItem { return []TypeItem{{TypeID: 2, TypeName: "玄幻"}, {TypeID: 3, TypeName: "都市"}} },
			SubTypes: func(tid int) []TypeItem { return []TypeItem{{TypeID: 21, TypeName: "东方玄幻"}} },
			Card:     cardResolver(t),
			Footer: func(w io.Writer, hasItems, usePaging bool, emptyPreset, emptyTitle, emptyTitleLang string) error {
				_, err := w.Write([]byte("<footer>"))
				return err
			},
		},
	}
	out := render(t, cfg)

	if !strings.Contains(out, `data-component="novel_catalog"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, "玄幻") || !strings.Contains(out, "都市") {
		t.Fatalf("tabs missing: %s", out)
	}
	if !strings.Contains(out, `is-on`) || !strings.Contains(out, `aria-selected="true"`) {
		t.Fatalf("active tab missing: %s", out)
	}
	if !strings.Contains(out, "东方玄幻") {
		t.Fatalf("sub pill missing: %s", out)
	}
	if !strings.Contains(out, "推荐") || !strings.Contains(out, "最新") || !strings.Contains(out, "评分") {
		t.Fatalf("sort row missing: %s", out)
	}
	if !strings.Contains(out, "共 9 本") {
		t.Fatalf("count missing: %s", out)
	}
	if !strings.Contains(out, "<card><card>") {
		t.Fatalf("cards missing: %s", out)
	}
	if !strings.Contains(out, "<footer>") {
		t.Fatalf("footer missing: %s", out)
	}
}

func TestRenderNoSearchNoCount(t *testing.T) {
	out := render(t, Config{
		Props:   Props{Num: 20, DefaultBy: "time", ShowSearch: BoolPtr(false), ShowCount: BoolPtr(false)},
		Context: Context{BaseURL: "art/index", SearchURL: "art/search"},
	})
	if strings.Contains(out, "nv-cat__search") {
		t.Fatal("show_search=false must hide search")
	}
	if strings.Contains(out, "共") {
		t.Fatal("show_count=false must hide count")
	}
}

func TestEscaping(t *testing.T) {
	out := render(t, Config{
		Props:   DefaultProps(),
		Context: Context{BaseURL: "art/index", SearchURL: "art/search"},
		Resolvers: &Resolvers{
			TopTypes: func() []TypeItem { return []TypeItem{{TypeID: 1, TypeName: `<script>alert(1)</script>`}} },
		},
	})
	if strings.Contains(out, `<script>`) {
		t.Fatal("type name must be HTML-escaped")
	}
}
