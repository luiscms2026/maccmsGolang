// Package t15 is the D08 wave-6 integration slice that verifies the pure
// 「画像偏好规范化」 module service/member/profile across the package boundary.
//
// service/member/profile owns only the pure normalization half of v11
// UserProfileCalcService (calcPreferTypes / calcPreferTags /
// calcAvgCompletionRate / calcActivityLevel). The heavy lifting — reading
// window user_record rows, resolving each record's content type_id for mid 1/2
// only, and fetching each distinct vod's ordered tag names — is the
// integrator's job and is out of scope there. That boundary is exactly what
// this slice pins: the fixtures below are shaped like what v11
// fetchWindowStats / fetchVodTags produce (records with resolved TypeID, plus
// the per-vod tag map), and the assertions are the user_profile row the
// command would persist for those inputs.
//
// This slice does NOT re-implement or re-test the individual functions (their
// per-function unit tests live in service/member/profile). It drives all four
// exported functions over one shared, synthetic user window and checks the
// cross-field invariants the v11 command relies on:
//
//   - activity_level is computed from the full type=4 record count, including
//     manga (mid=12, type_id stays 0) and dangling records, which are excluded
//     from prefer_types but still count toward completion and activity
//     (v11: "watch_cnt_window = 窗口内 type=4 记录数，不要求能关联到内容").
//   - prefer_types weights are over the full counted total and, when fewer
//     than TopN distinct types exist, sum to 1.
//   - prefer_tags counts each tag once per distinct vod, ties broken by vod id
//     ascending then tag position, truncated to TopN.
//
// No external service, database or real data is touched; every input is
// synthetic and injected, matching the module's pure contract.
package t15

import (
	"math"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/profile"
)

// rec is a shorthand for a window play record with an already-resolved TypeID.
func rec(typeID, position, duration int) profile.Record {
	return profile.Record{TypeID: typeID, Position: position, Duration: duration}
}

// TestD08 is the D08 member-domain entry for this integration slice. The two
// subtests pin the cross-field user_profile composition and the
// manga-only/no-preference boundary over synthetic v11-shaped fixtures.
func TestD08(t *testing.T) {
	t.Run("calc_profile_composition", testCalcProfileComposition)
	t.Run("manga_only_user_keeps_nil_types_but_nonzero_activity", testMangaOnlyUserKeepsNilTypesButNonZeroActivity)
}

// testCalcProfileComposition drives all four exported functions over one
// synthetic 19-record window (5 resolved vod/art types, 2 manga + 1 dangling
// records that never resolve a type_id) and the corresponding per-vod tag map.
// It asserts the complete user_profile the v11 command would persist, plus the
// cross-field invariants that tie the four values together.
func testCalcProfileComposition(t *testing.T) {
	// 16 records resolve to 5 content types; counts (type 40 and 50 tie at 2,
	// broken by first appearance: 40 at index 3, 50 at index 4). The remaining
	// 3 records have TypeID 0 (2 manga mid=12, 1 dangling rid) — they must be
	// excluded from prefer_types but still count toward completion/activity.
	records := []profile.Record{
		rec(10, 100, 100), // type 10 first appearance
		rec(20, 50, 100),
		rec(30, 25, 100),
		rec(40, 100, 100), // type 40 first appearance
		rec(50, 100, 100), // type 50 first appearance
		rec(10, 100, 100),
		rec(20, 100, 100),
		rec(30, 100, 100),
		rec(40, 50, 100),
		rec(50, 50, 100),
		rec(10, 0, 100),
		rec(20, 100, 100),
		rec(30, 100, 100),
		rec(10, 100, 100),
		rec(20, 100, 100),
		rec(10, 100, 100),
		rec(0, 50, 100),  // manga mid=12 -> type_id stays 0
		rec(0, 100, 100), // manga mid=12 -> type_id stays 0
		rec(0, 150, 100), // dangling rid -> type_id 0; position>duration clamps to 1
	}

	// The distinct vods (mid=1) the same user watched, each mapped to its
	// ordered tag names as v11 fetchVodTags returns them (one entry per distinct
	// vod, trimmed, in content_tag.sort order). 「动作」 appears in 1001/1002/1004
	// and must be counted once per vod (3), not per watch.
	vods := map[int][]string{
		1001: {"动作", "冒险", "动画"},
		1002: {"动作", "喜剧"},
		1003: {"科幻"},
		1004: {"动作", "悬疑"},
		1005: {"爱情"},
	}

	if got := len(records); got != 19 {
		t.Fatalf("fixture watch count = %d, want 19", got)
	}

	// prefer_types: counts 10:5, 20:4, 30:3, 40:2, 50:2 over total 16.
	gotTypes := profile.PreferTypes(records)
	wantTypes := []profile.TypePref{
		{TypeID: 10, W: 0.3125},
		{TypeID: 20, W: 0.25},
		{TypeID: 30, W: 0.1875},
		{TypeID: 40, W: 0.125},
		{TypeID: 50, W: 0.125},
	}
	if len(gotTypes) != len(wantTypes) || len(gotTypes) != profile.TopN {
		t.Fatalf("PreferTypes len = %d, want %d (=TopN): %+v", len(gotTypes), profile.TopN, gotTypes)
	}
	for i := range wantTypes {
		if gotTypes[i] != wantTypes[i] {
			t.Fatalf("PreferTypes[%d] = %+v, want %+v", i, gotTypes[i], wantTypes[i])
		}
	}

	// All five types are kept (no TopN truncation), so the weights — each a
	// share of the full counted total (16) — must sum to exactly 1.
	var weightSum float64
	for _, tp := range gotTypes {
		weightSum += tp.W
	}
	if math.Abs(weightSum-1.0) > 1e-9 {
		t.Fatalf("PreferTypes weight sum = %v, want 1.0", weightSum)
	}

	// prefer_tags: 动作 x3, then the 1-count tags in first-appearance order
	// (vod id ascending, then tag position), truncated to TopN=5.
	gotTags := profile.PreferTags(vods)
	wantTags := []string{"动作", "冒险", "动画", "喜剧", "科幻"}
	if len(gotTags) != len(wantTags) {
		t.Fatalf("PreferTags len = %d, want %d: %v", len(gotTags), len(wantTags), gotTags)
	}
	for i := range wantTags {
		if gotTags[i] != wantTags[i] {
			t.Fatalf("PreferTags[%d] = %q, want %q", i, gotTags[i], wantTags[i])
		}
	}

	// avg_completion_rate over all 19 records (manga/dangling included, the
	// dangling one clamped from 150/100 to 1.0): sum 15.25 / 19 -> 0.8026.
	if got := profile.AvgCompletionRate(records); got != 0.8026 {
		t.Fatalf("AvgCompletionRate = %v, want 0.8026", got)
	}

	// activity_level is driven by the full watch count (19 >= 16 -> 3), even
	// though only 16 records contributed to prefer_types.
	if got := profile.ActivityLevel(len(records)); got != 3 {
		t.Fatalf("ActivityLevel(19) = %d, want 3", got)
	}
}

// testMangaOnlyUserKeepsNilTypesButNonZeroActivity pins the v11 rule that
// watch_cnt_window counts every type=4 record regardless of content
// resolvability: a user who only watched manga (mid=12, type_id never
// resolves) must end up with nil prefer_types/prefer_tags yet a computed
// avg_completion_rate and a non-zero activity_level.
func testMangaOnlyUserKeepsNilTypesButNonZeroActivity(t *testing.T) {
	records := []profile.Record{
		rec(0, 50, 100),  // manga -> type_id 0
		rec(0, 100, 100), // manga -> type_id 0
		rec(0, 25, 100),  // manga -> type_id 0
	}

	if got := profile.PreferTypes(records); got != nil {
		t.Fatalf("PreferTypes(manga only) = %+v, want nil", got)
	}
	if got := profile.PreferTags(map[int][]string{}); got != nil {
		t.Fatalf("PreferTags(no vods) = %v, want nil", got)
	}

	// (0.5 + 1.0 + 0.25) / 3 = 1.75 / 3 -> 0.5833.
	if got := profile.AvgCompletionRate(records); got != 0.5833 {
		t.Fatalf("AvgCompletionRate = %v, want 0.5833", got)
	}

	// 3 watches -> activity_level 1, even with nil preference lists.
	if got := profile.ActivityLevel(len(records)); got != 1 {
		t.Fatalf("ActivityLevel(3) = %d, want 1", got)
	}
}
