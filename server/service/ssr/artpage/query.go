package artpage

import (
	"sort"
	"strconv"
	"strings"
)

// listQueryKeys is v11 ArtPublicService::ALLOWED_QUERY_KEYS minus `lang`
// (carried by the URL prefix). It is the single source for unknown-key
// validation and the filter normalization.
func PageQueryKeys() []string { return append([]string(nil), listQueryKeys...) }

var listQueryKeys = []string{
	"type_id", "letter", "class", "tag", "author", "level", "order", "page",
	"per_page", "wd", "sort", "ids", "tid", "name",
}

var listQueryKeySet = func() map[string]bool {
	m := make(map[string]bool, len(listQueryKeys))
	for _, k := range listQueryKeys {
		m[k] = true
	}
	return m
}()

// pageMax / listPerPageMax / listPerPageDefault mirror v11 Pagination bounds.
const (
	pageMax            = 1_000_000_000
	listPerPageMax     = 100
	listPerPageDefault = 20
	maxIDs             = 200
	maxINTerms         = 50
)

// listQuery is the normalized, validated article list query.
type listQuery struct {
	Page    int
	PerPage int
	Order   string
	Sort    string

	TypeID  *int32 // type_id OR type_id_1 match (explicit 0/negative -> 422)
	WD      *string
	Author  *string
	Class   *string
	Tag     *string
	Letters []string
	Levels  []int
	IDs     []int32
	Names   []string
	Tid     *int32 // same as type_id but via the v10 `tid` key
}

// rawValues folds map[string][]string into scalar values (first element).
type rawValues map[string]string

func newRawValues(q map[string][]string) rawValues {
	out := make(rawValues, len(q))
	for k, vs := range q {
		if len(vs) > 0 {
			out[k] = vs[0]
		}
	}
	return out
}

// parseListQuery validates and normalizes the article list query. An unknown
// key or an out-of-range value yields ErrValidationFailed (422). It mirrors
// v11 ArtPublicService::assertNoUnknownKeys + normalizeFilters.
func parseListQuery(q rawValues) (listQuery, error) {
	for k := range q {
		if !listQueryKeySet[k] {
			return listQuery{}, ErrValidationFailed
		}
	}

	page := intValue(q, "page", 1)
	if page < 1 || page > pageMax {
		return listQuery{}, ErrValidationFailed
	}
	perPage := intValue(q, "per_page", listPerPageDefault)
	if perPage < 1 || perPage > listPerPageMax {
		return listQuery{}, ErrValidationFailed
	}

	lq := listQuery{
		Page:    page,
		PerPage: perPage,
		Order:   orderValue(q, "order"),
		Sort:    sortValue(q, "sort"),
	}

	// type_id: explicit 0/negative is 422 (v11 7A P3), positive matches
	// type_id OR type_id_1.
	if v, ok := nonEmptyScalar(q, "type_id"); ok {
		n, err := strconv.ParseInt(v, 10, 32)
		if err != nil || n <= 0 {
			return listQuery{}, ErrValidationFailed
		}
		x := int32(n)
		lq.TypeID = &x
	}

	// tid (v10 name = type_id): a positive id also matches type_id OR type_id_1.
	if v, ok := nonEmptyScalar(q, "tid"); ok {
		n, err := strconv.ParseInt(v, 10, 32)
		if err == nil && n > 0 {
			x := int32(n)
			if lq.TypeID == nil {
				lq.TypeID = &x
			}
			lq.Tid = &x
		}
	}

	if v, ok := q["wd"]; ok {
		if wd := strings.Trim(v, phpTrimChars); wd != "" {
			lq.WD = &wd
		}
	}
	if v, ok := q["author"]; ok {
		lq.Author = &v
	}
	if v, ok := q["class"]; ok {
		lq.Class = &v
	}
	if v, ok := q["tag"]; ok {
		lq.Tag = &v
	}
	lq.Letters = parseLetter(q)
	lq.Levels = parseLevels(q)
	lq.IDs = parseIDs(q)
	lq.Names = parseCommaIN(q, "name")

	return lq, nil
}

// intValue mirrors v11 queryInt (PHP cast).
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

func nonEmptyScalar(q rawValues, key string) (string, bool) {
	v, ok := q[key]
	if !ok || v == "" {
		return "", false
	}
	return v, true
}

// orderValue maps the v11 order param to the article order column key,
// falling back to "time" (ContentListOrder::order).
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

func sortValue(q rawValues, key string) string {
	if v, ok := q[key]; ok && v == "asc" {
		return "asc"
	}
	return "desc"
}

// parseLetter mirrors ContentListFilters::common 'letter': "0-9" -> digits,
// otherwise comma-split uppercase terms.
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
	return out
}

func parseIDs(q rawValues) []int32 {
	v, ok := q["ids"]
	if !ok || v == "" || v == "all" {
		return nil
	}
	parts := strings.Split(v, ",")
	out := make([]int32, 0, len(parts))
	seen := map[int32]bool{}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		n, err := strconv.ParseInt(p, 10, 32)
		if err != nil || n == 0 {
			continue
		}
		u := int32(n)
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
	return out
}

func uppercase(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = strings.ToUpper(s)
	}
	return out
}

// queryString renders a sorted, RFC 1738-encoded query string from a map
// (used by the channel canonical assembly).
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
