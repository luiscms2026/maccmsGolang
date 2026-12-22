package contentfeed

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

// childRenderer returns a child renderer that echoes the kind and the resolved
// props type (via the child's own view of props) as a marker.
func childRenderer(t *testing.T) ChildRenderer {
	return func(w io.Writer, kind ChildKind, props Props) error {
		t.Helper()
		_, err := io.WriteString(w, string(kind))
		return err
	}
}

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "content_feed" || m.Category != "list" || m.Kind != "content" {
		t.Fatalf("identity = %+v", m)
	}
	if len(m.Props) != 13 {
		t.Fatalf("schema prop count = %d, want 13", len(m.Props))
	}
}

func TestDefaults(t *testing.T) {
	p := DefaultProps()
	if p.Bind != "vod" || p.Render != "grid" || p.Num != 12 || p.By != "time" || p.Order != "desc" {
		t.Fatalf("defaults = %+v", p)
	}
}

func TestResolveTypeID(t *testing.T) {
	cases := []struct {
		raw  any
		cur  int
		want int
	}{
		{"current", 7, 7},
		{0, 7, 7},   // 0 with positive cur -> cur
		{"0", 7, 7}, // "0" with positive cur -> cur
		{0, 0, 0},   // 0 with cur 0 -> 0
		{5, 7, 5},   // explicit non-zero -> verbatim
		{float64(3), 7, 3},
		{"3", 7, 3},
	}
	for _, c := range cases {
		if got := resolveTypeID(c.raw, c.cur); got != c.want {
			t.Fatalf("resolveTypeID(%v, %d) = %d, want %d", c.raw, c.cur, got, c.want)
		}
	}
}

func TestUseRefresh(t *testing.T) {
	if useRefresh(Props{Bind: "vod", Refresh: true}) != true {
		t.Fatal("refresh on should be true")
	}
	if useRefresh(Props{Bind: "vod", Refresh: true, Paging: true}) != false {
		t.Fatal("paging should disable refresh")
	}
	if useRefresh(Props{Bind: "vod", Refresh: true, Relation: true}) != false {
		t.Fatal("relation should disable refresh")
	}
	if useRefresh(Props{Bind: "gbook", Refresh: true}) != false {
		t.Fatal("gbook should disable refresh")
	}
}

func TestRenderDelegatesWithoutRefresh(t *testing.T) {
	cfg := Config{
		Props:     DefaultProps(),
		Resolvers: &Resolvers{Child: childRenderer(t)},
	}
	out := render(t, cfg)
	// no refresh -> just the child body (vod_list).
	if out != "vod_list" {
		t.Fatalf("no-refresh render = %q, want vod_list", out)
	}
}

func TestRenderRefreshWrapper(t *testing.T) {
	cfg := Config{
		Props:     Props{Bind: "manga", Num: 6, By: "hits", Refresh: true, Type: "current"},
		Context:   Context{CurTypeID: 9},
		Resolvers: &Resolvers{Child: childRenderer(t), TypeCover: func(id int) *Cover { return &Cover{W: 3, H: 4, Orient: "v"} }},
	}
	out := render(t, cfg)
	for _, want := range []string{
		`class="pb-content-feed"`,
		`data-pb-cf-root`,
		`data-bind="manga"`,
		`data-num="6"`,
		`data-by="hits"`,
		`data-type="9"`, // "current" -> CurTypeID 9
		`data-type-cover="3/4:v"`,
		`data-pb-cf-refresh`,
		`data-lang="content_guess_refresh"`,
		"manga_list", // the delegated child body
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("refresh render missing %q\nfull: %s", want, out)
		}
	}
}

func TestRenderRefreshWithoutCover(t *testing.T) {
	cfg := Config{
		Props:     Props{Bind: "vod", Refresh: true},
		Resolvers: &Resolvers{Child: childRenderer(t)},
	}
	out := render(t, cfg)
	if strings.Contains(out, "data-type-cover=") {
		t.Fatalf("no cover resolver must omit data-type-cover: %s", out)
	}
}

func TestRenderNilResolver(t *testing.T) {
	// nil resolver -> empty body, no refresh wrapper (refresh off).
	out := render(t, Config{Props: DefaultProps()})
	if out != "" {
		t.Fatalf("nil resolver render = %q, want empty", out)
	}
	// refresh on + nil resolver -> wrapper with empty body.
	out = render(t, Config{Props: Props{Bind: "vod", Refresh: true}})
	if !strings.Contains(out, `class="pb-content-feed"`) {
		t.Fatalf("refresh wrapper missing with nil resolver: %s", out)
	}
}

func TestChildForBind(t *testing.T) {
	cases := map[string]ChildKind{
		"vod": KindVod, "manga": KindManga, "art": KindArt, "topic": KindTopic,
		"live": KindLive, "website": KindWebsite, "actor": KindActor,
		"role": KindRole, "gbook": KindGbook,
	}
	for bind, want := range cases {
		if got := ChildForBind(bind); got != want {
			t.Fatalf("ChildForBind(%q) = %q, want %q", bind, got, want)
		}
	}
}
