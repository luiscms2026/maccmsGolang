package rolepage

import (
	"sort"
	"strconv"
	"strings"
)

// pageQueryKeys is v11 RolePublicService::PAGE_QUERY_KEYS (lang is carried by
// the URL prefix). It is the single source for unknown-key validation and the
// canonical/list_query assembly.
func PageQueryKeys() []string { return append([]string(nil), pageQueryKeys...) }

var pageQueryKeys = []string{"vod_id", "rid", "level", "letter", "by", "order", "page", "per_page", "wd"}

var pagingKeys = map[string]bool{"page": true, "per_page": true}

var pageQueryKeySet = func() map[string]bool {
	m := make(map[string]bool, len(pageQueryKeys))
	for _, k := range pageQueryKeys {
		m[k] = true
	}
	return m
}()

const (
	pageMax            = 1_000_000_000
	listPerPageMax     = 100
	listPerPageDefault = 20
	maxINTerms         = 50
)

// listQuery is the normalized, validated role list query.
type listQuery struct {
	Page    int
	PerPage int
	By      string // "", "sort", "time", "time_add", "id", "hits", ..., "rnd"
	Sort    string // asc/desc

	VodID   *int32
	Level   *int32
	Letters []string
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

func parseListQuery(q rawValues) (listQuery, bool, error) {
	for k := range q {
		if !pageQueryKeySet[k] {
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

	lq := listQuery{Page: page, PerPage: perPage, Sort: sortValue(q, "order")}

	// vod_id (rid is the v10 alias; vod_id wins when both are present).
	if v, ok := q["vod_id"]; ok {
		n, err := strconv.ParseInt(v, 10, 32)
		if err == nil && n > 0 {
			x := int32(n)
			lq.VodID = &x
		}
	} else if v, ok := q["rid"]; ok {
		if n, err := strconv.ParseInt(v, 10, 32); err == nil && n > 0 {
			x := int32(n)
			lq.VodID = &x
		}
	}

	if v, ok := q["level"]; ok {
		if n, err := strconv.ParseInt(v, 10, 32); err == nil {
			x := int32(n)
			lq.Level = &x
		}
	}

	// by: "sort" or a ContentListOrder column; unknown -> "time".
	by := ""
	if v, ok := q["by"]; ok && v != "" {
		by = v
		if by != "sort" {
			by = byOrder(by)
		}
	}
	if by == "" && lq.VodID == nil {
		by = "time"
	}
	lq.By = by

	if v, ok := q["wd"]; ok {
		if wd := strings.Trim(v, phpTrimChars); wd != "" {
			lq.WD = &wd
		}
	}
	lq.Letters = parseLetter(q)

	// isShow: any non-paging key with a non-empty scalar value.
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

// byOrder maps the v11 `by` value to the role order key (ContentListOrder::order).
func byOrder(v string) string {
	switch v {
	case "rnd", "time", "time_add", "id", "hits", "hits_day", "hits_week",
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

func parseLetter(q rawValues) []string {
	v, ok := q["letter"]
	if !ok || v == "" {
		return nil
	}
	if len(v) >= 3 && v[0] == '0' && v[2] == '9' {
		out := make([]string, 10)
		for i := 0; i < 10; i++ {
			out[i] = strconv.Itoa(i)
		}
		return out
	}
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	seen := map[string]bool{}
	for _, p := range parts {
		p = strings.ToUpper(strings.TrimSpace(p))
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
		if len(out) >= maxINTerms {
			break
		}
	}
	return out
}

// listQueryMap builds the v11 listQuery map (whitelisted non-paging scalar
// params, key-sorted).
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
