package websitepage

import (
	"sort"
	"strconv"
	"strings"
)

// listQueryKeys is v11 WebsitePublicService::ALLOWED_QUERY_KEYS minus `lang`
// (the URL prefix). It drives unknown-key validation and filtering.
func PageQueryKeys() []string { return append([]string(nil), listQueryKeys...) }

var listQueryKeys = []string{
	"type_id", "letter", "class", "tag", "level", "order", "page", "per_page",
	"wd", "sort", "ids", "area", "website_lang", "name",
}

// pageQueryKeys is the controller's LIST_QUERY_KEYS subset used for the
// canonical/list_query assembly and the show-request detection (v11 Website
// controller's hard-coded subset).
var pageQueryKeys = []string{"type_id", "letter", "class", "tag", "level", "order", "page", "per_page"}

var listQueryKeySet = func() map[string]bool {
	m := make(map[string]bool, len(listQueryKeys))
	for _, k := range listQueryKeys {
		m[k] = true
	}
	return m
}()

var pagingKeys = map[string]bool{"page": true, "per_page": true}

const (
	pageMax            = 1_000_000_000
	listPerPageMax     = 100
	listPerPageDefault = 20
	maxIDs             = 200
	maxINTerms         = 50
)

// listQuery is the normalized website list query.
type listQuery struct {
	Page    int
	PerPage int
	Order   string
	Sort    string

	TypeID  *int32
	WD      *string
	Class   *string
	Tag     *string
	Letters []string
	Levels  []int
	IDs     []int32
	Areas   []string
	Langs   []string
	Names   []string
}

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

func parseListQuery(q rawValues) (listQuery, bool, error) {
	for k := range q {
		if !listQueryKeySet[k] {
			return listQuery{}, false, ErrValidationFailed
		}
	}
	page := intValue(q, "page", 1)
	if page < 1 || page > pageMax {
		return listQuery{}, false, ErrValidationFailed
	}
	perPage := intValue(q, "per_page", listPerPageDefault)
	if perPage < 1 || perPage > listPerPageMax {
		return listQuery{}, false, ErrValidationFailed
	}

	lq := listQuery{Page: page, PerPage: perPage, Order: orderValue(q, "order"), Sort: sortValue(q, "sort")}

	if v, ok := nonEmptyScalar(q, "type_id"); ok {
		n, err := strconv.ParseInt(v, 10, 32)
		if err != nil || n <= 0 {
			return listQuery{}, false, ErrValidationFailed
		}
		x := int32(n)
		lq.TypeID = &x
	}
	if v, ok := q["wd"]; ok {
		if wd := strings.Trim(v, phpTrimChars); wd != "" {
			lq.WD = &wd
		}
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
	lq.Areas = parseCommaIN(q, "area")
	lq.Langs = parseCommaIN(q, "website_lang")
	lq.Names = parseCommaIN(q, "name")

	// isShow uses the controller's 8-key subset.
	isShow := false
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
	parts := strings.Split(v, ",")
	out := make([]int, 0, len(parts))
	seen := map[int]bool{}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		n, err := strconv.Atoi(p)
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

// listQueryMap builds the v11 listQuery map from the controller's 8-key subset
// (non-paging, scalar, non-empty).
func listQueryMap(q rawValues) map[string]string {
	out := map[string]string{}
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
