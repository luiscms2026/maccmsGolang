package plotlist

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
	if m.ID != "plot_list" {
		t.Fatalf("id = %q, want plot_list", m.ID)
	}
	if m.Kind != "list" {
		t.Fatalf("kind = %q, want list", m.Kind)
	}
	if len(m.Props) != 3 {
		t.Fatalf("props len = %d, want 3", len(m.Props))
	}
}

func TestDefaultsAndUsePaging(t *testing.T) {
	p := DefaultProps()
	if p.Num != 30 || p.Paging == nil || *p.Paging != true || p.PageURL != "plot/index" {
		t.Fatalf("defaults = %+v", p)
	}
	if !usePaging(DefaultProps()) {
		t.Fatal("usePaging default = false, want true")
	}
	if usePaging(Props{Paging: BoolPtr(false)}) {
		t.Fatal("usePaging explicit false = true, want false")
	}
}

func TestRenderCards(t *testing.T) {
	cfg := Config{
		Props: DefaultProps(),
		Items: []Item{
			{VodID: 1, VodName: "剧情1", VodPic: "/p/1.jpg", VodRemarks: "更新至10集"},
		},
		Resolvers: &Resolvers{
			DetailURL: func(it Item) string { return "/plot/" + strconv.Itoa(it.VodID) },
			LazyImg: func(w io.Writer, pic, name string) error {
				_, err := w.Write([]byte("<img src=\"" + pic + "\" alt=\"" + name + "\">"))
				return err
			},
			EpisodeRemarks: func(w io.Writer, remarks string) error {
				_, err := w.Write([]byte("<b>" + remarks + "</b>"))
				return err
			},
			Paging: func(w io.Writer) error {
				_, err := w.Write([]byte("<nav>P</nav>"))
				return err
			},
		},
	}
	out := render(t, cfg)

	if !strings.Contains(out, `data-component="plot_list"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, `href="/plot/1"`) || !strings.Contains(out, "剧情1") {
		t.Fatalf("card missing: %s", out)
	}
	if !strings.Contains(out, `<img src="/p/1.jpg"`) {
		t.Fatalf("lazy img missing: %s", out)
	}
	if !strings.Contains(out, "<b>更新至10集</b>") {
		t.Fatalf("badge missing: %s", out)
	}
	if !strings.Contains(out, "<nav>P</nav>") {
		t.Fatalf("paging missing: %s", out)
	}
}

func TestRenderEmpty(t *testing.T) {
	out := render(t, Config{
		Props: DefaultProps(),
		Resolvers: &Resolvers{
			Empty: func(w io.Writer) error { _, err := w.Write([]byte("<empty/>")); return err },
		},
	})
	if !strings.Contains(out, "<empty/>") {
		t.Fatalf("empty state missing: %s", out)
	}
	if strings.Contains(out, "pb-plot-list__grid") {
		t.Fatal("grid must be absent for empty list")
	}
}

func TestRenderNoPaging(t *testing.T) {
	out := render(t, Config{
		Props: Props{Num: 30, Paging: BoolPtr(false), PageURL: "plot/index"},
		Items: []Item{{VodID: 1, VodName: "x"}},
		Resolvers: &Resolvers{
			Paging: func(w io.Writer) error { _, err := w.Write([]byte("<nav>P</nav>")); return err },
		},
	})
	if strings.Contains(out, "<nav>P</nav>") {
		t.Fatal("paging=false must omit paging")
	}
}

func TestEscaping(t *testing.T) {
	out := render(t, Config{
		Props: DefaultProps(),
		Items: []Item{{VodID: 1, VodName: `<script>alert(1)</script>`}},
		Resolvers: &Resolvers{
			DetailURL: func(it Item) string { return `javascript:alert(1)` },
		},
	})
	if strings.Contains(out, `<script>`) {
		t.Fatal("name must be HTML-escaped")
	}
	if strings.Contains(out, `href="javascript:`) {
		t.Fatal("href must be URL-safe")
	}
}
