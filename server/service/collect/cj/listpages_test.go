package cj

import (
	"errors"
	"reflect"
	"testing"
)

func TestIsAllowedSourceType(t *testing.T) {
	allowed := map[SourceType]bool{}
	for _, st := range AllowedSourceTypes {
		allowed[st] = true
	}
	for st := SourceType(-2); st <= SourceType(6); st++ {
		if got := IsAllowedSourceType(st); got != allowed[st] {
			t.Errorf("IsAllowedSourceType(%d) = %v, want %v", st, got, allowed[st])
		}
	}
}

func TestNumberedPageCount(t *testing.T) {
	cases := []struct {
		name       string
		start, end int
		step       int
		want       int
	}{
		{"single page", 1, 1, 1, 1},
		{"ten pages step one", 1, 10, 1, 10},
		{"odd pages step two", 1, 10, 2, 5},
		{"offset paging 0,20,40", 0, 20, 20, 2},
		{"end below start collapses", 5, 3, 1, 1},
		{"end below start with step", 5, 3, 7, 1},
		{"zero step clamped to one", 1, 10, 0, 10},
		{"negative step clamped to one", 1, 10, -5, 10},
		{"exactly max list pages", 1, MaxListPages, 1, MaxListPages},
		{"max pages with step two", 1, MaxListPages * 2, 2, MaxListPages},
		{"one over max", 1, MaxListPages + 1, 1, MaxListPages + 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := NumberedPageCount(c.start, c.end, c.step); got != c.want {
				t.Fatalf("NumberedPageCount(%d,%d,%d) = %d, want %d", c.start, c.end, c.step, got, c.want)
			}
		})
	}
}

func TestAssertListPageCount(t *testing.T) {
	if err := AssertListPageCount(1, MaxListPages, 1); err != nil {
		t.Fatalf("AssertListPageCount(at limit) = %v, want nil", err)
	}
	if err := AssertListPageCount(1, 1, 1); err != nil {
		t.Fatalf("AssertListPageCount(single) = %v, want nil", err)
	}
	err := AssertListPageCount(1, MaxListPages+1, 1)
	if !errors.Is(err, ErrListPagesOverLimit) {
		t.Fatalf("AssertListPageCount(over limit) = %v, want ErrListPagesOverLimit", err)
	}
	// A huge range with a large step still yields a bounded count.
	if err := AssertListPageCount(0, 50000, 100); err != nil {
		t.Fatalf("AssertListPageCount(big step) = %v, want nil", err)
	}
}

func TestBuildNumberedURLs(t *testing.T) {
	cases := []struct {
		name             string
		urlPage          string
		start, end, step int
		want             []string
	}{
		{
			name:    "basic range",
			urlPage: "http://src.example/list/(*).html",
			start:   1, end: 3, step: 1,
			want: []string{
				"http://src.example/list/1.html",
				"http://src.example/list/2.html",
				"http://src.example/list/3.html",
			},
		},
		{
			name:    "step skips pages",
			urlPage: "http://src.example/(*)",
			start:   1, end: 5, step: 2,
			want: []string{"http://src.example/1", "http://src.example/3", "http://src.example/5"},
		},
		{
			name:    "end below start yields one url",
			urlPage: "http://src.example/(*)",
			start:   5, end: 1, step: 1,
			want: []string{"http://src.example/5"},
		},
		{
			name:    "zero step clamped to one",
			urlPage: "http://src.example/(*)",
			start:   1, end: 2, step: 0,
			want: []string{"http://src.example/1", "http://src.example/2"},
		},
		{
			name:    "every placeholder replaced",
			urlPage: "http://src.example/(*)/(*).html",
			start:   7, end: 7, step: 1,
			want: []string{"http://src.example/7/7.html"},
		},
		{
			name:    "no placeholder repeats literal",
			urlPage: "http://src.example/list.html",
			start:   1, end: 2, step: 1,
			want: []string{"http://src.example/list.html", "http://src.example/list.html"},
		},
		{
			name:    "offset paging 0,20,40",
			urlPage: "http://src.example/list/(*).html",
			start:   0, end: 40, step: 20,
			want: []string{
				"http://src.example/list/0.html",
				"http://src.example/list/20.html",
				"http://src.example/list/40.html",
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := BuildNumberedURLs(c.urlPage, c.start, c.end, c.step)
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("BuildNumberedURLs(%q,%d,%d,%d) = %q, want %q", c.urlPage, c.start, c.end, c.step, got, c.want)
			}
		})
	}
}

func TestBuildListPageURLsNumbered(t *testing.T) {
	got := BuildListPageURLs(ListPageConfig{
		SourceType:    SourceTypeNumbered,
		URLPage:       "http://src.example/(*)",
		PagesizeStart: 1,
		PagesizeEnd:   3,
		ParNum:        1,
	})
	want := []string{"http://src.example/1", "http://src.example/2", "http://src.example/3"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("BuildListPageURLs(numbered) = %q, want %q", got, want)
	}
}

func TestBuildListPageURLsMultiURL(t *testing.T) {
	got := BuildListPageURLs(ListPageConfig{
		SourceType: SourceTypeMultiURL,
		URLPage:    "http://a.example\r\nhttp://b.example\r\n\r\n  http://c.example  \r\n",
	})
	want := []string{"http://a.example", "http://b.example", "http://c.example"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("BuildListPageURLs(multi) = %q, want %q", got, want)
	}
}

func TestBuildListPageURLsMultiURLNoCRLF(t *testing.T) {
	// v11 explodes on "\r\n" only; a lone "\n" is not a separator.
	got := BuildListPageURLs(ListPageConfig{
		SourceType: SourceTypeMultiURL,
		URLPage:    "http://a.example\nhttp://b.example",
	})
	want := []string{"http://a.example\nhttp://b.example"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("BuildListPageURLs(multi, LF only) = %q, want %q", got, want)
	}
}

func TestBuildListPageURLsMultiURLTrimCharset(t *testing.T) {
	// Pins the v11 multi-URL branch's PHP trim() default charlist: tab, NUL
	// and vertical tab are all stripped from line edges, alongside space
	// (the Go splitCRLFLines mirrors that exact cutset).
	got := BuildListPageURLs(ListPageConfig{
		SourceType: SourceTypeMultiURL,
		URLPage:    "\t\x00http://a.example\v\r\n\thttp://b.example\x00\r\n",
	})
	want := []string{"http://a.example", "http://b.example"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("BuildListPageURLs(multi, trim charset) = %q, want %q", got, want)
	}
}

func TestBuildListPageURLsMultiURLAllBlank(t *testing.T) {
	// A multi-URL textarea made entirely of blank lines yields an empty set
	// (v11 array_filter after trim drops every empty line).
	for _, text := range []string{"\r\n\r\n", "  \r\n\t\r\n", "\r\n"} {
		if got := BuildListPageURLs(ListPageConfig{SourceType: SourceTypeMultiURL, URLPage: text}); len(got) != 0 {
			t.Fatalf("BuildListPageURLs(multi, %q) = %q, want empty", text, got)
		}
	}
}

func TestBuildListPageURLsSingle(t *testing.T) {
	got := BuildListPageURLs(ListPageConfig{SourceType: SourceTypeSingleURL, URLPage: "http://only.example/list"})
	want := []string{"http://only.example/list"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("BuildListPageURLs(single) = %q, want %q", got, want)
	}

	if got := BuildListPageURLs(ListPageConfig{SourceType: SourceTypeSingleURL, URLPage: ""}); len(got) != 0 {
		t.Fatalf("BuildListPageURLs(single, empty) = %q, want empty", got)
	}
}

func TestBuildListPageURLsUnsupported(t *testing.T) {
	// RSS (4) and anything else yield nothing, matching v11 default branch.
	for _, st := range []SourceType{0, 4, -1} {
		if got := BuildListPageURLs(ListPageConfig{SourceType: st, URLPage: "http://x.example/(*)"}); len(got) != 0 {
			t.Fatalf("BuildListPageURLs(source_type=%d) = %q, want empty", st, got)
		}
	}
}
