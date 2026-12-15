// Package dedupe implements the D10「采集内容匹配条件与去重优先级」slice: the
// v11 collect-ingest dedup matching (CollectIngestService::findExisting,
// app/common/service/collect/CollectIngestService.php:272-391) together with
// the per-mid rule-letter tables (CollectRuleLetters,
// app/common/service/collect/CollectRuleLetters.php).
//
// It is a pure, self-contained slice: no database, cache or network. The
// caller (or a later ingest pipeline slice) parses the incoming item and asks
// this package for the resolved match conditions and for the first existing
// row that satisfies them. The persistence adapter implements Repository and,
// for the vod f/g letters, resolves each candidate's actor/director name sets
// from the `vod_person` table before handing the rows in (v11 resolves them
// via `vod_person` role 1/2 lookups, see directorMatchedIds/actorMatchedIds).
//
// Matching semantics reproduced faithfully from v11:
//
//   - `inrule` letters are intersected with the per-mid letter table; letters
//     not in the table are silently dropped here (the 422 rejection happens at
//     resource-site config save time, CollectService::assertRuleLetters, not in
//     the ingest path).
//   - Every selected letter adds one condition and the conditions are ANDed;
//     a condition whose incoming value is empty is not added.
//   - vod: a=name, b=type_id, c=year, d=area, e=lang, f=actor, g=director,
//     h=douban_id. f+g together mean "director set equal OR any actor hit";
//     f alone means "any actor hit"; g alone means "director set equal"
//     (order-insensitive, exact set). c only applies when year > 0; h only when
//     douban_id > 0; d/e only when the value is "filled" (trimmed, non-empty,
//     not "0").
//   - art/manga: always matched by name; the only effective `inrule` letter is
//     b (also match type_id). `a` is accepted but has no effect.
//   - Dedup priority: when no vod condition forms at all (empty `inrule`, or
//     every selected letter's value is empty), fall back to name equality —
//     never an unconditional insert. Among multiple matching rows the lowest id
//     wins (rows are returned in id ascending order); recycled rows do not
//     participate (the repository returns only non-recycled rows).
package dedupe

import (
	"context"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Mid is a collect content type id (v11 CollectIngestService::MID_*).
type Mid int

// Content type ids used by the collect ingest pipeline. MidComment is the
// pseudo mid v11 CollectRuleLetters::MID_COMMENT uses for the comment-ingest
// rule letters (issue #276); it is not a content-table mid and never reaches
// findExisting.
const (
	MidVod     Mid = 1
	MidArt     Mid = 2
	MidActor   Mid = 8
	MidRole    Mid = 9
	MidWebsite Mid = 11
	MidManga   Mid = 12
	MidComment Mid = 13
)

// inruleLetters mirrors CollectRuleLetters::INRULE (v11).
var inruleLetters = map[Mid][]string{
	MidVod:     {"a", "b", "c", "d", "e", "f", "g", "h"},
	MidArt:     {"a", "b"},
	MidManga:   {"a", "b"},
	MidActor:   {"a", "b", "c"},
	MidRole:    {"a", "b", "c", "d"},
	MidWebsite: {"a", "b", "c"},
	// issue #276: comment `a` is a UI-only checkbox (never participates in
	// dedup), `b` content-equal, `c` nickname-equal.
	MidComment: {"a", "b", "c"},
}

// upruleLetters mirrors CollectRuleLetters::UPRULE (v11). It is provided here
// for reference/tests only: field-level updating is a separate slice.
var upruleLetters = map[Mid][]string{
	MidVod:     {"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l", "m", "n", "o", "p", "q", "r", "s", "t", "u", "v", "w"},
	MidArt:     {"a", "b", "c", "d", "e", "f"},
	MidManga:   {"a"},
	MidActor:   {"a", "b", "c", "d", "e"},
	MidRole:    {"a", "b", "c"},
	MidWebsite: {"a", "b", "c", "d", "e"},
	// issue #276: comment `a` update-time.
	MidComment: {"a"},
}

// InruleLetters returns the legal dedup (`inrule`) letters for mid, in table
// order. Unknown mid returns an empty slice.
func InruleLetters(mid Mid) []string { return inruleLetters[mid] }

// UpruleLetters returns the legal update (`uprule`) letters for mid, in table
// order. Unknown mid returns an empty slice.
func UpruleLetters(mid Mid) []string { return upruleLetters[mid] }

// listSep is v11 mac_format_text's separator set: "/", full-width comma "，",
// pipe "|", ideographic comma "、" and half-width comma ",".
var listSep = regexp.MustCompile(`[/，|、,]`)

// SplitList reproduces v11 CollectIngestService::splitList: split raw on the
// separator set, trim each part, drop empties, dedup preserving first-seen
// order.
func SplitList(raw string) []string {
	parts := listSep.Split(raw, -1)
	var out []string
	seen := make(map[string]struct{}, len(parts))
	for _, p := range parts {
		name := strings.TrimSpace(p)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	return out
}

// Filled reproduces v11 CollectIngestService::filled (PHP empty() on a string):
// trimmed, non-empty and not the string "0".
func Filled(v string) bool {
	v = strings.TrimSpace(v)
	return v != "" && v != "0"
}

// ParseYear reproduces the ctype_digit guard on the item year for the `c`
// letter: only an all-digits string yields a usable year; anything else
// (including empty, "0", or "2024abc") yields 0, which never forms a year
// condition because the matcher gates on year > 0.
func ParseYear(s string) int {
	if s == "" {
		return 0
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

// doubanNumRe is the numeric prefix PHP's (int) cast consumes from a douban_id
// string: optional sign, then a decimal/exponent literal (strtod grammar).
// Anything after the prefix is ignored, exactly as PHP stops at the first
// non-numeric character.
var doubanNumRe = regexp.MustCompile(`^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?`)

// ParseDoubanID reproduces v11's PHP (int) cast of douban_id: PHP ignores
// leading ASCII whitespace, takes an optional sign and then the initial numeric
// prefix (integer, decimal or exponent form). An all-digit prefix is parsed as
// an integer and saturates at the int64 boundaries; a decimal/exponent prefix
// is converted to a float, truncated toward zero and saturated the same way
// (NaN/±Inf yield 0). Only a positive result forms the `h` condition.
func ParseDoubanID(s string) int64 {
	s = strings.TrimLeft(s, " \t\n\r\v\f")
	if s == "" {
		return 0
	}
	num := doubanNumRe.FindString(s)
	if num == "" {
		return 0
	}
	if !strings.ContainsAny(num, ".eE") {
		// All-digit prefix (optional sign): PHP parses it as an integer and
		// saturates at the int64 boundaries, so a huge digit string yields
		// ±MaxInt64 rather than wrapping negative.
		return parseIntSat(num)
	}
	// Decimal/exponent prefix: PHP converts via strtod then zend_dval_to_lval
	// (truncate toward zero, saturate at the int64 boundaries, NaN/±Inf -> 0).
	f, err := strconv.ParseFloat(num, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	if f >= 9223372036854775808.0 { // 2^63; (float64)MaxInt64 rounds up to it
		return math.MaxInt64
	}
	if f <= -9223372036854775808.0 { // -2^63
		return math.MinInt64
	}
	return int64(f)
}

// parseIntSat parses an optional-sign decimal integer string, saturating at the
// int64 boundaries on overflow (PHP's (int) cast on an all-digit string).
func parseIntSat(s string) int64 {
	neg := false
	i := 0
	if s[0] == '+' || s[0] == '-' {
		neg = s[0] == '-'
		i = 1
	}
	var n uint64
	for ; i < len(s); i++ {
		d := uint64(s[i] - '0')
		if n > (math.MaxUint64-d)/10 {
			if neg {
				return math.MinInt64
			}
			return math.MaxInt64
		}
		n = n*10 + d
	}
	limit := uint64(math.MaxInt64) + 1 // 2^63, the magnitude of MinInt64
	if neg {
		if n >= limit {
			return math.MinInt64
		}
		return -int64(n)
	}
	if n >= limit {
		return math.MaxInt64
	}
	return int64(n)
}

// Item is the subset of a normalized collect item that participates in dedup
// matching. Values are the raw source strings; the matcher applies SplitList /
// Filled / ParseDoubanID internally exactly as v11 findExisting does. Name and
// Year are passed to BuildMatch separately (v11 trims the name and pre-parses
// the year before findExisting).
type Item struct {
	Area     string
	Lang     string
	Actor    string
	Director string
	DoubanID string
}

// Row is one existing content row with the fields the dedup matcher needs. The
// repository resolves Actors/Directors from `vod_person` (role 1 / role 2)
// before handing rows in, mirroring v11's person-table lookups.
type Row struct {
	ID        int64
	Name      string
	TypeID    int64
	Year      int
	Area      string
	Lang      string
	DoubanID  int64
	Actors    []string
	Directors []string
}

// Match is the resolved set of dedup conditions for one incoming item. The zero
// value matches everything (no condition formed), but BuildMatch always forms
// at least the name condition (v11 falls back to name when nothing forms).
type Match struct {
	name        string
	hasName     bool
	typeID      int64
	hasType     bool
	year        int
	hasYear     bool
	area        string
	hasArea     bool
	lang        string
	hasLang     bool
	actor       []string
	hasActor    bool
	director    []string
	hasDirector bool
	doubanID    int64
	hasDouban   bool
}

// BuildMatch resolves the dedup conditions for one incoming item, reproducing
// v11 findExisting's condition assembly (CollectIngestService.php:276-391).
//
// mid is the content type (vod/art/manga; actor/role/website are routed to the
// extended-content path in the full pipeline and never reach findExisting).
// inrule is the resource site's configured dedup letters (intersected with the
// per-mid table). localTypeID is the bound local type_id; name is the trimmed
// item name; year is the pre-parsed item year (use ParseYear; 0 means "no
// usable positive year").
func BuildMatch(mid Mid, inrule []string, localTypeID int64, name string, year int, item Item) Match {
	letters := intersect(inrule, inruleLetters[mid])
	var m Match

	if mid != MidVod {
		// art/manga: always by name; `b` additionally constrains type_id.
		m.name = name
		m.hasName = true
		if contains(letters, "b") {
			m.typeID = localTypeID
			m.hasType = true
		}
		return m
	}

	any := false

	if contains(letters, "a") {
		m.name = name
		m.hasName = true
		any = true
	}
	if contains(letters, "b") {
		m.typeID = localTypeID
		m.hasType = true
		any = true
	}
	if contains(letters, "c") && year > 0 {
		m.year = year
		m.hasYear = true
		any = true
	}
	if contains(letters, "d") && Filled(item.Area) {
		m.area = item.Area
		m.hasArea = true
		any = true
	}
	if contains(letters, "e") && Filled(item.Lang) {
		m.lang = item.Lang
		m.hasLang = true
		any = true
	}

	actors := []string(nil)
	if contains(letters, "f") {
		actors = SplitList(item.Actor)
	}
	directors := []string(nil)
	if contains(letters, "g") {
		directors = SplitList(item.Director)
	}
	switch {
	case len(actors) > 0 && len(directors) > 0:
		// f+g both selected and both non-empty: "director set equal OR any actor hit".
		m.actor = actors
		m.hasActor = true
		m.director = directors
		m.hasDirector = true
		any = true
	case len(actors) > 0:
		m.actor = actors
		m.hasActor = true
		any = true
	case len(directors) > 0:
		m.director = directors
		m.hasDirector = true
		any = true
	}

	if contains(letters, "h") {
		d := ParseDoubanID(item.DoubanID)
		if d > 0 {
			m.doubanID = d
			m.hasDouban = true
			any = true
		}
	}

	if !any {
		// v11: all conditions empty => fall back to name, never an
		// unconditional insert.
		m.name = name
		m.hasName = true
	}

	return m
}

// Matches reports whether an existing row satisfies every condition in m.
// When both actor and director conditions are present they are ORed
// (director-exact OR actor-any), exactly as v11's f+g branch; otherwise they
// are individual AND conditions.
func (m Match) Matches(r Row) bool {
	if m.hasName && r.Name != m.name {
		return false
	}
	if m.hasType && r.TypeID != m.typeID {
		return false
	}
	if m.hasYear && r.Year != m.year {
		return false
	}
	if m.hasArea && r.Area != m.area {
		return false
	}
	if m.hasLang && r.Lang != m.lang {
		return false
	}
	if m.hasDouban && r.DoubanID != m.doubanID {
		return false
	}

	switch {
	case m.hasActor && m.hasDirector:
		if !directorsEqual(r.Directors, m.director) && !anyActorMatches(r.Actors, m.actor) {
			return false
		}
	case m.hasActor:
		if !anyActorMatches(r.Actors, m.actor) {
			return false
		}
	case m.hasDirector:
		if !directorsEqual(r.Directors, m.director) {
			return false
		}
	}

	return true
}

// anyActorMatches is v11 actorMatchedIds semantics: any wanted name appearing
// in the candidate's actor list matches.
func anyActorMatches(rowActors, want []string) bool {
	set := make(map[string]struct{}, len(rowActors))
	for _, n := range rowActors {
		set[n] = struct{}{}
	}
	for _, n := range want {
		if _, ok := set[n]; ok {
			return true
		}
	}
	return false
}

// directorsEqual is v11 directorMatchedIds semantics: the candidate's full
// director name set must equal the wanted set (order-insensitive, multiset).
func directorsEqual(rowDirectors, want []string) bool {
	if len(rowDirectors) != len(want) {
		return false
	}
	counts := make(map[string]int, len(rowDirectors))
	for _, n := range rowDirectors {
		counts[n]++
	}
	for _, n := range want {
		if counts[n] == 0 {
			return false
		}
		counts[n]--
	}
	return true
}

// Repository is the persistence boundary for dedup matching. The integrator
// implements it against the content tables; tests use an in-memory double.
type Repository interface {
	// Candidates returns the non-recycled rows of the content table for mid.
	// Order is not significant: FindExisting selects the lowest-id match (v11
	// order('id','asc') then find(), i.e. lowest id wins). Excluding recycled
	// rows is the repository's responsibility (v11 whereNull('recycled_at')).
	Candidates(ctx context.Context, mid Mid) ([]Row, error)
}

// FindExisting builds the match for the incoming item and returns the
// lowest-id candidate that satisfies it, or found=false when none does. It
// reproduces v11 findExisting's outcome, including the name fallback and the
// lowest-id tie-break.
func FindExisting(ctx context.Context, repo Repository, mid Mid, inrule []string, localTypeID int64, name string, year int, item Item) (*Row, bool, error) {
	m := BuildMatch(mid, inrule, localTypeID, name, year, item)

	rows, err := repo.Candidates(ctx, mid)
	if err != nil {
		return nil, false, err
	}
	var best *Row
	for i := range rows {
		if m.Matches(rows[i]) {
			if best == nil || rows[i].ID < best.ID {
				row := rows[i]
				best = &row
			}
		}
	}
	if best == nil {
		return nil, false, nil
	}
	return best, true, nil
}

func contains(letters []string, want string) bool {
	for _, l := range letters {
		if l == want {
			return true
		}
	}
	return false
}

// intersect preserves order and dedups, reproducing PHP array_intersect
// semantics on the configured letters (only letters in the per-mid table
// survive, in the configured order).
func intersect(inrule, allowed []string) []string {
	allowedSet := make(map[string]struct{}, len(allowed))
	for _, l := range allowed {
		allowedSet[l] = struct{}{}
	}
	out := make([]string, 0, len(inrule))
	seen := make(map[string]struct{}, len(inrule))
	for _, l := range inrule {
		if _, ok := allowedSet[l]; !ok {
			continue
		}
		if _, ok := seen[l]; ok {
			continue
		}
		seen[l] = struct{}{}
		out = append(out, l)
	}
	return out
}
