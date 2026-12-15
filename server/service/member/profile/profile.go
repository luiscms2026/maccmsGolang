// Package profile implements the D08 「画像偏好规范化」 slice: the pure
// normalization half of v11 UserProfileCalcService
// (app/common/service/UserProfileCalcService.php, `php think user:profile-calc`).
// It turns the window play records into the Top-N preference lists stored on
// `user_profile.prefer_types` / `user_profile.prefer_tags`, and computes the
// two other derived profile fields `avg_completion_rate` and `activity_level`.
//
// The package is pure and reproducible: every input is injected, nothing here
// touches storage. The heavy lifting — reading user_record rows (type=4, within
// the `analytics.profile_window_days` window, ordered by id), resolving each
// record's content `type_id` for mid 1 (vod) and 2 (art) only, fetching each
// distinct vod's ordered tag names, and summing paid payment_order rows — is
// the integrator's job and is out of scope (待联调). This package expresses
// that boundary through injected values and stops at it.
//
// v11 semantic anchors (issue #737, `UserProfileBuilder.php`):
//
//   - prefer_types: count `type_id` per record, keep only positive type ids
//     (manga mid 12 never resolves a type_id and is therefore excluded), sort
//     by count descending with ties resolved by first appearance in the
//     input order, take the top 5, and set `w = round(count/total, 4)` where
//     total is the sum over *all* counted records.
//   - prefer_tags: each distinct vod contributes each of its tags exactly once
//     (watching a vod repeatedly does not re-count its tags), sort by count
//     descending with ties by first appearance (vod id ascending, then tag
//     order), take the top 5 tag names.
//   - avg_completion_rate: average of min(1, position/duration) over records
//     with duration > 0, rounded to 4 decimals (0 when there are none).
//   - activity_level: watch count >= 16 -> 3, >= 4 -> 2, >= 1 -> 1, else 0.
package profile

import (
	"math"
	"sort"
)

// TopN is the v11 UserProfileCalcService::PREFER_TOP_N cap for both preference
// lists.
const TopN = 5

// TypePref is one normalized prefer_types entry, mirroring the JSON object
// `{type_id, w}` produced by v11 calcPreferTypes.
type TypePref struct {
	TypeID int
	// W is round(count/total, 4) — the type's share of all counted plays.
	W float64
}

// Record is a window play record (user_record.type = 4) after the integrator
// resolved its content type_id. TypeID is 0 (or negative) when the record's
// content could not be resolved — exactly v11's `type_id === null || <= 0`
// skip; such records still contribute to AvgCompletionRate via Position/
// Duration.
type Record struct {
	TypeID   int
	Position int
	Duration int
}

// PreferTypes mirrors v11 UserProfileCalcService::calcPreferTypes: it counts
// records by positive TypeID, keeps the TopN most frequent with ties resolved
// by first appearance in the input order (v11 iterates records by
// user_record.id ascending and `arsort` is a stable sort), and sets each
// weight to round(count/total, 4) over the full count sum. It returns nil when
// no record has a positive TypeID.
func PreferTypes(records []Record) []TypePref {
	counts := make(map[int]int, len(records))
	order := make([]int, 0, len(records))
	for _, r := range records {
		if r.TypeID <= 0 {
			continue
		}
		if _, seen := counts[r.TypeID]; !seen {
			order = append(order, r.TypeID)
		}
		counts[r.TypeID]++
	}

	if len(order) == 0 {
		return nil
	}

	// Stable sort by count descending: ties keep first-appearance order.
	sort.SliceStable(order, func(i, j int) bool {
		return counts[order[i]] > counts[order[j]]
	})

	total := 0
	for _, id := range order {
		total += counts[id]
	}

	n := min(len(order), TopN)
	out := make([]TypePref, 0, n)
	for _, id := range order[:n] {
		out = append(out, TypePref{
			TypeID: id,
			W:      round4(float64(counts[id]) / float64(total)),
		})
	}
	return out
}

// PreferTags mirrors v11 UserProfileCalcService::calcPreferTags: it counts each
// tag once per distinct vod and returns the TopN most frequent tag names, with
// ties resolved by first appearance (vod id ascending, then the tag's position
// within that vod). vods maps vod id to its ordered tag names; the integrator
// is responsible for deduplicating vods (one entry per watched vod) and for
// pre-trimming / dropping empty names, exactly as v11 fetchVodTags does before
// calcPreferTags runs. It returns nil when no tag is present.
func PreferTags(vods map[int][]string) []string {
	ids := make([]int, 0, len(vods))
	for id := range vods {
		ids = append(ids, id)
	}
	sort.Ints(ids) // ksort by vod id ascending

	counts := make(map[string]int)
	order := make([]string, 0)
	for _, id := range ids {
		for _, tag := range vods[id] {
			if _, seen := counts[tag]; !seen {
				order = append(order, tag)
			}
			counts[tag]++
		}
	}

	if len(order) == 0 {
		return nil
	}

	sort.SliceStable(order, func(i, j int) bool {
		return counts[order[i]] > counts[order[j]]
	})

	if len(order) > TopN {
		order = order[:TopN]
	}
	return order
}

// AvgCompletionRate mirrors v11 UserProfileCalcService::calcAvgCompletionRate:
// the average of min(1, position/duration) over records with Duration > 0,
// rounded to 4 decimals; 0 when no record has a positive duration.
func AvgCompletionRate(records []Record) float64 {
	var sum float64
	n := 0
	for _, r := range records {
		if r.Duration <= 0 {
			continue
		}
		rate := float64(r.Position) / float64(r.Duration)
		if rate > 1 {
			rate = 1
		}
		sum += rate
		n++
	}
	if n == 0 {
		return 0
	}
	return round4(sum / float64(n))
}

// ActivityLevel mirrors v11 UserProfileCalcService::calcActivityLevel: watch
// count >= 16 -> 3, >= 4 -> 2, >= 1 -> 1, else 0.
func ActivityLevel(watchCnt int) int {
	switch {
	case watchCnt >= 16:
		return 3
	case watchCnt >= 4:
		return 2
	case watchCnt >= 1:
		return 1
	default:
		return 0
	}
}

// round4 rounds to 4 decimal places with PHP_ROUND_HALF_UP semantics. All
// inputs here are non-negative fractions, so math.Round (half away from zero)
// matches PHP's round(x, 4) 1:1.
func round4(f float64) float64 {
	return math.Round(f*10000) / 10000
}
