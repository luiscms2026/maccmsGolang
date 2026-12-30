package plot

import (
	"strings"
	"testing"
)

func render(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderPlotSearchNoJSFirstScreen locks the search list shell: standalone
// HTML, 剧情 heading, cards and pager, no <script>.
func TestRenderPlotSearchNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "剧情",
		Title:     "剧情 - 噜噜视频",
		Canonical: "https://example.test/plot/search?wd=三体",
		Items: []Item{
			{ID: 42, TypeID: 8, Name: "三体", URL: "/plot/42.html", Pic: "/p/42.jpg", Remarks: "更新至10集"},
		},
		Pagination: Pagination{Page: 1, TotalPages: 1},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<title>剧情 - 噜噜视频</title>`,
		`<link rel="canonical" href="https://example.test/plot/search?wd=%e4%b8%89%e4%bd%93">`,
		`<h1 class="k-page__title">剧情</h1>`,
		`href="/plot/42.html"`,
		`三体`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in plot search HTML:\n%s", want, got)
		}
	}
}

// TestRenderPlotSearchCardHref locks the content_card fallback.
func TestRenderPlotSearchCardHref(t *testing.T) {
	p := Page{SeriesTypeIDs: []int64{5}}
	cases := []struct {
		name string
		it   Item
		want string
	}{
		{"explicit", Item{URL: "/plot/1.html", ID: 1}, "/plot/1.html"},
		{"series", Item{ID: 42, TypeID: 5}, "/series/42"},
		{"play fallback", Item{ID: 43}, "/play/43/1/1.html"},
		{"no id", Item{}, "#"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := p.Href(tc.it); got != tc.want {
				t.Errorf("Href() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestRenderPlotSearchEscapes asserts card fields are escaped.
func TestRenderPlotSearchEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "剧情",
		Items: []Item{
			{Name: "三体 <b>危险</b>", URL: "javascript:alert(1)"},
		},
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("card markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
}

// TestRenderPlotSearchEmptyState locks the empty-state placeholder.
func TestRenderPlotSearchEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", PageTitle: "剧情"})

	if !strings.Contains(got, "暂无内容") {
		t.Errorf("empty-state placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-lcard") {
		t.Errorf("empty page must not render cards:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}
