// Package pagination implements the D05 pagination boundary and path-segment
// slice: the `page`/`per_page` bounds shared by every public list, search and
// member-centre endpoint, plus the article reading-page `page` path-segment
// shape. It mirrors v11 app/common/validate/Pagination.php (PAGE_MAX,
// page >= 1, per_page 1..100, assertPageWithinMax) and the `art/:id/:page`
// route pattern `[1-9]\d{0,8}` (app/web/route/route.php:140-141).
//
// The slice is pure and self-contained. It turns raw query strings into
// validated integers (the overflow-safe boundary: a page such as
// "99999999999999999999" that cannot fit an int is rejected, never truncated)
// and also validates already-parsed integers for the callers that read `page`
// straight from the request — v11's /map, /plot, /gbook, /search controllers
// cast `(int)` before the validate layer and only call
// Pagination::assertPageWithinMax. No database, cache or network is touched.
//
// Every rejection maps to the single machine code `validation_failed`, the
// same 422 code v11 uses here. ParsePage/ParsePerPage parse strictly
// (strconv.Atoi): PHP's loose is_numeric coercion of "1.5"/"1e2" and its
// empty-string-to-0 cast are typing artifacts this slice deliberately does not
// reproduce, matching the existing search/query slice's convention. The only
// rule that matters on the wire is the bounds check.
package pagination

import (
	"errors"
	"strconv"
)

// Pagination bounds and defaults mirroring v11 Pagination constants.
const (
	// PageMax is the `page` upper bound (v11 Pagination::PAGE_MAX, issue #1249:
	// kept small enough that (page-1)*per_page cannot overflow on the wire).
	PageMax = 1000000000

	// PerPageMax is the `per_page` upper bound (v11 `between:1,100`).
	PerPageMax = 100

	// PageDefault is the `page` value when the key is absent (v11 callers
	// default page to 1 before validation).
	PageDefault = 1

	// PerPageDefault is the `per_page` value when the key is absent.
	PerPageDefault = 20
)

// ErrValidationFailed is the sentinel error for every rejection in this slice.
var ErrValidationFailed = errors.New("pagination: validation_failed")

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	if errors.Is(err, ErrValidationFailed) {
		return "validation_failed"
	}
	return ""
}

// ValidatePage mirrors the v11 `page` rule `integer|egt:1|elt:PAGE_MAX`: page
// must be within [1, PageMax].
func ValidatePage(page int) error {
	if page < 1 || page > PageMax {
		return ErrValidationFailed
	}
	return nil
}

// ValidatePerPage mirrors the v11 `per_page` rule `integer|between:1,100`:
// perPage must be within [1, PerPageMax].
func ValidatePerPage(perPage int) error {
	if perPage < 1 || perPage > PerPageMax {
		return ErrValidationFailed
	}
	return nil
}

// Validate checks both page and perPage in the same order as the v11 validate
// class (page first, then per_page).
func Validate(page, perPage int) error {
	if err := ValidatePage(page); err != nil {
		return err
	}
	return ValidatePerPage(perPage)
}

// AssertPageWithinMax mirrors v11 Pagination::assertPageWithinMax, the
// upper-bound-only guard for services that read `(int) $query['page']` directly
// and bypass the full validate layer (web /map, /plot, /gbook, /search). A
// page below 1 is the caller's responsibility (v11 pre-clamps with max(1, ...)),
// so only page > PageMax is rejected here.
func AssertPageWithinMax(page int) error {
	if page > PageMax {
		return ErrValidationFailed
	}
	return nil
}

// ParsePage parses a raw `page` query value and validates it in one step. Any
// non-integer or out-of-bounds value — including an integer that overflows the
// platform int, which v11 must reject instead of letting (page-1)*per_page
// overflow — returns ErrValidationFailed.
func ParsePage(raw string) (int, error) {
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, ErrValidationFailed
	}
	if err := ValidatePage(v); err != nil {
		return 0, err
	}
	return v, nil
}

// ParsePerPage parses a raw `per_page` query value and validates it in one
// step, mirroring ParsePage's strict-overflow contract for the 1..PerPageMax
// range.
func ParsePerPage(raw string) (int, error) {
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, ErrValidationFailed
	}
	if err := ValidatePerPage(v); err != nil {
		return 0, err
	}
	return v, nil
}

// ParsePageSegment validates a `page` path segment against the v11 article
// reading-page route pattern `[1-9]\d{0,8}`: 1 to 9 ASCII digits, no leading
// zero, no sign, no fraction. It returns the parsed page and true when the
// segment matches, and (0, false) otherwise — the route then falls through to
// 404. The upper value it accepts (999999999) is one less than PageMax
// (1000000000 has 10 digits), the deliberate stricter boundary v11 applies to
// `art/:id/:page` only.
func ParsePageSegment(segment string) (int, bool) {
	n := len(segment)
	if n < 1 || n > 9 {
		return 0, false
	}
	if segment[0] < '1' || segment[0] > '9' {
		return 0, false
	}
	for i := 1; i < n; i++ {
		if segment[i] < '0' || segment[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.Atoi(segment)
	if err != nil {
		return 0, false
	}
	return v, true
}
