package label_recommended

import (
	"strings"
	"testing"
)

func render(t *testing.T, p RecommendedPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderRecommended(&sb, p); err != nil {
		t.Fatalf("RenderRecommended: %v", err)
	}
	return sb.String()
}

// TestRenderRecommendedNoJSFirstScreen locks the recommended page shell:
// standalone HTML, cards and pager, no <script>.
func TestRenderRecommendedNoJSFirstScreen(t *testing.T) {
	got := render(t, RecommendedPage{
		SiteName:      "噜噜视频",
		PageTitle:     "高分推荐",
		Canonical:     "https://example.test/label/recommended",
		Lang:          "zh-Hans",
		SeriesTypeIDs: []int64{5},
		Items: []Card{
			{Href: "/vod/1.html", ID: 1, Name: "三体", Pic: "/p/1.jpg", TypeName: "科幻"},
			{ID: 2, Name: "流浪地球", Pic: "/p/2.jpg"},
		},
		Pagination: Pagination{Page: 1, TotalPages: 2},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<title>高分推荐 - 噜噜视频</title>`,
		`<link rel="canonical" href="https://example.test/label/recommended">`,
		`href="/vod/1.html"`,
		`三体`,
		`流浪地球`,
		`科幻`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in recommended HTML:\n%s", want, got)
		}
	}
}

// TestRenderRecommendedCardHref locks the card link fallback: Href, URL,
// series type, /play/{id}/1/1.html, then "#".
func TestRenderRecommendedCardHref(t *testing.T) {
	p := RecommendedPage{SeriesTypeIDs: []int64{5}}
	cases := []struct {
		name string
		c    Card
		want string
	}{
		{"href wins", Card{Href: "/vod/1.html", ID: 1}, "/vod/1.html"},
		{"url second", Card{URL: "/vod/2.html", ID: 2}, "/vod/2.html"},
		{"series type", Card{ID: 42, TypeID: 5}, "/series/42"},
		{"play fallback", Card{ID: 43}, "/play/43/1/1.html"},
		{"no id", Card{}, "#"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := p.CardHref(tc.c); got != tc.want {
				t.Errorf("CardHref() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestRenderRecommendedEscapes asserts card fields are escaped.
func TestRenderRecommendedEscapes(t *testing.T) {
	got := render(t, RecommendedPage{
		SiteName: "噜噜视频",
		Items: []Card{
			{Name: `三体 <b>危险</b>`, Href: "javascript:alert(1)", TypeName: `科幻 <i>x</i>`},
		},
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("card name markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if strings.Contains(got, "<i>x</i>") {
		t.Errorf("type name markup was not escaped:\n%s", got)
	}
}

// TestRenderRecommendedEmptyState locks the empty-list placeholder.
func TestRenderRecommendedEmptyState(t *testing.T) {
	got := render(t, RecommendedPage{SiteName: "噜噜视频"})

	if !strings.Contains(got, "暂无") {
		t.Errorf("empty-state placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderRecommendedErrorState locks the role=alert error branch.
func TestRenderRecommendedErrorState(t *testing.T) {
	got := render(t, RecommendedPage{SiteName: "噜噜视频", Error: "排行加载失败，请稍后重试"})

	if !strings.Contains(got, "role=\"alert\"") {
		t.Errorf("error state missing:\n%s", got)
	}
	if !strings.Contains(got, "排行加载失败，请稍后重试") {
		t.Errorf("error message missing:\n%s", got)
	}
}
