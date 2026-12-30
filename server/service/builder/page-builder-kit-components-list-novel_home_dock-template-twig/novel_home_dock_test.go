package novelhomedock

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

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "novel_home_dock" {
		t.Fatalf("id = %q, want novel_home_dock", m.ID)
	}
	if m.Kind != "content" {
		t.Fatalf("kind = %q, want content", m.Kind)
	}
	if len(m.Props) != 0 {
		t.Fatalf("props len = %d, want 0", len(m.Props))
	}
}

func TestRender(t *testing.T) {
	out := render(t, Config{
		Props:     DefaultProps(),
		Resolvers: &Resolvers{CatURL: func() string { return "/art/show" }},
	})

	if !strings.Contains(out, `data-component="novel_home_dock"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, `href="#nv-rank"`) || !strings.Contains(out, "排行榜") {
		t.Fatalf("rank card missing: %s", out)
	}
	if !strings.Contains(out, `href="/art/show"`) || !strings.Contains(out, "分类") {
		t.Fatalf("cat card missing: %s", out)
	}
	if !strings.Contains(out, "nv_dock_rank_title") || !strings.Contains(out, "nv_dock_cat_title") {
		t.Fatalf("i18n keys missing: %s", out)
	}
}

func TestRenderNoResolver(t *testing.T) {
	out := render(t, Config{Props: DefaultProps()})
	if !strings.Contains(out, `data-component="novel_home_dock"`) {
		t.Fatalf("dock must render even without resolver: %s", out)
	}
	if !strings.Contains(out, `nv-dock__card--cat`) {
		t.Fatal("cat card missing")
	}
}
