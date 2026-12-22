package series_show

import (
	"strings"
	"testing"
)

func render(t *testing.T, p ShowPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderSeriesShowNoJSFirstScreen locks the series detail shell: standalone
// HTML, series title, no <script>.
func TestRenderSeriesShowNoJSFirstScreen(t *testing.T) {
	got := render(t, ShowPage{
		SiteName:      "噜噜视频",
		Canonical:     "https://example.test/series/1",
		Lang:          "zh-Hans",
		SeriesID:      1,
		SeriesTitle:   "三体",
		SeriesBlurb:   "科幻剧",
		SeriesUpdated: 10,
		SeriesTotalEp: 30,
		Vod:           Vod{ID: 1, Name: "三体", Pic: "/p/1.jpg"},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<link rel="canonical" href="https://example.test/series/1">`,
		`三体`,
		`科幻剧`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in series show HTML:\n%s", want, got)
		}
	}
}

// TestRenderSeriesShowEscapes asserts the series fields are escaped.
func TestRenderSeriesShowEscapes(t *testing.T) {
	got := render(t, ShowPage{
		SiteName:    "噜噜视频",
		SeriesTitle: `三体 <b>危险</b>`,
		SeriesBlurb: "剧情 & 符号",
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("series title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "三体 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped series title missing:\n%s", got)
	}
	// SeriesBlurb is pre-stripped by the provider; only & is escaped on render.
	if !strings.Contains(got, "剧情 &amp; 符号") {
		t.Errorf("blurb ampersand not escaped:\n%s", got)
	}
}

// TestRenderSeriesShowEmptyState locks the degenerate-model fallback.
func TestRenderSeriesShowEmptyState(t *testing.T) {
	got := render(t, ShowPage{SiteName: "噜噜视频"})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}
