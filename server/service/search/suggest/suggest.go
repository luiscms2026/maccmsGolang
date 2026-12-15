// Package suggest implements the D04 search-suggest ranking slice for
// `GET /api/search/suggest`: candidate de-duplication, the per-module top-N
// selection and the cross-module merge sort that turn a flat list of
// search-suggest candidates into the final ordered, de-duplicated, limited
// list (v11 SearchService::orderSuggestIds,
// app/common/service/SearchService.php:1068).
//
// It owns exactly the rules named in the task — de-duplication, the
// per-module limit and the `suggest_order` sort (popular vs id) — and nothing
// else. A candidate is identified by {mid, id}: mid is the content module id
// (1=vod, 2=art, 3=topic, 8=actor, 9=role, 11=website, 12=manga) and id is the
// content row id in that module's table.
//
// The package is self-contained and side-effect free. Persistence is expressed
// through the Provider interface (see service.go) so the integrator can plug
// the content tables without editing this package; until then tests run against
// a synthetic in-memory provider. No database, cache or network is touched.
//
// Out of scope here and left to the integrator: the `wd` minimum-length gate,
// the (IP, visitor) rate limit, the Meili gateway and its fallback, the
// `max(30, suggest_cache_sec)` cache, the `module` name -> mid resolution and
// the final item formatting (v11 formatSuggestItem). Those live in the full
// SearchService wiring; this slice only owns the deterministic de-dupe / limit
// / sort core over an already-resolved `{mid, id}` candidate list.
package suggest

import "sort"

// Order selects the suggestion sort mode (v11 search.suggest_order). OrderID
// sorts by id DESC; any other value — including the zero value — sorts by
// popularity (hits_month DESC, updated_at DESC, id DESC), matching v11's
// "id" vs "popular" config switch where only the literal "id" selects id order.
type Order string

const (
	// OrderID mirrors suggest_order=id: id DESC, mid ASC.
	OrderID Order = "id"
	// OrderPopular mirrors suggest_order=popular (the default):
	// hits_month DESC, updated_at DESC, id DESC, mid ASC.
	OrderPopular Order = "popular"
)

// Candidate is one de-duplicated suggestion target {mid, id}. Mid is the
// content module id (1=vod, 2=art, 3=topic, 8=actor, 9=role, 11=website,
// 12=manga); ID is the content row id within that module.
type Candidate struct {
	Mid int8
	ID  int32
}

// Row is one visible suggestion row (status=1 AND recycled_at IS NULL, plus the
// module type-visibility filter applied by the adapter) carrying the sort keys
// orderSuggestIds needs. UpdatedAt is the SQL datetime string
// ("2006-01-02 15:04:05"); it is compared lexicographically exactly as v11
// compares the string in usort (the fixed-width, zero-padded format makes that
// equivalent to chronological order).
type Row struct {
	Mid       int8
	ID        int32
	HitsMonth int64
	UpdatedAt string
}

// Dedupe removes duplicate {Mid, ID} pairs, preserving first-occurrence order.
// It mirrors the de-duplication v11 gets for free from `id IN (...)` inside
// orderSuggestIds: a candidate list that repeats a {mid, id} pair contributes
// that pair at most once. A nil or empty input yields an empty (non-nil) slice.
func Dedupe(candidates []Candidate) []Candidate {
	seen := make(map[Candidate]struct{}, len(candidates))
	out := make([]Candidate, 0, len(candidates))
	for _, c := range candidates {
		if _, dup := seen[c]; dup {
			continue
		}
		seen[c] = struct{}{}
		out = append(out, c)
	}
	return out
}

// Rank orders visible rows and returns at most limit candidates, mirroring the
// post-fetch half of v11 orderSuggestIds:
//
//   - rows are grouped by Mid; each module is sorted by order and only its top
//     limit rows survive (the per-module `LIMIT $limit` in v11's SQL);
//   - the per-module survivors are merged and sorted again by the same order
//     with Mid ASC as the final tiebreak (the cross-module usort);
//   - the result is truncated to limit.
//
// The final Mid-ASC tiebreak keeps the order total (the {mid, id} pair is
// unique), so the result is deterministic regardless of map iteration order.
// limit < 1 yields an empty result, mirroring v11 `LIMIT 0`. Rows must already
// be unique per {mid, id} (the Provider contract guarantees this; v11 gets the
// same guarantee from `id IN (...)`).
func Rank(rows []Row, order Order, limit int) []Candidate {
	if limit < 1 {
		return []Candidate{}
	}

	byMid := make(map[int8][]Row, len(rows))
	for _, r := range rows {
		byMid[r.Mid] = append(byMid[r.Mid], r)
	}

	merged := make([]Row, 0, len(rows))
	for _, group := range byMid {
		sort.Slice(group, func(i, j int) bool { return orderLess(order, group[i], group[j]) })
		if len(group) > limit {
			group = group[:limit]
		}
		merged = append(merged, group...)
	}

	sort.Slice(merged, func(i, j int) bool { return orderLess(order, merged[i], merged[j]) })
	if len(merged) > limit {
		merged = merged[:limit]
	}

	out := make([]Candidate, len(merged))
	for i, r := range merged {
		out[i] = Candidate{Mid: r.Mid, ID: r.ID}
	}
	return out
}

// orderLess is the v11 suggest comparator. For popular order the keys are
// hits_month DESC, updated_at DESC, id DESC, mid ASC; for id order they are
// id DESC, mid ASC. Within one module the mid tiebreak is a no-op, so the same
// comparator serves both the per-module sort and the cross-module merge.
func orderLess(order Order, a, b Row) bool {
	if order == OrderID {
		if a.ID != b.ID {
			return a.ID > b.ID
		}
		return a.Mid < b.Mid
	}
	if a.HitsMonth != b.HitsMonth {
		return a.HitsMonth > b.HitsMonth
	}
	if a.UpdatedAt != b.UpdatedAt {
		return a.UpdatedAt > b.UpdatedAt
	}
	if a.ID != b.ID {
		return a.ID > b.ID
	}
	return a.Mid < b.Mid
}
