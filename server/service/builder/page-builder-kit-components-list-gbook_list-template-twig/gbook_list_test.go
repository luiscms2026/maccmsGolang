package gbooklist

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
	if m.ID != "gbook_list" {
		t.Fatalf("id = %q, want gbook_list", m.ID)
	}
	if m.Kind != "content" {
		t.Fatalf("kind = %q, want content", m.Kind)
	}
	if !m.PaletteInject {
		t.Fatal("palette_inject = false, want true")
	}
	if len(m.Props) != 4 {
		t.Fatalf("props len = %d, want 4", len(m.Props))
	}
}

func TestDefaultsAndValidate(t *testing.T) {
	p := DefaultProps()
	if !p.Paging || p.PageURL != "gbook/index" {
		t.Fatalf("defaults = %+v, want paging true pageurl gbook/index", p)
	}
	if err := (Props{Num: 20}).Validate(); err != nil {
		t.Fatalf("validate num 20: %v", err)
	}
	if err := (Props{Num: 60}).Validate(); err == nil {
		t.Fatal("validate num 60: want error")
	}
}

func TestResolveNum(t *testing.T) {
	cases := []struct {
		num, pagesize, want int
	}{
		{10, 30, 10},
		{0, 30, 30},
		{0, 0, 20},
	}
	for _, c := range cases {
		if got := resolveNum(Props{Num: c.num}, Context{Pagesize: c.pagesize}); got != c.want {
			t.Fatalf("resolveNum(%d, %d) = %d, want %d", c.num, c.pagesize, got, c.want)
		}
	}
}

func TestRenderItems(t *testing.T) {
	cfg := Config{
		Props: DefaultProps(),
		Items: []GbookItem{
			{GbookID: 1, UserID: 7, UserPortrait: "/p/7.png", GbookName: "张三", GbookTime: "2024-01-01 10:00:00", GbookContent: "第一条", GbookReply: "官方回复内容", GbookReplyTime: "2024-01-02 09:00:00"},
			{GbookID: 2, GbookName: "", GbookTime: "2024-01-01 11:00:00", GbookContent: "游客留言"},
		},
		Total: 5,
		Resolvers: &Resolvers{
			ImgURL: func(p string) string { return "https://cdn" + p },
			DayFmt: func(d string) template.HTML { return template.HTML("刚刚") },
		},
	}
	out := render(t, cfg)

	if !strings.Contains(out, `data-component="gbook_list"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, "全部留言") || !strings.Contains(out, `data-lang="string_gbook_list"`) {
		t.Fatalf("default title missing: %s", out)
	}
	if !strings.Contains(out, `id="gbook-1"`) || !strings.Contains(out, `id="gbook-2"`) {
		t.Fatalf("item ids missing: %s", out)
	}
	if !strings.Contains(out, `src="https://cdn/p/7.png"`) {
		t.Fatalf("portrait img missing: %s", out)
	}
	if !strings.Contains(out, "张三") || !strings.Contains(out, "第一条") {
		t.Fatalf("item content missing: %s", out)
	}
	if !strings.Contains(out, "官方回复") || !strings.Contains(out, "官方回复内容") {
		t.Fatalf("reply missing: %s", out)
	}
	if !strings.Contains(out, `<span data-lang="pb_guest">访客</span>`) {
		t.Fatalf("guest name missing: %s", out)
	}
	if !strings.Contains(out, "5") || !strings.Contains(out, "条") {
		t.Fatalf("count missing: %s", out)
	}
}

func TestRenderEmpty(t *testing.T) {
	out := render(t, Config{Props: DefaultProps()})
	if !strings.Contains(out, "还没有人留言哎") {
		t.Fatalf("empty state missing: %s", out)
	}
	if !strings.Contains(out, `data-gbook-focus`) {
		t.Fatalf("empty CTA missing: %s", out)
	}
}

func TestRenderPaging(t *testing.T) {
	out := render(t, Config{
		Props: DefaultProps(),
		Items: []GbookItem{{GbookID: 1, GbookName: "张三"}},
		Resolvers: &Resolvers{
			Paging: func(w io.Writer) error { _, err := w.Write([]byte("<nav>P</nav>")); return err },
		},
	})
	if !strings.Contains(out, "<nav>P</nav>") {
		t.Fatalf("paging missing: %s", out)
	}
}

func TestEscaping(t *testing.T) {
	out := render(t, Config{
		Props: DefaultProps(),
		Items: []GbookItem{{GbookID: 1, GbookName: `<script>alert(1)</script>`, GbookContent: `<b>hi</b>`}},
	})
	if strings.Contains(out, `<script>`) {
		t.Fatal("name must be HTML-escaped")
	}
	if strings.Contains(out, `<b>hi</b>`) {
		t.Fatal("content must be HTML-escaped")
	}
}
