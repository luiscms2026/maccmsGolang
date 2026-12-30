package user_favs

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

// TestRenderFavsNoJSFirstScreen locks the favourites shell: standalone HTML,
// list rows, no <script>.
func TestRenderFavsNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Title:    "我的收藏",
		Items: []Row{
			{ID: 1, Name: "三体", Link: "/vod/1.html", Pic: "/p/1.jpg", TypeName: "科幻"},
			{ID: 2, Name: "流浪地球", Link: "/vod/2.html"},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<title>我的收藏 - 噜噜视频</title>`,
		`href="/vod/1.html"`,
		`三体`,
		`流浪地球`,
		`科幻`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in favs HTML:\n%s", want, got)
		}
	}
}

// TestRenderFavsEmptyState locks the empty-list placeholder.
func TestRenderFavsEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, "<title>我的收藏 - 噜噜视频</title>") {
		t.Errorf("fallback title missing:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderFavsEscapes asserts the row name/type name are escaped.
func TestRenderFavsEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Row{
			{ID: 1, Name: `三体 <b>危险</b>`, Link: "javascript:alert(1)", TypeName: `科幻 <i>x</i>`},
		},
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("row name markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if strings.Contains(got, "<i>x</i>") {
		t.Errorf("type name markup was not escaped:\n%s", got)
	}
}

// TestRenderFavsShowMore locks the load-more state.
func TestRenderFavsShowMore(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		Items:      []Row{{ID: 1, Name: "三体", Link: "/vod/1.html"}},
		Pagination: Pagination{Page: 1, TotalPages: 3},
	})

	if !strings.Contains(got, "load more") && !strings.Contains(got, "data-k-load") && !strings.Contains(got, "加载") {
		t.Errorf("load-more button missing for multi-page favs:\n%s", got)
	}
}
