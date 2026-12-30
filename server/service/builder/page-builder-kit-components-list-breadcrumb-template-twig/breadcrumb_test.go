package breadcrumb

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
	if m.ID != "breadcrumb" || m.Kind != "nav" || m.Category != "list" {
		t.Fatalf("identity = %+v", m)
	}
}

func TestAutoDerivation(t *testing.T) {
	// type_name wins.
	cfg := Config{Props: DefaultProps(), Context: Context{HomePath: "/", TypeName: "电影", VodName: "片", WD: "x"}}
	out := render(t, cfg)
	if !strings.Contains(out, "首页") || !strings.Contains(out, "电影") {
		t.Fatalf("auto items missing: %s", out)
	}
	if strings.Contains(out, "片") || strings.Contains(out, "x") {
		t.Fatalf("auto must pick only the first non-empty: %s", out)
	}
	if strings.Count(out, "pb-breadcrumb__sep") != 1 {
		t.Fatalf("expected 1 separator, got %d: %s", strings.Count(out, "pb-breadcrumb__sep"), out)
	}

	// vod_name wins when type_name empty.
	out = render(t, Config{Props: DefaultProps(), Context: Context{HomePath: "/", VodName: "片"}})
	if !strings.Contains(out, "片") {
		t.Fatalf("vod_name auto item missing: %s", out)
	}

	// wd wins (with prefix) when both empty.
	out = render(t, Config{Props: DefaultProps(), Context: Context{HomePath: "/", WD: "关键词"}})
	if !strings.Contains(out, "关键词") || !strings.Contains(out, "搜索：") {
		t.Fatalf("wd auto item missing: %s", out)
	}
}

func TestExplicitItems(t *testing.T) {
	cfg := Config{
		Props: Props{
			Auto: false,
			Sep:  "/",
			Items: []Item{
				{Name: "首页", URL: "/", Lang: "string_home"},
				{Name: "电影"},
			},
		},
	}
	out := render(t, cfg)
	if !strings.Contains(out, `href="/"`) {
		t.Fatalf("link item missing: %s", out)
	}
	if !strings.Contains(out, `>电影<`) {
		t.Fatalf("span item missing: %s", out)
	}
	// custom sep.
	if !strings.Contains(out, `pb-breadcrumb__sep">/</span>`) {
		t.Fatalf("custom sep missing: %s", out)
	}
}

func TestAutoFalseEmptyItemsRendersNothing(t *testing.T) {
	cfg := Config{Props: Props{Auto: false, Sep: "›"}}
	if out := render(t, cfg); out != "" {
		t.Fatalf("auto=false + empty items must render nothing, got %q", out)
	}
}

func TestEscaping(t *testing.T) {
	cfg := Config{Props: Props{Auto: false, Sep: "›", Items: []Item{{Name: `<script>alert(1)</script>`, URL: "javascript:alert(1)"}}}}
	out := render(t, cfg)
	if strings.Contains(out, `<script>`) {
		t.Fatal("name must be HTML-escaped")
	}
	if strings.Contains(out, `href="javascript:`) {
		t.Fatal("javascript: href must be neutralized")
	}
}
