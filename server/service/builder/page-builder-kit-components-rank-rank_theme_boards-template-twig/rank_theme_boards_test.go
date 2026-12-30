package rankthemeboards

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

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "rank_theme_boards" {
		t.Fatalf("id = %q, want rank_theme_boards", m.ID)
	}
	if m.Kind != "rank" {
		t.Fatalf("kind = %q, want rank", m.Kind)
	}
	if len(m.Props) != 0 {
		t.Fatalf("props len = %d, want 0", len(m.Props))
	}
	if len(m.Context.Requires) != 1 || m.Context.Requires[0] != "maccms" {
		t.Fatalf("requires = %v, want [maccms]", m.Context.Requires)
	}
}

func TestRenderBoards(t *testing.T) {
	var gotBoards []Board
	cfg := Config{
		Props: DefaultProps(),
		Resolvers: &Resolvers{
			Boards: func() []Board {
				return []Board{{Title: "电影榜", TypeID: 0, Num: 5, Mid: 1}, {Title: "漫画榜", TypeID: 0, Num: 5, Mid: 12}}
			},
			Board: func(w io.Writer, b Board) error {
				gotBoards = append(gotBoards, b)
				_, err := w.Write([]byte("<board:" + b.Title + ">"))
				return err
			},
		},
	}
	out := render(t, cfg)

	if !strings.Contains(out, `data-component="rank_theme_boards"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, "<board:电影榜>") || !strings.Contains(out, "<board:漫画榜>") {
		t.Fatalf("boards missing: %s", out)
	}
	if len(gotBoards) != 2 || gotBoards[0].Title != "电影榜" || gotBoards[1].Mid != 12 {
		t.Fatalf("boards = %+v", gotBoards)
	}
}

func TestRenderNoResolver(t *testing.T) {
	out := render(t, Config{Props: DefaultProps()})
	if !strings.Contains(out, `data-component="rank_theme_boards"`) {
		t.Fatalf("shell missing without resolver: %s", out)
	}
}
