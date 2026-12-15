package seo

import "testing"

// TestPagedCanonical mirrors v11's PagedCanonicalIssue1225HttpTest assertions
// at the unit level (the pure helper that produces page.canonical / page.alternates
// hrefs). Inputs are synthetic paths only; no database, network or credentials.
func TestPagedCanonical(t *testing.T) {
	tests := []struct {
		name string
		path string
		page any
		want string
	}{
		{
			name: "page two appends query",
			path: "/type/drama",
			page: 2,
			want: "/type/drama?page=2",
		},
		{
			name: "page one int omits page",
			path: "/type/drama",
			page: 1,
			want: "/type/drama",
		},
		{
			name: "page one numeric string omits page",
			path: "/type/drama",
			page: "1",
			want: "/type/drama",
		},
		{
			name: "page two numeric string appends query",
			path: "/type/drama",
			page: "2",
			want: "/type/drama?page=2",
		},
		{
			name: "zero omits page",
			path: "/type/drama",
			page: 0,
			want: "/type/drama",
		},
		{
			name: "negative omits page",
			path: "/type/drama",
			page: -3,
			want: "/type/drama",
		},
		{
			name: "missing page defaults to first page",
			path: "/type/drama",
			page: nil,
			want: "/type/drama",
		},
		{
			name: "non numeric string defaults to first page",
			path: "/type/drama",
			page: "abc",
			want: "/type/drama",
		},
		{
			name: "non numeric type defaults to first page",
			path: "/type/drama",
			page: true,
			want: "/type/drama",
		},
		{
			name: "language prefix path keeps prefix",
			path: "/en/vod",
			page: 2,
			want: "/en/vod?page=2",
		},
		{
			name: "existing query joins with ampersand",
			path: "/type/drama?year=2024",
			page: 3,
			want: "/type/drama?year=2024&page=3",
		},
		{
			name: "int64 page value",
			path: "/map",
			page: int64(5),
			want: "/map?page=5",
		},
		{
			name: "fractional numeric string truncates",
			path: "/vod",
			page: "2.9",
			want: "/vod?page=2",
		},
		{
			name: "signed numeric string",
			path: "/vod",
			page: "+4",
			want: "/vod?page=4",
		},
		{
			name: "scientific numeric string matches PHP",
			path: "/vod",
			page: "1e3",
			want: "/vod?page=1000",
		},
		{
			name: "decimal with trailing dot accepted",
			path: "/vod",
			page: "2.",
			want: "/vod?page=2",
		},
		{
			name: "hex float string rejected like PHP",
			path: "/vod",
			page: "0x1p2",
			want: "/vod",
		},
		{
			name: "underscore numeric string rejected like PHP",
			path: "/vod",
			page: "1_0",
			want: "/vod",
		},
		{
			name: "unicode whitespace numeric string rejected like PHP",
			path: "/vod",
			page: "\u00a02",
			want: "/vod",
		},
		{
			name: "trailing junk rejected like PHP",
			path: "/vod",
			page: "2e2abc",
			want: "/vod",
		},
		{
			name: "overflowing exponent falls back to first page",
			path: "/vod",
			page: "1e999",
			want: "/vod",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := PagedCanonical(tt.path, tt.page); got != tt.want {
				t.Fatalf("PagedCanonical(%q, %#v) = %q, want %q", tt.path, tt.page, got, tt.want)
			}
		})
	}
}

// TestPagedCanonicalFirstPageNeverCarriesPage asserts the core v11 rule that
// the first page never carries a page parameter, whatever numeric shape the
// caller supplies.
func TestPagedCanonicalFirstPageNeverCarriesPage(t *testing.T) {
	for _, page := range []any{0, 1, int64(1), "1", "0", "-1", " 1 ", nil, "", "one", "0x1p2", "1_0", "\u00a02"} {
		if got := PagedCanonical("/type/drama", page); got != "/type/drama" {
			t.Fatalf("PagedCanonical(%q, %#v) = %q, want bare path", "/type/drama", page, got)
		}
	}
}

// TestPagedCanonicalV11Issue1225Routes mirrors the remaining named routes of
// v11's PagedCanonicalIssue1225HttpTest at the unit level. In that HTTP test
// the controllers build a bare content path via UrlRuleService (which never
// carries filter params such as order=hits — they are stripped by
// construction, not by PagedCanonical) and then hand that bare path here. So
// each row states the bare input directly; only the page parameter is ever
// added.
func TestPagedCanonicalV11Issue1225Routes(t *testing.T) {
	tests := []struct {
		name string
		path string
		page any
		want string
	}{
		// v11 case 3: /vod, /map, /plot are list pages that read page.
		{"vod page 2", "/vod", 2, "/vod?page=2"},
		{"map page 2", "/map", 2, "/map?page=2"},
		{"plot page 2", "/plot", 2, "/plot?page=2"},
		{"vod page 1", "/vod", 1, "/vod"},
		{"map page 1", "/map", 1, "/map"},
		// v11 case 4: non-default language prefix keeps the /{lang} prefix and
		// appends ?page=2.
		{"non-default language prefix page 2", "/en/vod", 2, "/en/vod?page=2"},
		{"non-default language prefix page 1", "/en/vod", 1, "/en/vod"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := PagedCanonical(tt.path, tt.page); got != tt.want {
				t.Fatalf("PagedCanonical(%q, %#v) = %q, want %q", tt.path, tt.page, got, tt.want)
			}
		})
	}
}

// TestPagedCanonicalFilterParamsAreCallerStripped pins the v11 case-2
// contract at the composition boundary: the canonical path handed to
// PagedCanonical is always a bare url_rule path, so filter params never reach
// the canonical. The input below is what the caller passes after building the
// content path; it does not contain order=hits even though the original
// request was /type/drama?page=3&order=hits.
func TestPagedCanonicalFilterParamsAreCallerStripped(t *testing.T) {
	// The bare path (filters already stripped upstream) + page 3 yields only
	// the page parameter, matching v11's expected canonical.
	if got := PagedCanonical("/type/drama", 3); got != "/type/drama?page=3" {
		t.Fatalf("PagedCanonical(bare path, 3) = %q, want /type/drama?page=3", got)
	}
}
