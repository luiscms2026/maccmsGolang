// Package player implements the D02 「播放器启用及来源匹配规则」 slice: the
// player / play_server / downloader enable flag (status) and the matching of a
// vod's play/download lines to enabled dictionary entries by exact code,
// including the legacy player_sort display ordering (v11
// VodPublicService::buildSources,
// app/common/service/VodPublicService.php:1721; PlayerSourceOrder::orderedSids,
// app/common/service/PlayerSourceOrder.php:22; PlayerService::jsFor's enable
// gate, app/common/service/PlayerService.php:250).
//
// It is a pure, self-contained slice with no database, cache or network. The
// caller fetches the dictionary rows and the play/download lines, hands them
// here, and gets back the display-ordered matched lines. Only the enablement
// (status == 1) and the code-identity rules live here; the display-field
// enrichment (show_name / tip / target / parse_url / i18n) is a separate
// rendering concern that consumes the matched code.
//
// Matching is exact (case-sensitive) on the dictionary code: v11 keys the
// enabled rows by their stored code (array_column) and looks the source flag up
// by PHP map key, so a flag whose case differs from the stored code does not
// match even though the underlying code column collation is case-insensitive.
package player

import (
	"regexp"
	"sort"
)

// Status is the enable flag on the player / play_server / downloader
// dictionaries (status column, 0=disabled 1=enabled). Only an enabled entry
// participates in source matching or JS output (v11 where('status', 1) and
// jsFor's (int)$row['status'] !== 1 check).
type Status int

// The two enable states of a dictionary row.
const (
	StatusDisabled Status = 0
	StatusEnabled  Status = 1
)

// Enabled reports whether the row is enabled (status == 1). Any other value,
// including out-of-range ones, is treated as disabled, matching v11's strict
// !== 1 comparison.
func (s Status) Enabled() bool { return s == StatusEnabled }

// codePattern is v11 ConcernsCodeDictionary::CODE_PATTERN: the dictionary code
// is 1..30 of [A-Za-z0-9_-] (it appears in the /player/{code}.js route path).
var codePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,30}$`)

// IsValidCode reports whether code matches the dictionary code pattern. v11
// PlayerService::jsFor rejects any rawCode that does not match before even
// looking it up (treating it as 404 alongside "not found" and "disabled").
func IsValidCode(code string) bool { return codePattern.MatchString(code) }

// Entry is one raw dictionary row (player / play_server / downloader). The
// caller supplies only the columns matching needs: the code, the enable flag
// and the display sort.
type Entry struct {
	Code   string
	Status Status
	Sort   int
}

// Player is one enabled dictionary entry, keyed by its exact code. Only Sort
// drives the player_sort ordering; Code is carried for identity (it equals the
// map key).
type Player struct {
	Code string
	Sort int
}

// Enabled filters entries to the enabled ones (status == 1) and keys them by
// their exact code, mirroring v11's where('code', ...)->where('status', 1)
// followed by array_column(rows, null, 'code'). A disabled entry is dropped
// entirely. Callers may pass the whole dictionary or only the rows whose code
// is among the source flags — the whereIn is a query optimization, not a
// semantic rule; the resulting map is the same either way.
func Enabled(entries []Entry) map[string]Player {
	out := make(map[string]Player, len(entries))
	for _, e := range entries {
		if e.Status.Enabled() {
			out[e.Code] = Player{Code: e.Code, Sort: e.Sort}
		}
	}
	return out
}

// Source is one play/download line of a vod (vod_play_source / vod_down_source
// row). Only SID and Flag participate in matching; Flag is the exact dictionary
// code written at save time (see package sources' normalizePlayCode).
type Source struct {
	SID  int
	Flag string
}

// Matched is a source whose Flag matched an enabled player, carrying the player
// it matched.
type Matched struct {
	SID    int
	Flag   string
	Player Player
}

// Match filters sources to those whose Flag matches an enabled dictionary entry
// (players, keyed by exact code) and returns them in display order. The input
// order is irrelevant: v11 reads sources ORDER BY sid ASC, so Match re-orders by
// sid first. When playerSort is true and more than one source survives, the
// result is re-ordered by (player sort ASC, sid ASC) — v10's player_sort
// (legacy.player_sort, on by default); when playerSort is false the sid order
// is kept. A source whose flag matches no enabled entry is dropped (v11
// `continue`), never surfaced with an empty player.
func Match(sources []Source, players map[string]Player, playerSort bool) []Matched {
	bySID := make([]Source, len(sources))
	copy(bySID, sources)
	sort.Slice(bySID, func(i, j int) bool { return bySID[i].SID < bySID[j].SID })

	matched := make([]Matched, 0, len(bySID))
	for _, s := range bySID {
		p, ok := players[s.Flag]
		if !ok {
			continue
		}
		matched = append(matched, Matched{SID: s.SID, Flag: s.Flag, Player: p})
	}

	if playerSort && len(matched) > 1 {
		sort.Slice(matched, func(i, j int) bool {
			return bySortThenSID(matched[i].Player.Sort, matched[i].SID, matched[j].Player.Sort, matched[j].SID)
		})
	}
	return matched
}

// OrderSids returns the display order of sids for a set of matched sources,
// keyed by sid with the matched player's sort. It mirrors v11
// PlayerSourceOrder::orderedSids: order by (sort ASC, sid ASC). It is exported
// separately because the legacy play-list path applies the same ordering to a
// sortBySid map it already holds, without re-running Match.
func OrderSids(sortBySid map[int]int) []int {
	sids := make([]int, 0, len(sortBySid))
	for sid := range sortBySid {
		sids = append(sids, sid)
	}
	sort.Slice(sids, func(i, j int) bool {
		return bySortThenSID(sortBySid[sids[i]], sids[i], sortBySid[sids[j]], sids[j])
	})
	return sids
}

// bySortThenSID is the v11 comparison: player sort ascending, then sid
// ascending as the tie-breaker.
func bySortThenSID(sortA, sidA, sortB, sidB int) bool {
	if sortA != sortB {
		return sortA < sortB
	}
	return sidA < sidB
}
