package topicpage

import (
	"sort"
	"strconv"
	"strings"
)

// listQueryKeys is v11 TopicPublicService::ALLOWED_LIST_QUERY_KEYS minus lang.
func PageQueryKeys() []string { return append([]string(nil), listQueryKeys...) }

var listQueryKeys = []string{"order", "level", "page", "per_page", "wd"}

var listQueryKeySet = func() map[string]bool {
	m := make(map[string]bool, len(listQueryKeys))
	for _, k := range listQueryKeys {
		m[k] = true
	}
	return m
}()

const (
	pageMax            = 1_000_000_000
	listPerPageMax     = 100
	listPerPageDefault = 20
	detailLimitMax     = 50
	detailLimitDefault = 20
)

// listQuery is the normalized topic list query.
type listQuery struct {
	Page    int
	PerPage int
	Order   string // time/hits/hits_day/hits_week/hits_month/score
	Level   *int
	WD      *string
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

	lq := listQuery{Page: page, PerPage: perPage, Order: resolveOrder(q)}

	if v, ok := q["level"]; ok {
		n, err := strconv.Atoi(v)
		if err == nil {
			lq.Level = &n
		}
	}
	if v, ok := q["wd"]; ok {
		if wd := strings.Trim(v, phpTrimChars); wd != "" {
			lq.WD = &wd
		}
	}
	return lq, nil
}

// resolveOrder mirrors TopicPublicService::resolveOrder (desc-only, unknown ->
// "time").
func resolveOrder(q rawValues) string {
	v, ok := q["order"]
	if !ok {
		return "time"
	}
	switch v {
	case "time", "hits", "hits_day", "hits_week", "hits_month", "score":
		return v
	default:
		return "time"
	}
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

func listQueryMap(q rawValues) map[string]string {
	out := map[string]string{}
	for _, k := range listQueryKeys {
		if k == "page" || k == "per_page" {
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
