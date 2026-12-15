package binding

import (
	"sort"
	"strings"
	"unicode/utf8"
)

// phpTrimChars is PHP trim()'s default character list (" \t\n\r\0\x0B"), the
// set used by v11's config-text parsing and TypeMatchService.
const phpTrimChars = " \t\n\r\x00\x0B"

// typeSuffixes is the suffix list stripped by the fuzzy matcher's first round
// (v11 TypeMatchService::SUFFIXES), in priority order. Each entry is a single
// rune; only the first matching trailing suffix is stripped.
var typeSuffixes = [...]string{"片", "劇", "剧", "类", "類"}

// LocalType is one local `type` row (already filtered to the collect's mid and
// ordered by id ascending, v11 `where mid order id asc`) that is a candidate
// binding target.
type LocalType struct {
	ID   int64
	Name string
}

// Synonyms is the synonym table used by the fuzzy matcher's second round:
// standard name -> synonym list. v11 loads it from `collect.type_synonyms`
// (via ParseSynonyms) when non-empty, otherwise the built-in
// config/type_synonyms.php factory table; the caller injects the resolved table.
type Synonyms map[string][]string

// MatchResult is the outcome of MatchUnbound.
type MatchResult struct {
	// New holds the newly-bound remote ids -> local type id. It is never nil.
	New map[string]int64
	// Bound is the total number of remote categories that ended up bound:
	// already-bound plus newly-bound (v11 matchUnbound's `bound` counter).
	Bound int
}

// MatchUnbound mirrors v11 CollectTypeSyncService::matchUnbound: for each
// remote category it walks the three matching rounds in order — exact name,
// custom `collect.vod_type_map` rule (local name = remote name), then fuzzy
// (FuzzyMatch) — and records a new binding for the first round that hits.
// Remote ids already bound to a positive type id are never overwritten; they
// only contribute to Bound.
//
// local must be the same-mid local types ordered by id ascending; the exact and
// custom rounds resolve through a name->id map where a later row wins on
// duplicate names, while the fuzzy round resolves through the list in id order.
// existing is the collect's current binding (remote id -> type id).
// useCustomRules enables the custom-rule round (autoBind passes true,
// autoBindSilently passes false).
func MatchUnbound(local []LocalType, remote map[string]string, existing map[string]int64, customRules map[string]string, synonyms Synonyms, useCustomRules bool) MatchResult {
	localMap := make(map[string]int64, len(local))
	for _, l := range local {
		localMap[l.Name] = l.ID
	}

	bound := 0
	new := make(map[string]int64)
	for remoteID, remoteName := range remote {
		if v, ok := existing[remoteID]; ok && v > 0 {
			bound++
			continue
		}

		// 1. exact name match.
		if id, ok := localMap[remoteName]; ok {
			new[remoteID] = id
			bound++
			continue
		}

		// 2. custom rule (`collect.vod_type_map`: local name = remote name).
		if useCustomRules {
			if localName, ok := customRules[remoteName]; ok {
				if id, ok := localMap[localName]; ok {
					new[remoteID] = id
					bound++
					continue
				}
			}
		}

		// 3. fuzzy match.
		if id := FuzzyMatch(remoteName, local, synonyms); id > 0 {
			new[remoteID] = id
			bound++
		}
	}

	return MatchResult{New: new, Bound: bound}
}

// ParseCustomRules parses the `collect.vod_type_map` config text into the
// remote-name -> local-name map used by MatchUnbound's custom-rule round. Each
// non-empty line must contain '='; everything before the first '=' is the local
// name and the remainder the remote name (v11 explode('=', $line, 2) splits on
// the first '=' only). Lines without '=' are skipped; both sides are trimmed
// with PHP's default trim set. A line whose local name trims empty still
// records the entry (matching v11, where such an entry can never resolve to a
// local id).
func ParseCustomRules(text string) map[string]string {
	rules := make(map[string]string)
	for _, line := range strings.Split(text, "\n") {
		line = strings.Trim(line, phpTrimChars)
		if line == "" {
			continue
		}
		localName, remoteName, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		rules[strings.Trim(remoteName, phpTrimChars)] = strings.Trim(localName, phpTrimChars)
	}
	return rules
}

// ParseSynonyms parses the `collect.type_synonyms` config text into the
// standard-name -> synonym-list table used by FuzzyMatch. Each line is
// `standard=word1,word2`; lines without '=' or with an empty (trimmed) standard
// name are skipped; empty synonym words are dropped (v11
// TypeMatchService::parseSynonyms). Line splitting follows PHP
// preg_split('/\R/u'), i.e. all Unicode line-break sequences.
func ParseSynonyms(text string) Synonyms {
	table := make(Synonyms)
	for _, line := range splitLines(text) {
		standard, words, ok := strings.Cut(line, "=")
		standard = strings.Trim(standard, phpTrimChars)
		if !ok || standard == "" {
			continue
		}
		var list []string
		for _, w := range strings.Split(words, ",") {
			w = strings.Trim(w, phpTrimChars)
			if w != "" {
				list = append(list, w)
			}
		}
		if list == nil {
			list = []string{}
		}
		table[standard] = list
	}
	return table
}

// FormatSynonyms is the inverse of ParseSynonyms, producing `standard=word1,word2`
// lines joined by "\n" (v11 TypeMatchService::formatSynonyms). Keys are emitted
// in sorted order for determinism; v11 emits insertion order, but this helper is
// display-only and the order carries no semantic weight.
func FormatSynonyms(table Synonyms) string {
	keys := make([]string, 0, len(table))
	for k := range table {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		lines = append(lines, k+"="+strings.Join(table[k], ","))
	}
	return strings.Join(lines, "\n")
}

// FuzzyMatch mirrors v11 TypeMatchService::fuzzyMatch: three rounds over the
// id-ordered local list, returning the id of the first local type that matches,
// or 0 when none does.
//
//  1. suffix-stripped exact: strip one trailing 片/劇/剧/类/類 from both names
//     (only when the name is longer than the suffix) and compare;
//  2. synonym: remote and local (name or stripped form) belong to the same
//     synonym group (standard name or one of its synonyms);
//  3. contains: both sides are >= 3 chars, shorter/longer >= 60%, and one
//     contains the other (name and stripped form each compared once).
func FuzzyMatch(remoteName string, local []LocalType, synonyms Synonyms) int64 {
	remoteName = strings.Trim(remoteName, phpTrimChars)
	if remoteName == "" {
		return 0
	}
	remoteStripped := stripSuffix(remoteName)

	// Round 1: suffix-stripped exact (strong rule).
	for _, l := range local {
		localName := l.Name
		localStripped := stripSuffix(localName)
		if remoteStripped == localStripped && remoteStripped != "" {
			return l.ID
		}
		if remoteStripped == localName || remoteName == localStripped {
			return l.ID
		}
	}

	// Round 2: synonym (medium rule).
	for _, l := range local {
		localName := l.Name
		localStripped := stripSuffix(localName)
		for standard, words := range synonyms {
			if synonymGroupMatches(standard, words, remoteName, remoteStripped, localName, localStripped) {
				return l.ID
			}
		}
	}

	// Round 3: contains (weak rule, tightened conditions).
	for _, l := range local {
		localName := l.Name
		if containsMatch(remoteName, localName) {
			return l.ID
		}
		if containsMatch(remoteStripped, stripSuffix(localName)) {
			return l.ID
		}
	}

	return 0
}

// stripSuffix removes one trailing typeSuffixes rune when the name is longer
// than that suffix (v11 TypeMatchService::stripSuffix).
func stripSuffix(name string) string {
	r := []rune(name)
	if len(r) <= 1 {
		return name
	}
	last := string(r[len(r)-1])
	for _, s := range typeSuffixes {
		if last == s {
			return string(r[:len(r)-1])
		}
	}
	return name
}

// synonymGroupMatches reports whether both the remote and local names (name or
// stripped form) appear in the synonym group made of the standard name plus its
// synonyms, mirroring v11's in_array strict comparison over
// [standard, ...synonyms].
func synonymGroupMatches(standard string, words []string, remoteName, remoteStripped, localName, localStripped string) bool {
	remoteIn := standard == remoteName || standard == remoteStripped
	localIn := standard == localName || standard == localStripped
	for _, w := range words {
		remoteIn = remoteIn || w == remoteName || w == remoteStripped
		localIn = localIn || w == localName || w == localStripped
	}
	return remoteIn && localIn
}

// containsMatch mirrors v11 TypeMatchService::containsMatch: both sides must be
// at least 3 characters, the shorter/longer ratio must be >= 60%, and one must
// contain the other.
func containsMatch(a, b string) bool {
	lenA := utf8.RuneCountInString(a)
	lenB := utf8.RuneCountInString(b)
	if lenA < 3 || lenB < 3 {
		return false
	}
	lo, hi := lenA, lenB
	if lo > hi {
		lo, hi = hi, lo
	}
	if float64(lo)/float64(hi) < 0.6 {
		return false
	}
	return strings.Contains(a, b) || strings.Contains(b, a)
}

// splitLines splits text on PHP preg_split('/\R/u') boundaries: \r\n, \n, \r,
// \v, \f, \x85 (NEL), U+2028 (line separator) and U+2029 (paragraph separator).
// A trailing line-break does not produce a trailing empty element beyond the
// final (possibly empty) line, matching preg_split's default (no PREG_SPLIT_NO_EMPTY).
func splitLines(text string) []string {
	runes := []rune(text)
	var lines []string
	var cur []rune
	for i := 0; i < len(runes); {
		r := runes[i]
		if r == '\r' {
			lines = append(lines, string(cur))
			cur = nil
			i++
			if i < len(runes) && runes[i] == '\n' {
				i++
			}
			continue
		}
		switch r {
		case '\n', '\v', '\f', '\u0085', '\u2028', '\u2029':
			lines = append(lines, string(cur))
			cur = nil
			i++
			continue
		}
		cur = append(cur, r)
		i++
	}
	lines = append(lines, string(cur))
	return lines
}
