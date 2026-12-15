// Package t40 holds the D05 integration slice that verifies the read-only
// pagination slice (service/ssr/pagination) across the package boundary,
// wiring it the way v11 wires page validation into the SSR list-page context.
//
// The wiring under test is the real v11 data flow, not a re-modeled rule:
// a list controller validates the raw `page` query value with
// app/common/validate/Pagination.php (page in [1, PAGE_MAX], per_page in
// [1,100]), and the validated integer then feeds
// app/web/controller/concern/ResolvesPageContext::pageContext(), which hands
// it to app/common/util/PagedCanonical::of() for `page.canonical` /
// `page.alternates` (see /map Map::index, /plot* Plot.php, /vod/role/{id}
// VodRole.php, /search/hub Search.php). In Go the two halves live in
// service/ssr/pagination (the bounds + strict string parse) and
// service/ssr/seo (PagedCanonical). This slice owns only that wiring: the
// validated page int from pagination must flow into seo.PagedCanonical and
// produce the correct canonical, and every rejected page must map to the
// single `validation_failed` code *before* any canonical is generated.
//
// Out of scope here and therefore not fabricated:
//   - the path-segment half of the slice (pagination.ParsePageSegment, the
//     `art/:id/:page` route pattern `[1-9]\d{0,8}`) has no Go route dispatcher
//     yet, so its cross-module wiring (segment match -> 404 fallthrough) is
//     blocked until the web route layer exists;
//   - the HTTP 422/404 mapping and the list services that call
//     pagination.AssertPageWithinMax (/map, /plot, /gbook, /search) are
//     api/web controller + service responsibilities still pending integration;
//   - paginationOf's `total_pages = ceil(total/per_page)` lives in the
//     controller concern and is not part of the pagination slice.
package t40

import (
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagination"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
)

// pageCanonical is the minimal v11 wiring under test: validate the raw page
// string (the Pagination::class step), then pass the validated int to
// PagedCanonical::of for the page.canonical href. It uses the real functions
// from both packages; no rule is re-implemented here.
func pageCanonical(path, rawPage string) (string, error) {
	page, err := pagination.ParsePage(rawPage)
	if err != nil {
		return "", err
	}
	return seo.PagedCanonical(path, page), nil
}

// TestValidatedPageFlowsIntoCanonical pins the cross-package contract for the
// accepted page range: every value pagination.ParsePage accepts must flow into
// seo.PagedCanonical as a clean int, so the first page stays bare and page 2+
// (up to and including PAGE_MAX) carries ?page=N with no overflow/truncation.
func TestValidatedPageFlowsIntoCanonical(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		rawPage string
		want    string
	}{
		{"first page omits page", "/map", "1", "/map"},
		{"page two appends page", "/map", "2", "/map?page=2"},
		{"leading zeros parse to clean int", "/map", "007", "/map?page=7"},
		{"language prefix kept", "/en/vod", "2", "/en/vod?page=2"},
		// The PAGE_MAX boundary (issue #1249) must cross the package boundary
		// intact: 1000000000 is accepted by pagination and rendered verbatim by
		// PagedCanonical, proving the upper bound is never truncated on the way.
		{"PageMax boundary intact", "/map", "1000000000", "/map?page=1000000000"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := pageCanonical(tt.path, tt.rawPage)
			if err != nil {
				t.Fatalf("pageCanonical(%q, %q) err=%v, want nil", tt.path, tt.rawPage, err)
			}
			if got != tt.want {
				t.Fatalf("pageCanonical(%q, %q) = %q, want %q", tt.path, tt.rawPage, got, tt.want)
			}
		})
	}
}

// TestRejectedPageNeverReachesCanonical pins the rejection boundary of the
// wiring: any page pagination rejects must surface as the single machine code
// `validation_failed` (the 422 the controller returns), and the canonical
// generator is never reached. This is the cross-module half of the page
// boundary — the strict parser is what keeps malformed or overflowing page
// values out of the canonical/link layer.
func TestRejectedPageNeverReachesCanonical(t *testing.T) {
	rejected := []string{
		"0",                    // below 1
		"-1",                   // negative
		"1000000001",           // PageMax + 1
		"99999999999999999999", // overflows int, must not truncate
		"461168601842738792",   // int64-range value over PageMax
		"",                     // empty
		"abc",                  // non-numeric
		"1.5",                  // fraction (strict, unlike PHP is_numeric)
		"1e2",                  // exponent (strict)
		" 1",                   // surrounding whitespace
	}
	for _, raw := range rejected {
		t.Run(raw, func(t *testing.T) {
			got, err := pageCanonical("/map", raw)
			if err == nil {
				t.Fatalf("pageCanonical(%q, %q) = %q, want rejection", "/map", raw, got)
			}
			if code := pagination.Code(err); code != "validation_failed" {
				t.Fatalf("pageCanonical(%q, %q) code = %q, want validation_failed", "/map", raw, code)
			}
		})
	}
}

// TestPerPageBoundaryReachesCode pins the per_page half of the shared slice at
// the cross-package boundary: per_page is validated independently (v11
// `between:1,100`) and every rejection maps to the same `validation_failed`
// code, keeping the two pagination bounds contractually consistent even though
// per_page never feeds PagedCanonical.
func TestPerPageBoundaryReachesCode(t *testing.T) {
	valid := map[string]int{
		"1":   1,
		"20":  20,
		"100": 100,
	}
	for raw, want := range valid {
		if got, err := pagination.ParsePerPage(raw); err != nil || got != want {
			t.Fatalf("ParsePerPage(%q) = %d, %v; want %d, nil", raw, got, err, want)
		}
	}

	rejected := []string{"0", "101", "-1", "abc", "1.5"}
	for _, raw := range rejected {
		if _, err := pagination.ParsePerPage(raw); err == nil {
			t.Fatalf("ParsePerPage(%q) = nil, want rejection", raw)
		} else if pagination.Code(err) != "validation_failed" {
			t.Fatalf("ParsePerPage(%q) code = %q, want validation_failed", raw, pagination.Code(err))
		}
	}
}
