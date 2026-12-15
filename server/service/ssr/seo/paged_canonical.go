// Package seo holds the SSR SEO primitives. This file contains the minimal
// pagination-canonical slice (D05) that mirrors v11's
// app/common/util/PagedCanonical. It is a pure, stateless helper with no
// database, cache or HTTP dependency, so it is safe to reuse from both the
// server-side page context and the SSR rendering pipeline. It deliberately
// does not wire into any admin interface or shared service registry.
package seo

import (
	"math"
	"strconv"
	"strings"
)

// PagedCanonical mirrors v11 PagedCanonical::of($path, $page):
//
//   - a numeric page greater than 1 yields "path?page=N" (or "path&page=N"
//     when path already carries a query string), so page 2+ points at itself;
//   - page 1, below 1, missing or non-numeric returns path unchanged (the
//     first page never carries a page parameter);
//   - only the page parameter is ever added. Filter parameters (region, year,
//     order, ...) are stripped by the caller before this is invoked; v11's
//     SeoMetaService/ResolvesPageContext pass a bare content path here.
func PagedCanonical(path string, page any) string {
	n := pageNumber(page)
	if n <= 1 {
		return path
	}
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	return path + sep + "page=" + strconv.Itoa(n)
}

// pageNumber reproduces PHP's `is_numeric($page) ? (int)$page : 1` for the
// input shapes a page value can take: integers, whole or fractional floats,
// and numeric strings. Anything else — nil, empty, non-numeric strings, bools,
// maps, slices — is treated as the default page 1.
func pageNumber(page any) int {
	switch v := page.(type) {
	case int:
		return v
	case int8:
		return int(v)
	case int16:
		return int(v)
	case int32:
		return int(v)
	case int64:
		return int(v)
	case uint:
		return int(v)
	case uint8:
		return int(v)
	case uint16:
		return int(v)
	case uint32:
		return int(v)
	case uint64:
		return int(v)
	case float32:
		return floatToInt(float64(v))
	case float64:
		return floatToInt(v)
	case string:
		return parseNumericString(v)
	default:
		return 1
	}
}

func floatToInt(f float64) int {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	maxInt := int(^uint(0) >> 1)
	minInt := -maxInt - 1
	if f >= float64(maxInt) {
		return maxInt
	}
	if f <= float64(minInt) {
		return minInt
	}
	return int(f)
}

// parseNumericString mirrors PHP's numeric-string handling for page values: an
// optional sign, integer digits and an optional fraction/exponent are
// accepted; the result is truncated toward zero, matching PHP's (int) cast.
// Non-numeric strings fall back to the default page 1.
//
// It deliberately validates PHP's numeric-string grammar instead of delegating
// directly to strconv.ParseFloat: Go accepts hex floats (0x1p2), underscores
// (1_0) and Unicode whitespace, all of which PHP is_numeric() rejects.
func parseNumericString(s string) int {
	s = strings.Trim(s, " \t\n\r\v\f")
	if !isPHPNumericString(s) {
		return 1
	}
	if !strings.ContainsAny(s, ".eE") {
		i, err := strconv.ParseInt(s, 10, 64)
		if err == nil {
			return int(i)
		}
		maxInt := int(^uint(0) >> 1)
		minInt := -maxInt - 1
		if i > 0 {
			return maxInt
		}
		return minInt
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		// Overflow to infinity: PHP casts that to 0 (<= 1, so no page is added).
		return 0
	}
	return floatToInt(f)
}

func isPHPNumericString(s string) bool {
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	digits := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		digits++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			digits++
		}
	}
	if digits == 0 {
		return false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		expDigits := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			expDigits++
		}
		if expDigits == 0 {
			return false
		}
	}
	return i == len(s)
}
