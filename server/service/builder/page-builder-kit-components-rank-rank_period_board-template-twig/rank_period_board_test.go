package rankperiodboard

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
	if m.ID != "rank_period_board" {
		t.Fatalf("id = %q, want rank_period_board", m.ID)
	}
	if m.Kind != "rank" {
		t.Fatalf("kind = %q, want rank", m.Kind)
	}
	if len(m.Props) != 6 {
		t.Fatalf("props len = %d, want 6", len(m.Props))
	}
	if len(m.PeerStyles) != 1 || m.PeerStyles[0] != "rank_list/style.css" {
		t.Fatalf("peer_styles = %v", m.PeerStyles)
	}
}

func TestDefaultsAndValidate(t *testing.T) {
	p := DefaultProps()
	if p.Num != 20 || p.Period != "week" || p.Mid != 1 {
		t.Fatalf("defaults = %+v", p)
	}
	if err := DefaultProps().Validate(); err != nil {
		t.Fatalf("validate defaults: %v", err)
	}
	if err := (Props{Num: 20, Period: "bogus", Mid: 1}).Validate(); err == nil {
		t.Fatal("validate bogus period: want error")
	}
}

func TestClampPeriod(t *testing.T) {
	if got := clampPeriod("month"); got != "month" {
		t.Fatalf("clampPeriod month = %q", got)
	}
	if got := clampPeriod("bogus"); got != "week" {
		t.Fatalf("clampPeriod bogus = %q", got)
	}
}

func TestRender(t *testing.T) {
	var gotPeriods []string
	cfg := Config{
		Props: DefaultProps(),
		Resolvers: &Resolvers{
			URL: func(action string) string { return "/" + action },
			RankList: func(w io.Writer, num, typeID, mid int, period string) error {
				gotPeriods = append(gotPeriods, period)
				_, err := w.Write([]byte("<rank:" + period + ">"))
				return err
			},
		},
	}
	out := render(t, cfg)

	if !strings.Contains(out, `data-component="rank_period_board"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, `data-default-period="week"`) {
		t.Fatalf("default period missing: %s", out)
	}
	if !strings.Contains(out, "日榜") || !strings.Contains(out, "周榜") || !strings.Contains(out, "月榜") {
		t.Fatalf("tabs missing: %s", out)
	}
	if !strings.Contains(out, `href="/label/rank#day"`) {
		t.Fatalf("tab href missing: %s", out)
	}
	if !strings.Contains(out, "<rank:day>") || !strings.Contains(out, "<rank:week>") || !strings.Contains(out, "<rank:month>") {
		t.Fatalf("panels missing: %s", out)
	}
	if len(gotPeriods) != 3 || gotPeriods[0] != "day" || gotPeriods[1] != "week" || gotPeriods[2] != "month" {
		t.Fatalf("period order = %v, want [day week month]", gotPeriods)
	}
}

func TestRenderTitleAndHide(t *testing.T) {
	out := render(t, Config{Props: Props{Num: 20, Period: "week", Mid: 1, Title: "我的榜", HideTitle: true}})
	if strings.Contains(out, "我的榜") {
		t.Fatalf("hide_title=true must hide title: %s", out)
	}
	out = render(t, Config{Props: Props{Num: 20, Period: "week", Mid: 1, Title: "我的榜"}})
	if !strings.Contains(out, "我的榜") {
		t.Fatalf("title missing: %s", out)
	}
}

func TestEscaping(t *testing.T) {
	out := render(t, Config{Props: Props{Num: 20, Period: "week", Mid: 1, Title: `<script>alert(1)</script>`}})
	if strings.Contains(out, `<script>`) {
		t.Fatal("title must be HTML-escaped")
	}
}
