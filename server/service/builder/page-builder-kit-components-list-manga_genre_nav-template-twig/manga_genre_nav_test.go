package mangagenrenav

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
	if m.ID != "manga_genre_nav" {
		t.Fatalf("id = %q, want manga_genre_nav", m.ID)
	}
	if m.Kind != "list" {
		t.Fatalf("kind = %q, want list", m.Kind)
	}
	if !m.PaletteInject {
		t.Fatal("palette_inject = false, want true")
	}
	if len(m.Props) != 2 {
		t.Fatalf("props len = %d, want 2", len(m.Props))
	}
}

func TestDefaultsAndValidate(t *testing.T) {
	p := DefaultProps()
	if p.Num != 16 || p.MoreURL != "manga/show" {
		t.Fatalf("defaults = %+v, want num 16 more_url manga/show", p)
	}
	if err := (Props{Num: 16}).Validate(); err != nil {
		t.Fatalf("validate num 16: %v", err)
	}
	if err := (Props{Num: 2}).Validate(); err == nil {
		t.Fatal("validate num 2: want error")
	}
}

func TestRenderPills(t *testing.T) {
	items := []TypeItem{{TypeID: 1, TypeName: "热血"}, {TypeID: 2, TypeName: "恋爱"}}
	out := render(t, Config{
		Props: DefaultProps(),
		Items: items,
		Resolvers: &Resolvers{
			TypeURL: func(t TypeItem) string { return "/manga/type/" + strconv.Itoa(t.TypeID) },
			AllURL:  func() string { return "/manga/show" },
		},
	})

	if !strings.Contains(out, `data-component="manga_genre_nav"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, "热血") || !strings.Contains(out, "恋爱") {
		t.Fatalf("pills missing: %s", out)
	}
	if !strings.Contains(out, `href="/manga/type/1"`) {
		t.Fatalf("pill href missing: %s", out)
	}
	if !strings.Contains(out, `mc-genre__pill--more`) || !strings.Contains(out, "全部") {
		t.Fatalf("more pill missing: %s", out)
	}
	if !strings.Contains(out, `href="/manga/show"`) {
		t.Fatalf("more href missing: %s", out)
	}
}

func TestRenderEmpty(t *testing.T) {
	if out := render(t, Config{Props: DefaultProps()}); out != "" {
		t.Fatalf("empty genres must yield no output, got %q", out)
	}
}

func TestEscaping(t *testing.T) {
	out := render(t, Config{
		Props: DefaultProps(),
		Items: []TypeItem{{TypeID: 1, TypeName: `<script>alert(1)</script>`}},
		Resolvers: &Resolvers{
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
