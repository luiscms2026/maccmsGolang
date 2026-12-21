package actorpage

import (
	"sort"
	"strconv"
	"strings"
)

// pageQueryKeys is v11 ActorPublicService::PAGE_QUERY_KEYS — the exact set of
// list query keys the actor list page accepts (lang is carried by the URL
// prefix, never a query key here). It is the single source for unknown-key
// validation, the canonical/list_query assembly and the show-request
// detection, mirroring issue #809.
var pageQueryKeys = []string{
	"type_id", "letter", "class", "tag", "level", "order", "page",
	"per_page", "wd", "sex", "sort", "ids", "area", "blood", "starsign",
}

// pagingKeys is the subset excluded from list_query/canonical (v11
// listQuery(..., withPaging=false)).
var pagingKeys = map[string]bool{"page": true, "per_page": true}

var pageQueryKeySet = func() map[string]bool {
	m := make(map[string]bool, len(pageQueryKeys))
	for _, k := range pageQueryKeys {
		m[k] = true
	}
	return m
}()

// pageMax mirrors v11 Pagination::PAGE_MAX (1e9).
const pageMax = 1_000_000_000

// listPerPageMax / listPerPageDefault mirror v11 ActorPublicListValidate
// between:1,100 and the default 20.
const (
	listPerPageMax     = 100
	listPerPageDefault = 20
)

// maxINTerms / maxIDs mirror v11 ContentListFilters defensive caps.
const (
	maxINTerms = 50
	maxIDs     = 200
)

// listQuery is the normalized, validated actor list query. It is the result of
// v11 ActorPublicService::normalizeFilters + queryInt, reduced to the fields
// this slice's GORM projection needs.
type listQuery struct {
	Page    int
	PerPage int
	Order   string // "time"/"time_add"/"id"/"hits"/.../ "rnd"
	Sort    string // "asc"/"desc"

	TypeID    *uint16 // type_id OR type_id_1 match
	WD        *string // keyword over name/en (substring, literal %/_)
	Sex       *string // exact sex char
	Class     *string // content_class class name (EXISTS)
	Tag       *string // content_tag tag name (EXISTS)
	Letters   []string
	Levels    []int
	IDs       []uint32 // explicit id set (nil = no filter, empty = no match)
	Areas     []string
	Bloods    []string
	Starsigns []string
}

// rawValues is the request query surface: a map of key -> first scalar value.
// The adapter passes resolve.Request.Query (map[string][]string); this
// constructor keeps only the first value of each key, matching v11's scalar
// (string)$query[$key] reads.
type rawValues map[string]string

// newRawValues folds map[string][]string into scalar values (first element).
func newRawValues(q map[string][]string) rawValues {
	out := make(rawValues, len(q))
	for k, vs := range q {
		if len(vs) > 0 {
			out[k] = vs[0]
		}
	}
	return out
}

// parseListQuery validates and normalizes the actor list query, mirroring
// ActorPublicService::assertNoUnknownKeys + normalizeFilters + queryInt. An
// unknown key or an out-of-range value yields ErrValidationFailed (422). It
// also reports isShow — whether the request carries a non-paging filter
// parameter (v11 isShowRequest), which drives the show verification wall.
func parseListQuery(q rawValues) (lq listQuery, isShow bool, err error) {
	for k := range q {
		if !pageQueryKeySet[k] {
			return listQuery{}, false, ErrValidationFailed
		}
	}

	// page / per_page are v11 queryInt (unchecked cast), but the validate
	// layer already bounds them: page 1..1e9, per_page 1..100.
	page := intValue(q, "page", 1)
	if page < 1 || page > pageMax {
		return listQuery{}, false, ErrValidationFailed
	}
	perPage := intValue(q, "per_page", listPerPageDefault)
	if perPage < 1 || perPage > listPerPageMax {
		return listQuery{}, false, ErrValidationFailed
	}

	order := orderValue(q, "order")
	sortDir := sortValue(q, "sort")

	lq = listQuery{
		Page:    page,
		PerPage: perPage,
		Order:   order,
		Sort:    sortDir,
	}

	// type_id (v11 normalizeFilters: (int) value).
	if v, ok := nonEmptyScalar(q, "type_id"); ok {
		n, convErr := strconv.ParseUint(v, 10, 16)
		if convErr != nil {
			return listQuery{}, false, ErrValidationFailed
		}
		if n > 0 {
			u := uint16(n)
			lq.TypeID = &u
		}
	}

	// wd: trimmed, only when non-empty after trim.
	if v, ok := q["wd"]; ok {
		if wd := strings.Trim(v, phpTrimChars); wd != "" {
			lq.WD = &wd
		}
	}

	if v, ok := q["sex"]; ok {
		lq.Sex = &v
	}
	if v, ok := q["class"]; ok {
		lq.Class = &v
	}
	if v, ok := q["tag"]; ok {
		lq.Tag = &v
	}

	// letter: v10 comma IN, "0-9" -> 0..9, otherwise uppercase terms.
	lq.Letters = parseLetter(q)
	// level: "all" -> 1..9, otherwise int IN terms (deduped).
	lq.Levels = parseLevels(q)
	// ids: comma-separated positive ids (all/empty -> nil; no valid -> empty).
	lq.IDs = parseIDs(q)
	// area / blood / starsign: comma IN.
	lq.Areas = parseCommaIN(q, "area")
	lq.Bloods = parseCommaIN(q, "blood")
	lq.Starsigns = parseCommaIN(q, "starsign")

	// show detection (v11 isShowRequest): any non-paging key with a non-empty
	// scalar value.
	isShow = false
	for _, k := range pageQueryKeys {
		if pagingKeys[k] {
			continue
		}
		if v, ok := q[k]; ok && v != "" {
			isShow = true
			break
		}
	}

	return lq, isShow, nil
}

// listQueryMap builds the v11 listQuery(map) — the whitelisted, non-paging,
// scalar, non-empty query params in key-sorted order. It is the canonical
// query-string source and the filter/pager link carrier.
func listQueryMap(q rawValues) map[string]string {
	out := make(map[string]string)
	for _, k := range pageQueryKeys {
		if pagingKeys[k] {
			continue
		}
		if v, ok := q[k]; ok && v != "" {
			out[k] = v
		}
	}
	return out
}

// queryString renders the listQueryMap as a sorted, url-encoded query string
// (v11 http_build_query over ksort'ed listQuery). Returns "" when empty.
func queryString(m map[string]string) string {
	if len(m) == 0 {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(urlQueryEscape(m[k]))
	}
	return b.String()
}

// urlQueryEscape mirrors PHP http_build_query's default RFC 1738 encoding
// (application/x-www-form-urlencoded): alphanumerics and `-_.` stay literal,
// space becomes '+', everything else (including '~') is percent-encoded
// uppercase. This keeps the list-page canonical byte-faithful to v11.
func urlQueryEscape(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
			c == '-', c == '_', c == '.':
			b.WriteByte(c)
		case c == ' ':
			b.WriteByte('+')
		default:
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0xf])
		}
	}
	return b.String()
}

// orderValue maps the v11 order param to the actor order column key, falling
// back to "time" for unknown values (ContentListOrder::order). duration/
// episodes are vod-only and fall back to time for actor, matching v11
// ContentListOrder::apply's non-vod branch.
func orderValue(q rawValues, key string) string {
	v, ok := q[key]
	if !ok || v == "" {
		return "time"
	}
	switch v {
	case "rnd":
		return "rnd"
	case "time", "time_add", "id", "hits", "hits_day", "hits_week",
		"hits_month", "score", "up", "down", "level":
		return v
	default:
		return "time"
	}
}

// sortValue mirrors ContentListOrder::sort: only "asc" is honoured, anything
// else (including "desc" and empty) is "desc".
func sortValue(q rawValues, key string) string {
	if v, ok := q[key]; ok && v == "asc" {
		return "asc"
	}
	return "desc"
}

// intValue mirrors v11 queryInt (PHP cast): absent -> default, otherwise the
// integer value of the first scalar.
func intValue(q rawValues, key string, def int) int {
	v, ok := q[key]
	if !ok {
		return def
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return def
	}
	return n
}

// nonEmptyScalar reports whether key is present with a non-empty scalar value
// (v11 stringFilterValue semantics).
func nonEmptyScalar(q rawValues, key string) (string, bool) {
	v, ok := q[key]
	if !ok || v == "" {
		return "", false
	}
	return v, true
}

// parseLetter mirrors v11 ContentListFilters::common 'letter': "0-9" (first
// char '0', third '9') -> digits 0..9, otherwise comma-split uppercase terms.
func parseLetter(q rawValues) []string {
	v, ok := nonEmptyScalar(q, "letter")
	if !ok {
		return nil
	}
	if len(v) >= 3 && v[0] == '0' && v[2] == '9' {
		out := make([]string, 10)
		for i := 0; i < 10; i++ {
			out[i] = strconv.Itoa(i)
		}
		return out
	}
	return uppercase(parseCommaIN(q, "letter"))
}

// parseLevels mirrors v11 ContentListFilters::common 'level': "all" -> 1..9,
// otherwise comma-split integer terms, deduped, order preserved.
func parseLevels(q rawValues) []int {
	v, ok := nonEmptyScalar(q, "level")
	if !ok {
		return nil
	}
	if v == "all" {
		out := make([]int, 9)
		for i := range out {
			out[i] = i + 1
		}
		return out
	}
	terms := strings.Split(v, ",")
	out := make([]int, 0, len(terms))
	seen := map[int]bool{}
	for _, t := range terms {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		n, err := strconv.Atoi(t)
		if err != nil || n < 0 || n > 9 {
			continue
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// parseIDs mirrors v11 ContentListFilters::ids: comma-separated positive ids,
// "all"/empty -> nil, no valid id -> empty slice (matches nothing).
func parseIDs(q rawValues) []uint32 {
	v, ok := q["ids"]
	if !ok || v == "" || v == "all" {
		return nil
	}
	parts := strings.Split(v, ",")
	out := make([]uint32, 0, len(parts))
	seen := map[uint32]bool{}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		n, err := strconv.ParseUint(p, 10, 32)
		if err != nil || n == 0 {
			continue
		}
		u := uint32(n)
		if !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
		if len(out) >= maxIDs {
			break
		}
	}
	return out
}

// parseCommaIN mirrors v11 ContentListFilters::inTerms: comma-split, trimmed,
// de-duplicated terms, capped at maxINTerms.
func parseCommaIN(q rawValues, key string) []string {
	v, ok := nonEmptyScalar(q, key)
	if !ok {
		return nil
	}
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	seen := map[string]bool{}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
		if len(out) >= maxINTerms {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func uppercase(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = strings.ToUpper(s)
	}
	return out
}
