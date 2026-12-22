package filterchips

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
	if m.ID != "filter_chips" {
		t.Fatalf("id = %q, want filter_chips", m.ID)
	}
	if m.Kind != "filter" {
		t.Fatalf("kind = %q, want filter", m.Kind)
	}
	if len(m.Props) != 1 {
		t.Fatalf("props len = %d, want 1", len(m.Props))
	}
	if m.PeerStyles[0] != "filter_panel/style.css" {
		t.Fatalf("peer_styles = %v, want [filter_panel/style.css]", m.PeerStyles)
	}
}

func TestDefaultsAndValidate(t *testing.T) {
	p := DefaultProps()
	if p.Flag != "show" {
		t.Fatalf("default flag = %q, want show", p.Flag)
	}
	if got := (Props{}).Normalize(); got.Flag != "show" {
		t.Fatalf("normalize empty flag = %q, want show", got.Flag)
	}
	if err := (Props{Flag: "show"}).Validate(); err != nil {
		t.Fatalf("validate show: %v", err)
	}
	if err := (Props{Flag: "bogus"}).Validate(); err == nil {
		t.Fatal("validate bogus flag: want error")
	}
}

func TestRenderChips(t *testing.T) {
	types := []TypeItem{{TypeID: 2, TypeName: "喜剧"}, {TypeID: 3, TypeName: "动作"}, {TypeID: 9, TypeName: "未分类"}}
	out := render(t, Config{
		Props: DefaultProps(),
		Resolvers: &Resolvers{
			Types:      func() []TypeItem { return types },
			TypeURL:    func(t TypeItem, flag string) string { return "/vod/" + flag + "/" + strconv.Itoa(t.TypeID) },
			AllURL:     func() string { return "/vod/show" },
			TypeActive: func(t TypeItem) bool { return t.TypeID == 2 },
		},
	})

	if !strings.Contains(out, "data-filter-collapse") {
		t.Fatalf("missing nav: %s", out)
	}
	if !strings.Contains(out, `data-lang="vod_all"`) || !strings.Contains(out, "全部") {
		t.Fatalf("missing 全部 chip: %s", out)
	}
	// active subtype chip.
	if !strings.Contains(out, `class="bili-filter__chip on"`) {
		t.Fatalf("missing active chip: %s", out)
	}
	// soft chip last and marked.
	if !strings.Contains(out, "bili-filter__chip--soft") {
		t.Fatalf("missing soft chip: %s", out)
	}
	// 未分类 last.
	if strings.Index(out, "未分类") < strings.Index(out, "动作") {
		t.Fatalf("soft chip not last: %s", out)
	}
}

func TestRenderEmptyNoSeam(t *testing.T) {
	if out := render(t, Config{Props: DefaultProps()}); out != "" {
		t.Fatalf("nil resolvers must yield no output, got %q", out)
	}
	empty := render(t, Config{Props: DefaultProps(), Resolvers: &Resolvers{Types: func() []TypeItem { return nil }}})
	if empty != "" {
		t.Fatalf("empty types must yield no output, got %q", empty)
	}
}

func TestRenderFlagCarried(t *testing.T) {
	var gotFlag string
	render(t, Config{
		Props: Props{Flag: "type"},
		Resolvers: &Resolvers{
			Types:   func() []TypeItem { return []TypeItem{{TypeID: 1, TypeName: "全部子类"}} },
			TypeURL: func(t TypeItem, flag string) string { gotFlag = flag; return "/x" },
		},
	})
	if gotFlag != "type" {
		t.Fatalf("flag = %q, want type", gotFlag)
	}
}

func TestLabelLangGuarded(t *testing.T) {
	types := []TypeItem{{TypeID: 1, TypeName: "喜剧"}}
	withDict := render(t, Config{
		Props: DefaultProps(),
		Resolvers: &Resolvers{
			Types:     func() []TypeItem { return types },
			LangKnown: func(text, key string) bool { return key == "string_show_zfl" },
		},
	})
	if !strings.Contains(withDict, `data-lang="string_show_zfl"`) {
		t.Fatalf("label data-lang missing: %s", withDict)
	}
	noDict := render(t, Config{
		Props:     DefaultProps(),
		Resolvers: &Resolvers{Types: func() []TypeItem { return types }},
	})
	if strings.Contains(noDict, "string_show_zfl") {
		t.Fatalf("label data-lang must be absent without dictionary: %s", noDict)
	}
}

func TestEscaping(t *testing.T) {
	out := render(t, Config{
		Props: DefaultProps(),
		Resolvers: &Resolvers{
			Types:   func() []TypeItem { return []TypeItem{{TypeID: 1, TypeName: `<script>alert(1)</script>`}} },
			TypeURL: func(t TypeItem, flag string) string { return `javascript:alert(1)` },
		},
	})
	if strings.Contains(out, `<script>`) {
		t.Fatal("type name must be HTML-escaped")
	}
	if strings.Contains(out, `href="javascript:`) {
		t.Fatal("href must be URL-safe")
	}
}
