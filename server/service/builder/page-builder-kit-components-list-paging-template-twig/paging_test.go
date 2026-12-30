package paging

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
	if m.ID != "paging" {
		t.Fatalf("id = %q, want paging", m.ID)
	}
	if m.Kind != "fragment" {
		t.Fatalf("kind = %q, want fragment", m.Kind)
	}
	if len(m.Props) != 1 {
		t.Fatalf("props len = %d, want 1", len(m.Props))
	}
}

func TestRenderNoOutput(t *testing.T) {
	if out := render(t, Config{Props: DefaultProps(), Pg: Pg{RecordTotal: 0, PageTotal: 1}}); out != "" {
		t.Fatalf("single page must yield no output, got %q", out)
	}
	if out := render(t, Config{Props: DefaultProps(), Pg: Pg{RecordTotal: 10, PageTotal: 1}}); out != "" {
		t.Fatalf("page_total 1 must yield no output, got %q", out)
	}
}

func TestRenderPaging(t *testing.T) {
	cfg := Config{
		Props: DefaultProps(),
		Pg: Pg{
			RecordTotal: 100,
			PageTotal:   10,
			PageCurrent: 3,
			PagePrev:    2,
			PageNext:    4,
			PageNumMin:  1,
			PageNumMax:  5,
			PageNum:     []int{1, 2, 3, 4, 5},
			PageURL:     "art/index",
		},
		Resolvers: &Resolvers{
			URLPage: func(pageURL string, page int) string { return "/" + pageURL + "/" + strconv.Itoa(page) },
		},
	}
	out := render(t, cfg)

	if !strings.Contains(out, `data-mac-paging`) {
		t.Fatalf("missing nav: %s", out)
	}
	if !strings.Contains(out, `data-page-total="10"`) || !strings.Contains(out, `data-page-current="3"`) {
		t.Fatalf("data attrs missing: %s", out)
	}
	if !strings.Contains(out, "首页") || !strings.Contains(out, "尾页") {
		t.Fatalf("edges missing: %s", out)
	}
	if !strings.Contains(out, "上一页") || !strings.Contains(out, "下一页") {
		t.Fatalf("arrows missing: %s", out)
	}
	// active page.
	if !strings.Contains(out, `class="bili-paging__num is-on"`) {
		t.Fatalf("active num missing: %s", out)
	}
	if !strings.Contains(out, `aria-current="page"`) {
		t.Fatalf("aria-current missing: %s", out)
	}
	if !strings.Contains(out, `href="/art/index/2"`) {
		t.Fatalf("prev href missing: %s", out)
	}
	// jump field.
	if !strings.Contains(out, `id="pg-3-10"`) || !strings.Contains(out, "跳转") {
		t.Fatalf("jump field missing: %s", out)
	}
}

func TestRenderEllipsis(t *testing.T) {
	out := render(t, Config{
		Props: DefaultProps(),
		Pg: Pg{
			RecordTotal: 500,
			PageTotal:   50,
			PageCurrent: 25,
			PagePrev:    24,
			PageNext:    26,
			PageNumMin:  23,
			PageNumMax:  27,
			PageNum:     []int{23, 24, 25, 26, 27},
			PageURL:     "art/index",
		},
	})
	if !strings.Contains(out, "…") {
		t.Fatalf("ellipsis missing: %s", out)
	}
	if !strings.Contains(out, `>1<`) || !strings.Contains(out, `>50<`) {
		t.Fatalf("leading/trailing page numbers missing: %s", out)
	}
}

func TestDisabledFirstPage(t *testing.T) {
	out := render(t, Config{
		Props: DefaultProps(),
		Pg: Pg{
			RecordTotal: 50,
			PageTotal:   5,
			PageCurrent: 1,
			PagePrev:    1,
			PageNext:    2,
			PageNumMin:  1,
			PageNumMax:  5,
			PageNum:     []int{1, 2, 3, 4, 5},
			PageURL:     "art/index",
		},
	})
	if !strings.Contains(out, `is-disabled`) {
		t.Fatalf("disabled state missing: %s", out)
	}
	if !strings.Contains(out, `href="javascript:;"`) {
		t.Fatalf("disabled href missing: %s", out)
	}
}
