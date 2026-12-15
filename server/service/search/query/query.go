// Package query implements the D04 search parameter-validation slice for
// `GET /api/search`: the top-level key whitelist, the `module` allow-list and
// its `all` expansion, the `page`/`per_page` pagination bounds, and the `wd`
// keyword normalization (trim, empty rejection, max-length truncation).
//
// It mirrors v11 SearchListValidate
// (app/common/validate/SearchListValidate.php) plus SearchService::search's
// assertNoUnknownKeys / assertKeyword / resolveModules / queryInt
// (app/common/service/SearchService.php:291-303) and
// Pagination::assertPageWithinMax (app/common/validate/Pagination.php). The
// v11 controller validates `module`/`page`/`per_page` first and then the
// service re-checks `page` for the web path that skips the validate layer; this
// Go slice owns all of those rules in one place so the SSR and API callers
// share a single validation owner.
//
// The package is self-contained and pure: it turns a raw query-parameter map
// into a validated, normalized List with no database, cache or network access.
// Every rejection maps to the single machine code `validation_failed`, the same
// code v11 uses here. The `search.enabled` (403 search_disabled) and
// `search.verify` (403 search_verification_required) switches are separate
// concerns and are intentionally out of scope for this slice.
package query

import (
	"errors"
	"strconv"
	"strings"
)

// CodeValidationFailed is the 422 machine code for every rejection in this
// slice (v11 ErrorCode::ValidationFailed).
const CodeValidationFailed = "validation_failed"

// Defaults and bounds mirroring v11 SearchService / Pagination constants.
const (
	// DefaultKeywordMaxLength is search.max_length's fallback
	// (v11 SearchService::MAX_KEYWORD_LENGTH).
	DefaultKeywordMaxLength = 50

	// PageMax is the `page` upper bound (v11 Pagination::PAGE_MAX, issue #1249:
	// kept small enough that (page-1)*per_page cannot overflow on the wire).
	PageMax = 1000000000

	// PageDefault is the `page` default when the key is absent
	// (SearchService::queryInt).
	PageDefault = 1

	// PerPageDefault is the `per_page` default when the key is absent.
	PerPageDefault = 20

	// PerPageMax is the `per_page` upper bound (SearchListValidate `between:1,100`).
	PerPageMax = 100
)

// Modules is the ordered list of content modules reachable through the search
// fallback path (v11 SearchService::MODULES). `module=all` expands to exactly
// this list, in this order, which also fixes the `module=all` UNION ordering.
// Treat it as read-only.
var Modules = []string{"vod", "art", "manga", "topic", "actor", "role", "website"}

// listAllowedKeys are the only top-level keys accepted by `GET /api/search`
// (v11 SearchService::ALLOWED_LIST_KEYS). The `lang` key is accepted but not
// validated here: v11 ignores it in favour of the route/locale-selected
// language, so it is carried through verbatim.
var listAllowedKeys = map[string]bool{
	"wd": true, "module": true, "page": true, "per_page": true, "lang": true,
}

// moduleAllowlist is the set of valid `module` values (v11 SearchListValidate's
// `in:all,vod,art,manga,topic,actor,role,website` rule).
var moduleAllowlist = map[string]bool{
	"all": true, "vod": true, "art": true, "manga": true,
	"topic": true, "actor": true, "role": true, "website": true,
}

// phpTrimChars is PHP trim()'s default character list (space, \t, \n, \r, NUL,
// vertical tab), used by SearchService::normalizeKeyword. It is deliberately
// narrower than Unicode whitespace to match PHP exactly.
const phpTrimChars = " \t\n\r\x00\x0B"

// ErrValidationFailed is the sentinel error for every rejection in this slice.
var ErrValidationFailed = errors.New("query: validation_failed")

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	if errors.Is(err, ErrValidationFailed) {
		return CodeValidationFailed
	}
	return ""
}

// ListOptions carries the search configuration this slice needs. The zero value
// uses every v11 default.
type ListOptions struct {
	// MaxKeywordLength is search.max_length. Values < 1 fall back to
	// DefaultKeywordMaxLength (matching SearchService::assertKeyword).
	MaxKeywordLength int
}

// List is the normalized `GET /api/search` query.
type List struct {
	// Wd is the trimmed keyword, truncated to MaxKeywordLength runes.
	Wd string
	// Modules is the resolved module list: "all" (or an absent module) expands
	// to all of Modules, otherwise it is a single-element list.
	Modules []string
	// Page is the validated 1-based page number (>= 1, <= PageMax).
	Page int
	// PerPage is the validated page size (>= 1, <= PerPageMax).
	PerPage int
	// Lang is passed through unvalidated; the caller resolves the effective
	// language from the route/locale.
	Lang string
}

// NormalizeList validates and normalizes the raw `GET /api/search` query
// parameters. raw maps query keys to their single string values; keys outside
// the whitelist and any invalid `module`/`page`/`per_page`/`wd` value return
// ErrValidationFailed with no partial result.
func NormalizeList(raw map[string]string, opts ListOptions) (List, error) {
	if err := assertNoUnknownKeys(raw); err != nil {
		return List{}, err
	}

	wd, err := normalizeKeyword(raw["wd"], opts.MaxKeywordLength)
	if err != nil {
		return List{}, err
	}

	module, moduleSet := raw["module"]
	modules, err := resolveModule(module, moduleSet)
	if err != nil {
		return List{}, err
	}

	pageRaw, pageSet := raw["page"]
	page, err := intParam(pageRaw, pageSet, PageDefault, 1, PageMax)
	if err != nil {
		return List{}, err
	}

	perRaw, perSet := raw["per_page"]
	perPage, err := intParam(perRaw, perSet, PerPageDefault, 1, PerPageMax)
	if err != nil {
		return List{}, err
	}

	return List{
		Wd:      wd,
		Modules: modules,
		Page:    page,
		PerPage: perPage,
		Lang:    raw["lang"],
	}, nil
}

// assertNoUnknownKeys mirrors SearchService::assertNoUnknownKeys: any top-level
// key outside the whitelist is rejected with validation_failed.
func assertNoUnknownKeys(raw map[string]string) error {
	for k := range raw {
		if !listAllowedKeys[k] {
			return ErrValidationFailed
		}
	}
	return nil
}

// normalizeKeyword mirrors SearchService::assertKeyword's visible contract:
// trim, reject the empty keyword, then truncate to maxLength runes (PHP
// mb_substr). v11's extra search_len pre-truncation inside normalizeKeyword is
// not modeled separately because it defaults to the same 50 and is folded into
// the single max_length documented by the domain spec.
func normalizeKeyword(raw string, maxLength int) (string, error) {
	wd := strings.Trim(raw, phpTrimChars)
	if wd == "" {
		return "", ErrValidationFailed
	}
	limit := maxLength
	if limit < 1 {
		limit = DefaultKeywordMaxLength
	}
	return truncateRunes(wd, limit), nil
}

// resolveModule mirrors SearchService::resolveModules plus the
// SearchListValidate `in:` rule that runs before it in v11: an absent module
// means "all"; a present value outside the allow-list (including the empty
// string) is rejected with validation_failed instead of being silently treated
// as "all" or as a concrete module.
func resolveModule(module string, present bool) ([]string, error) {
	if !present {
		return copyModules(), nil
	}
	if !moduleAllowlist[module] {
		return nil, ErrValidationFailed
	}
	if module == "all" {
		return copyModules(), nil
	}
	return []string{module}, nil
}

// copyModules returns a defensive copy of the package-level Modules slice so
// callers cannot mutate the shared ordering.
func copyModules() []string {
	out := make([]string, len(Modules))
	copy(out, Modules)
	return out
}

// intParam parses a single query integer with v11 Pagination semantics: an
// absent key yields the default, a present key must be a native integer within
// [min, max] (an empty present value is therefore rejected, matching the
// "must be integer" contract). Go parses strictly (strconv.Atoi); PHP's loose
// is_numeric coercion of "1.5"/"1e2" and its empty-string → 0 cast are typing
// artifacts this slice does not reproduce.
func intParam(raw string, present bool, def, min, max int) (int, error) {
	if !present {
		return def, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < min || v > max {
		return 0, ErrValidationFailed
	}
	return v, nil
}

// truncateRunes truncates s to at most n Unicode code points (PHP mb_substr's
// character counting).
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
