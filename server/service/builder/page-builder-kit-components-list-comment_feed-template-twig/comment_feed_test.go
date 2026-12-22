package commentfeed

import (
	"bytes"
	"html/template"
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
	if m.ID != "comment_feed" || m.Kind != "list" {
		t.Fatalf("identity = %+v", m)
	}
	if len(m.Props) != 3 {
		t.Fatalf("schema prop count = %d, want 3", len(m.Props))
	}
}

func TestResolveNum(t *testing.T) {
	if resolveNum(Props{Num: 5}, Context{Pagesize: 10}) != 5 {
		t.Fatal("props.num must win")
	}
	if resolveNum(Props{Num: 0}, Context{Pagesize: 10}) != 10 {
		t.Fatal("pagesize must win when num unset")
	}
	if resolveNum(Props{Num: 0}, Context{Pagesize: 0}) != DefaultNum {
		t.Fatal("default 20 must win when both unset")
	}
}

func TestRenderItems(t *testing.T) {
	cfg := Config{
		Props: DefaultProps(),
		Items: []Comment{
			{Name: "用户甲", Time: 1700000000, Content: "评论内容", Sub: []Reply{{Name: "回复者", Content: "回复内容"}}},
			{Name: "", Time: 0, Content: ""},
		},
		Resolvers: &Resolvers{
			Portrait: func(id int, name string) string { return "/avatar/" + name },
			EmReplace: func(c string) template.HTML {
				return template.HTML("<span>" + template.HTMLEscapeString(c) + "</span>")
			},
		},
	}
	out := render(t, cfg)
	for _, want := range []string{
		`data-component="comment_feed"`,
		"用户甲",
		"评论内容",
		"回复者",
		`data-lang="pb_anonymous"`, // empty name -> 匿名
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("items missing %q\nfull: %s", want, out)
		}
	}
}

func TestRenderEmpty(t *testing.T) {
	cfg := Config{
		Props:     DefaultProps(),
		Resolvers: &Resolvers{Empty: func(w io.Writer) error { _, err := io.WriteString(w, "<empty/>"); return err }},
	}
	out := render(t, cfg)
	if !strings.Contains(out, "<empty/>") {
		t.Fatalf("empty state missing: %s", out)
	}
}

func TestRenderPaging(t *testing.T) {
	cfg := Config{
		Props:     Props{Num: 20, Paging: true, PageURL: DefaultPageURL},
		Items:     []Comment{{Name: "x"}},
		Resolvers: &Resolvers{Paging: func(w io.Writer) error { _, err := io.WriteString(w, "<paging/>"); return err }},
	}
	out := render(t, cfg)
	if !strings.Contains(out, "<paging/>") {
		t.Fatalf("paging missing: %s", out)
	}
}

func TestEscaping(t *testing.T) {
	cfg := Config{
		Props: DefaultProps(),
		Items: []Comment{{Name: `<script>alert(1)</script>`, Content: "<b>x</b>"}},
	}
	out := render(t, cfg)
	if strings.Contains(out, `<script>`) {
		t.Fatal("name must be HTML-escaped")
	}
	// em-replace degraded path escapes the content (no raw <b>).
	if strings.Contains(out, "<b>x</b>") {
		t.Fatal("content must be escaped in degraded mode")
	}
}
