package public

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

// allowedQueryKeys mirrors v11 VodPublicService::ALLOWED_QUERY_KEYS
// (app/common/service/VodPublicService.php): the exact set of top-level query
// keys `GET /api/vods` accepts. A key outside this set fails with
// ErrValidationFailed (422), per the 2D2 "未知参数 422" rule. `page`/
// `per_page`/`lang` are consumed by List, not filter fields; `order`/`sort`
// are validated here and carried on Filter.
var allowedQueryKeys = map[string]bool{
	"type_id": true, "area": true, "vod_lang": true, "year": true,
	"state": true, "version": true, "letter": true, "class": true,
	"tag": true, "level": true, "order": true, "page": true,
	"per_page": true, "lang": true, "plot": true, "wd": true,
	"actor": true, "director": true, "sort": true,
	"ids": true, "tid": true, "isend": true, "name": true,
}

// orderColumns mirrors the `GET /api/vods` order whitelist
// (VodPublicListValidate::rule.order). duration/episodes are the web page list
// computed orders (ContentListOrder::VOD_PAGE_COMPUTED) and are not accepted
// here. rnd is accepted but its random window is deferred (see doc.go).
var orderColumns = map[string]bool{
	"time": true, "time_add": true, "id": true, "hits": true,
	"hits_day": true, "hits_week": true, "hits_month": true, "score": true,
	"up": true, "down": true, "level": true, "rnd": true,
}

// Filter is the validated public list filter (v11 normalizeFilters output). It
// is a pure value object: NewFilter builds it from the raw query map and
// enforces the whitelist plus the shape validation (VodPublicListValidate), so
// the service never sees an unknown key or a malformed value.
//
// class/tag are accepted (they are whitelisted) but their cross-table
// application needs the D03 taxonomy tables (content_class/class, content_tag/
// tag) and is deferred — see doc.go.
type Filter struct {
	TypeID   *uint16  // type_id (matches type_id OR type_id_1), >0 required
	Area     []string // comma-IN over vod.area
	VodLang  []string // comma-IN over vod.lang
	State    []string // comma-IN over vod.state
	Version  []string // comma-IN over vod.version
	Letter   []string // comma-IN, uppercase; "0-9" expands to digits 0..9
	Level    []int    // comma-IN; "all" expands to 1..9
	YearMin  *uint16  // exact (min==max) or range lower bound
	YearMax  *uint16  // range upper bound (nil when exact is unset)
	Plot     *uint8   // 0/1 -> vod.has_plot
	Wd       *string  // keyword over name/sub/actor (single value)
	Actor    []string // vod_person role 1 name LIKE terms
	Director []string // vod_person role 2 name LIKE terms
	Class    *string  // deferred (D03 taxonomy)
	Tag      *string  // deferred (D03 taxonomy)

	IDs    []uint32 // comma-IN; "all"/empty -> no filter; no valid id -> empty result
	IDsSet bool     // true when ids was present and produced a filter
	Tid    []uint32 // type_id = tid OR type_id_1 = tid (single or comma multi)
	IsEnd  *uint8   // vod.is_end 0/1
	Name   []string // LIKE terms over vod.name

	Order string // whitelisted order column, default "time"
	Sort  string // "asc" or "desc" (default "desc")
}

// yearRange matches v11 v10_year "YYYY-YYYY" (any single non-digit separator).
var yearRange = regexp.MustCompile(`^(\d{4})\D(\d{4})$`)

// signedInteger matches the v10_year integer alternative (`-?\d+`).
var signedInteger = regexp.MustCompile(`^-?\d+$`)

// NewFilter validates and builds a Filter from raw (the GET query params, all
// string values, as the PHP `$request->get()` would deliver). It enforces:
//
//   - unknown top-level keys fail 422 (the whitelist);
//   - the shape rules of VodPublicListValidate fail 422 (type_id>0, letter/
//     level/year/tid regex, order/sort enum);
//   - the v10 "ignore" behaviours are preserved: area/vod_lang/state/version/
//     letter/level/year treat empty/'0'/non-scalar as "not passed", plot only
//     takes '0'/'1' (anything else is ignored), ids only takes a comma list of
//     digits.
//
// page/per_page/lang are not filter fields: they are accepted by the whitelist
// but left to List (which owns pagination and the UI language).
func NewFilter(raw map[string]any) (Filter, error) {
	for k := range raw {
		if !allowedQueryKeys[k] {
			return Filter{}, ErrValidationFailed
		}
	}

	f := Filter{Order: "time", Sort: "desc"}
	var err error

	if f.TypeID, err = positiveUint16(raw, "type_id"); err != nil {
		return Filter{}, err
	}
	if f.YearMin, f.YearMax, err = yearFilter(raw); err != nil {
		return Filter{}, err
	}
	if f.Letter, err = letterFilter(raw); err != nil {
		return Filter{}, err
	}
	if f.Level, err = levelFilter(raw); err != nil {
		return Filter{}, err
	}
	if f.Tid, err = tidFilter(raw); err != nil {
		return Filter{}, err
	}
	if f.Order, err = orderFilter(raw); err != nil {
		return Filter{}, err
	}
	if f.Sort, err = sortFilter(raw); err != nil {
		return Filter{}, err
	}

	f.Area = inTerms(raw, "area", 50)
	f.VodLang = inTerms(raw, "vod_lang", 50)
	f.State = inTerms(raw, "state", 50)
	f.Version = inTerms(raw, "version", 50)

	f.Plot = plotFilter(raw)
	f.Wd = keyword(raw, "wd")
	f.Actor = inTerms(raw, "actor", 10)
	f.Director = inTerms(raw, "director", 10)
	f.Name = inTerms(raw, "name", 10)
	f.Class = keyword(raw, "class")
	f.Tag = keyword(raw, "tag")

	f.IDs, f.IDsSet = idsFilter(raw)
	f.IsEnd = isendFilter(raw)

	return f, nil
}

// positiveUint16 reads type_id: absent -> nil; otherwise a strict integer >0
// (v11 VodPublicListValidate type_id integer|gt:0, plus the phase-7A P3 rule
// that 0/negative must fail 422 rather than be silently ignored).
func positiveUint16(raw map[string]any, key string) (*uint16, error) {
	v, ok := raw[key]
	if !ok {
		return nil, nil
	}
	n, ok := strictInt(v)
	if !ok || n <= 0 || n > 65535 {
		return nil, ErrValidationFailed
	}
	out := uint16(n)
	return &out, nil
}

// yearFilter mirrors v11 v10_year + ContentListFilters::common: absent/empty/'0'
// -> no filter; a 4-digit integer -> exact year; "YYYY-YYYY" (or any single
// separator) -> a BETWEEN range (lower/upper swapped if reversed); anything
// else fails 422.
func yearFilter(raw map[string]any) (*uint16, *uint16, error) {
	s, present := v10NonEmpty(raw, "year")
	if !present {
		return nil, nil, nil
	}
	if m := yearRange.FindStringSubmatch(s); m != nil {
		from, _ := strconv.Atoi(m[1])
		to, _ := strconv.Atoi(m[2])
		if from > to {
			from, to = to, from
		}
		f := uint16(from)
		t := uint16(to)
		return &f, &t, nil
	}
	if !signedInteger.MatchString(s) {
		return nil, nil, ErrValidationFailed
	}
	if len(s) != 4 {
		// v10: a non-4-digit integer year is not filtered (ContentListFilters
		// only acts on strlen==4 or strlen==9).
		return nil, nil, nil
	}
	n, _ := strconv.Atoi(s)
	out := uint16(n)
	return &out, &out, nil
}

// letterFilter mirrors v11 v10_letter + ContentListFilters::common: absent/
// empty/'0' -> no filter; "0-9"/"0,9"/"0~9" -> digits 0..9; otherwise comma-IN
// single A-Za-z0-9 characters, uppercased.
func letterFilter(raw map[string]any) ([]string, error) {
	s, present := v10NonEmpty(raw, "letter")
	if !present {
		return nil, nil
	}
	if (s[0] == '0' && len(s) >= 3 && s[2] == '9') || s == "0-9" || s == "0,9" || s == "0~9" {
		out := make([]string, 10)
		for i := 0; i < 10; i++ {
			out[i] = strconv.Itoa(i)
		}
		return out, nil
	}
	terms := strings.Split(s, ",")
	if len(terms) > 50 {
		return nil, ErrValidationFailed
	}
	out := make([]string, 0, len(terms))
	for _, t := range terms {
		if len(t) != 1 || !isAlnum(t[0]) {
			return nil, ErrValidationFailed
		}
		out = append(out, strings.ToUpper(t))
	}
	return out, nil
}

// levelFilter mirrors v11 v10_level + ContentListFilters::common: absent/empty/
// '0' -> no filter; "all" -> 1..9; otherwise comma-IN of digits 0..9.
func levelFilter(raw map[string]any) ([]int, error) {
	s, present := v10NonEmpty(raw, "level")
	if !present {
		return nil, nil
	}
	if s == "all" {
		out := make([]int, 9)
		for i := 0; i < 9; i++ {
			out[i] = i + 1
		}
		return out, nil
	}
	terms := strings.Split(s, ",")
	if len(terms) > 10 {
		return nil, ErrValidationFailed
	}
	out := make([]int, 0, len(terms))
	for _, t := range terms {
		if len(t) != 1 || t[0] < '0' || t[0] > '9' {
			return nil, ErrValidationFailed
		}
		out = append(out, int(t[0]-'0'))
	}
	return out, nil
}

// tidFilter mirrors v11 v10_tid + ContentListFilters::tids: absent/empty/'0' ->
// no filter; otherwise a comma list of positive integers (max 100).
func tidFilter(raw map[string]any) ([]uint32, error) {
	s, present := nonEmptyString(raw, "tid")
	if !present {
		return nil, nil
	}
	if !regexp.MustCompile(`^\d+(?:,\d+){0,99}$`).MatchString(s) {
		return nil, ErrValidationFailed
	}
	seen := map[uint32]bool{}
	out := []uint32{}
	for _, part := range strings.Split(s, ",") {
		n, _ := strconv.ParseUint(part, 10, 32)
		id := uint32(n)
		if id > 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}

// orderFilter mirrors VodPublicListValidate::rule.order (plus the ContentListOrder
// default): invalid values fail 422.
func orderFilter(raw map[string]any) (string, error) {
	s, present := nonEmptyString(raw, "order")
	if !present {
		return "time", nil
	}
	if !orderColumns[s] {
		return "", ErrValidationFailed
	}
	return s, nil
}

// sortFilter mirrors VodPublicListValidate::rule.sort: asc/desc only.
func sortFilter(raw map[string]any) (string, error) {
	s, present := nonEmptyString(raw, "sort")
	if !present {
		return "desc", nil
	}
	if s != "asc" && s != "desc" {
		return "", ErrValidationFailed
	}
	return s, nil
}

// plotFilter mirrors v11: only '0'/'1' take effect (has_plot), anything else
// is ignored.
func plotFilter(raw map[string]any) *uint8 {
	s, present := nonEmptyString(raw, "plot")
	if !present || (s != "0" && s != "1") {
		return nil
	}
	v := uint8(0)
	if s == "1" {
		v = 1
	}
	return &v
}

// keyword reads a single trimmed non-empty string filter (wd/class/tag).
func keyword(raw map[string]any, key string) *string {
	s, present := nonEmptyString(raw, key)
	if !present {
		return nil
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return &s
}

// idsFilter mirrors v11 ContentListFilters::ids: absent/non-string/empty/'all' ->
// no filter; otherwise a comma list of positive digit ids (max 200), deduped.
// An empty result means "no valid id" (v11 WHERE 1=0).
func idsFilter(raw map[string]any) ([]uint32, bool) {
	v, ok := raw["ids"]
	if !ok {
		return nil, false
	}
	s, isStr := v.(string)
	if !isStr || s == "" || s == "all" {
		return nil, false
	}
	seen := map[uint32]bool{}
	out := []uint32{}
	for _, one := range strings.Split(s, ",") {
		one = strings.TrimSpace(one)
		if one == "" {
			continue
		}
		n, err := strconv.ParseUint(one, 10, 32)
		if err != nil || n == 0 {
			continue
		}
		if !seen[uint32(n)] {
			seen[uint32(n)] = true
			out = append(out, uint32(n))
			if len(out) >= 200 {
				break
			}
		}
	}
	return out, true
}

// isendFilter mirrors v11 ContentListFilters::isend: a scalar casting to 0/1
// takes effect, anything else is ignored.
func isendFilter(raw map[string]any) *uint8 {
	v, ok := raw["isend"]
	if !ok {
		return nil
	}
	n, isInt := strictInt(v)
	if !isInt || (n != 0 && n != 1) {
		return nil
	}
	out := uint8(n)
	return &out
}

// inTerms splits a comma-IN filter (area/vod_lang/state/version/actor/director/
// name): v10NonEmpty first, then trim/split/dedupe/non-empty, capped at max.
func inTerms(raw map[string]any, key string, max int) []string {
	s, present := v10NonEmpty(raw, key)
	if !present {
		return nil
	}
	seen := map[string]bool{}
	out := []string{}
	for _, t := range strings.Split(s, ",") {
		t = strings.TrimSpace(t)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
		if len(out) >= max {
			break
		}
	}
	return out
}

// v10NonEmpty mirrors v11 ContentListFilters::v10NonEmpty: absent, non-scalar,
// empty or '0' -> not present.
func v10NonEmpty(raw map[string]any, key string) (string, bool) {
	v, ok := raw[key]
	if !ok {
		return "", false
	}
	s, isStr := v.(string)
	if !isStr || s == "" || s == "0" {
		return "", false
	}
	return s, true
}

// nonEmptyString returns the raw string value when present and non-empty; it
// does NOT apply the '0' rule (used for keys where '0' is a meaningful value
// path, e.g. plot, or where the caller applies its own validation).
func nonEmptyString(raw map[string]any, key string) (string, bool) {
	v, ok := raw[key]
	if !ok {
		return "", false
	}
	s, isStr := v.(string)
	if !isStr || s == "" {
		return "", false
	}
	return s, true
}

// strictInt accepts a PHP-native-int analogue: a Go int, or a whole float64
// (JSON number), or a digit-only string with no leading zero (except "0"). It
// rejects booleans, negatives (for positive callers the caller re-checks) and
// malformed values.
func strictInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int32:
		return int(n), true
	case int64:
		return int(n), true
	case float64:
		if n != float64(int64(n)) {
			return 0, false
		}
		return int(int64(n)), true
	case string:
		if n == "" {
			return 0, false
		}
		if n != "0" && n[0] == '0' {
			return 0, false
		}
		out, err := strconv.Atoi(n)
		if err != nil {
			return 0, false
		}
		return out, true
	default:
		return 0, false
	}
}

func isAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// FilterCacheKey mirrors v11 VodPublicService::filterCacheRest
// (app/common/service/VodPublicService.php:976): the list cache key is the
// sha256 of the JSON of the normalized filter set (sorted keys) plus page and
// per_page. It is the "列表按过滤白名单组键" requirement — the list is keyed
// by the whitelisted filter set, never by arbitrary request order or unknown
// keys. The actual DataCache read/write (05 ssr) is the integrator's concern;
// this function yields the stable key it must use.
func FilterCacheKey(f Filter, page, perPage int) string {
	normalized := filterToMap(f)
	normalized["page"] = page
	normalized["per_page"] = perPage
	// encoding/json sorts map keys, matching v11 ksort().
	b, _ := json.Marshal(normalized)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// filterToMap renders only the set filter fields into a map, mirroring the
// shape v11's normalizeFilters leaves in $filters before filterCacheRest.
// Empty/nil/absent filters are omitted so two requests with the same effective
// filter produce the same key.
func filterToMap(f Filter) map[string]any {
	m := map[string]any{}
	if f.TypeID != nil {
		m["type_id"] = *f.TypeID
	}
	putStrings(m, "area", f.Area)
	putStrings(m, "vod_lang", f.VodLang)
	putStrings(m, "state", f.State)
	putStrings(m, "version", f.Version)
	putStrings(m, "letter", f.Letter)
	putInts(m, "level", f.Level)
	if f.YearMin != nil {
		m["year"] = []uint16{*f.YearMin, *f.YearMax}
	}
	if f.Plot != nil {
		m["plot"] = *f.Plot
	}
	if f.Wd != nil {
		m["wd"] = *f.Wd
	}
	putStrings(m, "actor", f.Actor)
	putStrings(m, "director", f.Director)
	if f.Class != nil {
		m["class"] = *f.Class
	}
	if f.Tag != nil {
		m["tag"] = *f.Tag
	}
	if f.IDsSet {
		m["ids"] = f.IDs
	}
	putUints(m, "tid", f.Tid)
	if f.IsEnd != nil {
		m["isend"] = *f.IsEnd
	}
	putStrings(m, "name", f.Name)
	m["order"] = f.Order
	m["sort"] = f.Sort
	return m
}

func putStrings(m map[string]any, key string, vals []string) {
	if len(vals) > 0 {
		m[key] = vals
	}
}

func putInts(m map[string]any, key string, vals []int) {
	if len(vals) > 0 {
		m[key] = vals
	}
}

func putUints(m map[string]any, key string, vals []uint32) {
	if len(vals) > 0 {
		m[key] = vals
	}
}
