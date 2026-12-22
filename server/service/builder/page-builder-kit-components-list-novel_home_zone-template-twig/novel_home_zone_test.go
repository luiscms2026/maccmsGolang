package novelhomezone

import (
	"bytes"
	"io"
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
	if m.ID != "novel_home_zone" {
		t.Fatalf("id = %q, want novel_home_zone", m.ID)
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
	if p.TypeNum != 4 || p.RowNum != 10 || p.By != "time" {
		t.Fatalf("defaults = %+v", p)
	}
	if err := DefaultProps().Validate(); err != nil {
		t.Fatalf("validate defaults: %v", err)
	}
	if err := (Props{TypeNum: 4, RowNum: 10, By: "bogus"}).Validate(); err == nil {
		t.Fatal("validate bogus by: want error")
	}
}

func TestRenderCoverAndTextGroups(t *testing.T) {
	cfg := Config{
		Props: DefaultProps(),
		Groups: []Group{
			{TypeID: 1, Mode: ModeCover, Items: []Item{"a", "b"}},
			{TypeID: 2, Mode: ModeText, Items: []Item{"c"}},
		},
		Resolvers: &Resolvers{
			SecHead: func(w io.Writer, title, lang, moreURL string) error {
				_, err := w.Write([]byte("<header>" + title + "</header>"))
				return err
			},
			TypeCover:    func(typeID int) *TypeCover { return &TypeCover{Orient: "v", Ratio: "3-4"} },
			CoverClasses: func(card, ratio string) string { return "pb-cover pb-cover--poster-v" },
			Card: func(w io.Writer, it Item) error {
				_, err := w.Write([]byte("<card>" + it.(string) + "</card>"))
				return err
			},
			TextCols: func(w io.Writer, items []Item, colNum int) error {
				_, err := w.Write([]byte("<cols:" + strconv.Itoa(colNum) + ">"))
				return err
			},
		},
	}
	out := render(t, cfg)

	if !strings.Contains(out, `data-component="novel_home_zone"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, "<header>最新小说</header>") {
		t.Fatalf("sec head missing: %s", out)
	}
	if !strings.Contains(out, `data-layout="cover"`) || !strings.Contains(out, "<card>a</card><card>b</card>") {
		t.Fatalf("cover group missing: %s", out)
	}
	if !strings.Contains(out, `data-layout="text"`) || !strings.Contains(out, "<cols:4>") {
		t.Fatalf("text group missing: %s", out)
	}
}

func TestRenderEmpty(t *testing.T) {
	if out := render(t, Config{Props: DefaultProps()}); out != "" {
		t.Fatalf("empty groups must yield no output, got %q", out)
	}
}

func TestRenderTypeCoverOverride(t *testing.T) {
	var gotCard string
	render(t, Config{
		Props:  DefaultProps(),
		Groups: []Group{{TypeID: 9, Mode: ModeCover, Items: []Item{"x"}}},
		Resolvers: &Resolvers{
			TypeCover:    func(typeID int) *TypeCover { return &TypeCover{Orient: "h", Ratio: "16-9"} },
			CoverClasses: func(card, ratio string) string { gotCard = card; return "pb-cover" },
			Card:         func(w io.Writer, it Item) error { _, err := w.Write([]byte("x")); return err },
		},
	})
	if gotCard != "poster-h" {
		t.Fatalf("cover override card = %q, want poster-h", gotCard)
	}
}
