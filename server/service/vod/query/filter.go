package query

import (
	"fmt"
	"strconv"
	"strings"
)

// Filter is the validated admin film list filter (v11 VodListFilter). It is a
// pure value object: NewFilter builds it from a raw key/value map and enforces
// the whitelist, so the service never sees an unknown key or an out-of-range
// value.
//
// The whitelist is the subset of v11 VodListFilter::ALLOWED_KEYS this slice can
// apply from the vod main table and the vod-domain split tables. Keys that need
// a data source outside the vod domain are deliberately absent (and therefore
// rejected as unknown by NewFilter) rather than "validated but silently
// ignored", mirroring the v11 strict-integer rule: role (D03 role table),
// check (check_state column from a later migration), pic=external (own-disk
// public URL prefix config) and pic=sync_failed (image_sync_failure table).
type Filter struct {
	TypeID     *int    // type_id (matches type_id OR type_id_1)
	Level      *int    // exact level 0..9
	LevelScope *string // "recommended" (level>0) / "not_recommended" (level=0)

	Status    *int // 0..4
	IsLocked  *int // 0..1
	Copyright *int // 0..1
	IsEnd     *int // 0..1
	HasPlot   *int // 0..1
	HasPoints *int // 0..1
	HasPlay   *int // 0..1
	URL       *int // 1 only (NOT EXISTS vod_play_url)

	State   *string
	Area    *string
	Lang    *string
	Weekday *string // LIKE %...%

	Player *string // code or "none"
	Downer *string // code or "none"
	Server *string // code

	Pic *string // "empty" | "non_empty"
	Wd  *string // keyword (name/sub/actor substring)

	Recycle bool // true = only recycled rows, false = exclude recycled
}

// levelScopes are the two issue-#776 string values of the level key.
var levelScopes = []string{"recommended", "not_recommended"}

// allowedKeys is the filter whitelist. Unknown keys fail NewFilter with
// ErrValidationFailed (422).
var allowedKeys = map[string]bool{
	"type_id": true, "level": true, "status": true, "is_locked": true,
	"copyright": true, "is_end": true, "has_plot": true, "has_points": true,
	"has_play": true, "url": true, "state": true, "area": true, "lang": true,
	"weekday": true, "player": true, "downer": true, "server": true,
	"pic": true, "wd": true, "recycle": true,
}

// NewFilter validates and builds a Filter from raw (the GET query params, all
// string values, or the POST batch filter sub-object with native JSON values).
// An unknown key, a malformed value, or an out-of-range value fails with
// ErrValidationFailed (the v11 422 validation_failed). page/per_page/order/
// repeat are not filter fields and are rejected here too (they are the List
// call's own arguments, exactly as v11 VodListFilter::fromArray rejects them).
func NewFilter(raw map[string]any) (Filter, error) {
	for k := range raw {
		if !allowedKeys[k] {
			return Filter{}, ErrValidationFailed
		}
	}

	f := Filter{}
	var err error

	if f.TypeID, err = uintOrNull(raw, "type_id", 1, 4294967295); err != nil {
		return Filter{}, err
	}
	if f.Status, err = uintOrNull(raw, "status", 0, 4); err != nil {
		return Filter{}, err
	}
	if f.IsLocked, err = uintOrNull(raw, "is_locked", 0, 1); err != nil {
		return Filter{}, err
	}
	if f.Copyright, err = uintOrNull(raw, "copyright", 0, 1); err != nil {
		return Filter{}, err
	}
	if f.IsEnd, err = uintOrNull(raw, "is_end", 0, 1); err != nil {
		return Filter{}, err
	}
	if f.HasPlot, err = uintOrNull(raw, "has_plot", 0, 1); err != nil {
		return Filter{}, err
	}
	if f.HasPoints, err = uintOrNull(raw, "has_points", 0, 1); err != nil {
		return Filter{}, err
	}
	if f.HasPlay, err = uintOrNull(raw, "has_play", 0, 1); err != nil {
		return Filter{}, err
	}
	// v11: url is tightened to its only implemented value 1.
	if f.URL, err = uintOrNull(raw, "url", 1, 1); err != nil {
		return Filter{}, err
	}

	// level is either an int 0..9 or one of the two issue-#776 scope strings.
	if f.Level, f.LevelScope, err = levelField(raw); err != nil {
		return Filter{}, err
	}

	if f.State, err = stringOrNull(raw, "state", 30); err != nil {
		return Filter{}, err
	}
	if f.Area, err = stringOrNull(raw, "area", 20); err != nil {
		return Filter{}, err
	}
	if f.Lang, err = stringOrNull(raw, "lang", 20); err != nil {
		return Filter{}, err
	}
	if f.Weekday, err = stringOrNull(raw, "weekday", 30); err != nil {
		return Filter{}, err
	}
	if f.Wd, err = stringOrNull(raw, "wd", 100); err != nil {
		return Filter{}, err
	}

	if f.Player, err = codeOrNone(raw, "player"); err != nil {
		return Filter{}, err
	}
	if f.Downer, err = codeOrNone(raw, "downer"); err != nil {
		return Filter{}, err
	}
	if f.Server, err = codeOrNone(raw, "server"); err != nil {
		return Filter{}, err
	}

	if f.Pic, err = enumOrNull(raw, "pic", []string{"empty", "non_empty"}); err != nil {
		return Filter{}, err
	}
	if f.Recycle, err = boolFlag(raw, "recycle"); err != nil {
		return Filter{}, err
	}

	return f, nil
}

// levelField parses the dual-shape level key: absent -> (nil, nil); one of the
// two scope strings -> (nil, scope); otherwise a strict uint 0..9 -> (level,
// nil).
func levelField(raw map[string]any) (*int, *string, error) {
	v, ok := raw["level"]
	if !ok {
		return nil, nil, nil
	}
	if s, isStr := v.(string); isStr {
		for _, scope := range levelScopes {
			if s == scope {
				return nil, strPtr(s), nil
			}
		}
	}
	n, ok := strictUint(v)
	if !ok {
		return nil, nil, ErrValidationFailed
	}
	if n < 0 || n > 9 {
		return nil, nil, ErrValidationFailed
	}
	i := int(n)
	return &i, nil, nil
}

// uintOrNull reads an optional strict uint in [min, max]; absent -> nil. A
// malformed or out-of-range value fails with ErrValidationFailed.
func uintOrNull(raw map[string]any, key string, min, max uint64) (*int, error) {
	v, ok := raw[key]
	if !ok {
		return nil, nil
	}
	if v == nil {
		return nil, ErrValidationFailed
	}
	n, ok := strictUint(v)
	if !ok {
		return nil, ErrValidationFailed
	}
	if n < min || n > max {
		return nil, ErrValidationFailed
	}
	i := int(n)
	return &i, nil
}

// strictUint mirrors v11 ConcernsStrictIntegers::strictUint: a PHP native int
// >= 0, or a digit-only string with no leading zero (except "0" itself). Go
// JSON decoding yields float64 for numbers; a whole float64 >= 0 is accepted as
// the JSON analogue of a native PHP int.
func strictUint(v any) (uint64, bool) {
	switch n := v.(type) {
	case int:
		if n < 0 {
			return 0, false
		}
		return uint64(n), true
	case int8:
		if n < 0 {
			return 0, false
		}
		return uint64(n), true
	case int16:
		if n < 0 {
			return 0, false
		}
		return uint64(n), true
	case int32:
		if n < 0 {
			return 0, false
		}
		return uint64(n), true
	case int64:
		if n < 0 {
			return 0, false
		}
		return uint64(n), true
	case uint:
		return uint64(n), true
	case uint8:
		return uint64(n), true
	case uint16:
		return uint64(n), true
	case uint32:
		return uint64(n), true
	case uint64:
		return n, true
	case float64:
		if n < 0 || n != float64(uint64(n)) {
			return 0, false
		}
		return uint64(n), true
	case float32:
		if n < 0 || n != float32(uint32(n)) {
			return 0, false
		}
		return uint64(n), true
	case string:
		if n == "" || !isDigits(n) {
			return 0, false
		}
		if n != "0" && n[0] == '0' {
			return 0, false
		}
		out, err := strconv.ParseUint(n, 10, 64)
		if err != nil {
			return 0, false
		}
		return out, true
	default:
		return 0, false
	}
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// stringOrNull reads an optional trimmed string with a max rune length; absent
// -> nil. A non-string, too-long, or control-char value fails 422.
func stringOrNull(raw map[string]any, key string, maxLen int) (*string, error) {
	v, ok := raw[key]
	if !ok {
		return nil, nil
	}
	s, isStr := v.(string)
	if !isStr {
		return nil, ErrValidationFailed
	}
	s = strings.Trim(s, " \t\n\r\x00\x0b")
	if len([]rune(s)) > maxLen || hasDisallowedChar(s) {
		return nil, ErrValidationFailed
	}
	return &s, nil
}

// enumOrNull reads an optional string constrained to allowed; absent -> nil.
func enumOrNull(raw map[string]any, key string, allowed []string) (*string, error) {
	v, ok := raw[key]
	if !ok {
		return nil, nil
	}
	s, isStr := v.(string)
	if !isStr {
		return nil, ErrValidationFailed
	}
	for _, a := range allowed {
		if s == a {
			return &s, nil
		}
	}
	return nil, ErrValidationFailed
}

// codeOrNone reads player/downer/server: the v11 2A code rule (trim; empty
// fails; pure digits get "_" appended; then ^[A-Za-z0-9_-]{1,30}$). "none"
// satisfies the regex and is handled as a literal by the service.
func codeOrNone(raw map[string]any, key string) (*string, error) {
	v, ok := raw[key]
	if !ok {
		return nil, nil
	}
	s, isStr := v.(string)
	if !isStr {
		return nil, ErrValidationFailed
	}
	code := strings.Trim(s, " \t\n\r\x00\x0b")
	if code == "" {
		return nil, ErrValidationFailed
	}
	if isDigits(code) {
		code += "_"
	}
	if !isCode(code) {
		return nil, ErrValidationFailed
	}
	return &code, nil
}

// isCode reports whether s matches ^[A-Za-z0-9_-]{1,30}$.
func isCode(s string) bool {
	if s == "" || len(s) > 30 {
		return false
	}
	for _, c := range s {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

// boolFlag reads recycle: 0/'0' -> false, 1/'1' -> true, anything else fails
// 422. It mirrors v11 VodListFilter::boolFlag, which only accepts the strict
// int/string 1/'1'/0/'0' (a JSON boolean true/false is rejected). Reusing
// strictUint also accepts a whole float64 as the JSON analogue of a native PHP
// int, consistent with the other numeric filter fields.
func boolFlag(raw map[string]any, key string) (bool, error) {
	v, ok := raw[key]
	if !ok {
		return false, nil
	}
	n, ok := strictUint(v)
	if !ok {
		return false, ErrValidationFailed
	}
	switch n {
	case 0:
		return false, nil
	case 1:
		return true, nil
	default:
		return false, ErrValidationFailed
	}
}

// hasDisallowedChar rejects ASCII control characters (NUL..US and DEL) and the
// Unicode line/paragraph separators. The full v11 FormatCharGuard also rejects
// the Unicode Cf (format) category minus three exemptions; that table is not
// replicated here (documented in doc.go).
func hasDisallowedChar(s string) bool {
	for _, r := range s {
		if (r >= 0x00 && r <= 0x1f) || r == 0x7f || r == 0x2028 || r == 0x2029 {
			return true
		}
	}
	return false
}

func strPtr(s string) *string { return &s }

// String returns a compact debug rendering (filter tests/logs).
func (f Filter) String() string {
	var b strings.Builder
	write := func(name string, v any) {
		if v == nil {
			return
		}
		fmt.Fprintf(&b, "%s=%v ", name, v)
	}
	write("type_id", f.TypeID)
	write("level", f.Level)
	write("level", f.LevelScope)
	write("status", f.Status)
	write("is_locked", f.IsLocked)
	write("copyright", f.Copyright)
	write("is_end", f.IsEnd)
	write("has_plot", f.HasPlot)
	write("has_points", f.HasPoints)
	write("has_play", f.HasPlay)
	write("url", f.URL)
	write("state", f.State)
	write("area", f.Area)
	write("lang", f.Lang)
	write("weekday", f.Weekday)
	write("player", f.Player)
	write("downer", f.Downer)
	write("server", f.Server)
	write("pic", f.Pic)
	write("wd", f.Wd)
	fmt.Fprintf(&b, "recycle=%v", f.Recycle)
	return strings.TrimSpace(b.String())
}
