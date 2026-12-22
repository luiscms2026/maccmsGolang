package novelgenrenav

import (
	"bytes"
	"strconv"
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

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "novel_genre_nav" {
		t.Fatalf("id = %q, want novel_genre_nav", m.ID)
	}
	if m.Kind != "list" {
		t.Fatalf("kind = %q, want list", m.Kind)
	}
	if !m.PaletteInject {
		t.Fatal("palette_inject = false, want true")
	}
	if len(m.Props) != 3 {
		t.Fatalf("props len = %d, want 3", len(m.Props))
	}
}

func TestDefaultsAndValidate(t *testing.T) {
	p := DefaultProps()
	if p.Num != 16 || p.MoreURL != "art/type" {
		t.Fatalf("defaults = %+v, want num 16 more_url art/type", p)
	}
	if err := (Props{Num: 16}).Validate(); err != nil {
		t.Fatalf("validate num 16: %v", err)
	}
	if err := (Props{Num: 2}).Validate(); err == nil {
		t.Fatal("validate num 2: want error")
	}
}

func TestRenderDefaultPair(t *testing.T) {
	out := render(t, Config{
		Props: DefaultProps(),
		Resolvers: &Resolvers{
			AllURL:      func() string { return "/art/show" },
			IndexURL:    func() string { return "/art/index" },
			ModuleLabel: func() ModuleLabel { return ModuleLabel{Name: "小说", Lang: "string_novel"} },
		},
	})

	if !strings.Contains(out, `data-component="novel_genre_nav"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, "全部") || !strings.Contains(out, "小说") {
		t.Fatalf("default tabs missing: %s", out)
	}
	if !strings.Contains(out, `is-on`) || !strings.Contains(out, `aria-current="page"`) {
		t.Fatalf("active tab missing: %s", out)
	}
	if !strings.Contains(out, `data-lang="string_novel"`) {
		t.Fatalf("module label lang missing: %s", out)
	}
}

func TestRenderTypesMode(t *testing.T) {
	out := render(t, Config{
		Props:   Props{Num: 16, MoreURL: "art/type", TabsFromTypes: true, Active: "novel"},
		Context: Context{CurTid: 2},
		Resolvers: &Resolvers{
			TopTypes: func(max int) []TypeItem {
				return []TypeItem{{TypeID: 2, TypeName: "长篇"}, {TypeID: 3, TypeName: "短篇"}}
			},
			TypeURL: func(t TypeItem) string { return "/art/type/" + strconv.Itoa(t.TypeID) },
		},
	})
	if !strings.Contains(out, "nv-tabs--types") {
		t.Fatalf("types mode missing: %s", out)
	}
	if !strings.Contains(out, "长篇") || !strings.Contains(out, "短篇") {
		t.Fatalf("type tabs missing: %s", out)
	}
	if !strings.Contains(out, "is-on") {
		t.Fatalf("active type tab missing: %s", out)
	}
}

func TestEscaping(t *testing.T) {
	out := render(t, Config{
		Props: Props{Num: 16, MoreURL: "art/type", TabsFromTypes: true, Active: "novel"},
		Resolvers: &Resolvers{
			TopTypes: func(max int) []TypeItem {
				return []TypeItem{{TypeID: 1, TypeName: `<script>alert(1)</script>`}, {TypeID: 2, TypeName: "x"}}
			},
			TypeURL: func(t TypeItem) string { return `javascript:alert(1)` },
		},
	})
	if strings.Contains(out, `<script>`) {
		t.Fatal("type name must be HTML-escaped")
	}
	if strings.Contains(out, `href="javascript:`) {
		t.Fatal("href must be URL-safe")
	}
}
