// Package publishgate implements the D05 site publish gate (发布门闸) and
// home/language routing slice: the three gate routes GET /site-publish/enter,
// GET /lang/switch and GET /site-publish/group/:id, the home routes GET / and
// GET /:lang (nine-language whitelist), and the public site info
// (GET /api/site, V10405).
//
// It mirrors v11 app/web/controller/Index.php (enter / switchLang /
// publishGroup / index), app/common/util/PublishGate.php and
// app/common/service/HomePageLanguageService.php:
//
//   - the group id regex is [a-z0-9_-]{1,32}; a malformed id is rejected at
//     route-match time and again in FindGroup, both 404, so it never reaches
//     a controller;
//   - home language resolution returns the active/default/enabled languages,
//     the canonical ("/" for the default language, "/{lang}" otherwise) and
//     exactly one alternate per enabled language, so a disabled language never
//     appears in the alternates (G01 反例：禁用语言不输出英语 alternate);
//   - the three gate routes are complete matches and never offer a :lang
//     variant (they are gate metadata, not content translations), and the
//     gate/group responses always carry the no-store headers;
//   - switchLang sets the content_lang cookie and 302-redirects to the
//     language-prefixed (or default-unprefixed) location, 404 for a disabled
//     target.
//
// The package is pure and self-contained: no database, cache, config store,
// HTTP server or third-party dependency is imported at compile time. Site and
// language state flow in as plain structs (SiteConfig, LanguageConfig), and
// the gate outcomes flow out as plain structs (Language, Verdict, Cookie), so
// the integrator can wire them to a GORM/ConfigService adapter and a gin route
// without this package depending on either.
package publishgate

import "errors"

// Error codes carried by this package. They match the v11 ErrorCode / HTTP
// status semantics so an HTTP adapter can map them 1:1.
const (
	CodeNotFound = "not_found"
)

// ErrNotFound is the single rejection this slice produces: a malformed or
// unknown group id, a disabled switchLang target, or a disabled/unknown home
// language prefix all map to a 404 in v11. The slice never fabricates content
// for a route that has no data, so 404 is the only semantic error.
var ErrNotFound = errors.New("publishgate: not_found")

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	if errors.Is(err, ErrNotFound) {
		return CodeNotFound
	}
	return ""
}

// contains reports whether s is an element of list.
func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// hasControlByte reports whether s contains a C0 control byte or DEL, the
// exact byte set v11 switchLang rejects in the `back` parameter
// (preg_match('/[\x00-\x1F\x7F]/')).
func hasControlByte(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7F {
			return true
		}
	}
	return false
}

// phpInt mirrors PHP's (int) cast over a query string for the narrow keys
// switchLang/IsFrontDoor read: it takes the longest leading run of an optional
// sign followed by ASCII digits and parses it, so "2" -> 2, "2abc" -> 2,
// "abc" -> 0 and "" -> 0. It is used only for the front-door page/ajax/filter
// gates and the five integer filter keys, never for an id or a bound.
func phpInt(s string) int {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
		i++
	}
	sign := 1
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		if s[i] == '-' {
			sign = -1
		}
		i++
	}
	start := i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == start {
		return 0
	}
	// strconv.Atoi on the digit run; overflow falls back to 0 (PHP casts an
	// overflowing digit run to a platform-dependent value, but these keys only
	// ever need "is it 0 or non-zero", so 0 is the safe degenerate result).
	var n int
	for ; start < i; start++ {
		n = n*10 + int(s[start]-'0')
		if n < 0 { // overflowed
			return 0
		}
	}
	return sign * n
}

// scalarQueryValue mirrors PHP $_GET scalar semantics for a repeated key: the
// last value wins. It reports whether the key was present at all (so callers
// can distinguish "absent" from "present but empty", exactly like PHP
// array_key_exists vs a null default).
func scalarQueryValue(q map[string][]string, key string) (string, bool) {
	vals, ok := q[key]
	if !ok || len(vals) == 0 {
		return "", false
	}
	return vals[len(vals)-1], true
}
