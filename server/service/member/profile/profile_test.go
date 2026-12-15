package profile

import "testing"

// The expectations below are transcribed from v11's
// tests/Feature/UserProfileCalcCommandTest.php and
// tests/Feature/UserProfileV10Issue737Test.php (read-only reference; not run),
// with synthetic data only.

func TestPreferTypesExactWeights(t *testing.T) {
	// 3 type A + 2 type B + 1 dangling (unresolved type_id=0) record.
	records := []Record{
		{TypeID: 11, Position: 100, Duration: 100},
		{TypeID: 11, Position: 50, Duration: 100},
		{TypeID: 11, Position: 100, Duration: 100},
		{TypeID: 22, Position: 25, Duration: 100},
		{TypeID: 22, Position: 0, Duration: 100},
		{TypeID: 0, Position: 10, Duration: 20},
	}

	got := PreferTypes(records)
	want := []TypePref{{TypeID: 11, W: 0.6}, {TypeID: 22, W: 0.4}}
	if len(got) != len(want) {
		t.Fatalf("PreferTypes len = %d, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("PreferTypes[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestPreferTypesTiesKeepFirstAppearance(t *testing.T) {
	// C appears twice, A and B once each; A precedes B in input order.
	records := []Record{
		{TypeID: 1}, {TypeID: 2}, {TypeID: 3}, {TypeID: 3},
	}
	got := PreferTypes(records)
	want := []TypePref{{TypeID: 3, W: 0.5}, {TypeID: 1, W: 0.25}, {TypeID: 2, W: 0.25}}
	if len(got) != len(want) {
		t.Fatalf("PreferTypes len = %d, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("PreferTypes[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestPreferTypesSkipsNonPositive(t *testing.T) {
	// manga (never resolves type_id) and dangling records must be excluded.
	records := []Record{{TypeID: 0}, {TypeID: -1}, {TypeID: 0}, {TypeID: 7}}
	got := PreferTypes(records)
	if len(got) != 1 || got[0] != (TypePref{TypeID: 7, W: 1}) {
		t.Fatalf("PreferTypes = %+v, want [{7 1}]", got)
	}
}

func TestPreferTypesTopNAndFullTotal(t *testing.T) {
	// 7 distinct types; only top 5 kept, but each w is over the full total.
	// counts: 1,1,1,1,1,1,4 (type 70 appears 4 times).
	records := make([]Record, 0, 10)
	for id := 1; id <= 6; id++ {
		records = append(records, Record{TypeID: id})
	}
	for i := 0; i < 4; i++ {
		records = append(records, Record{TypeID: 70})
	}

	got := PreferTypes(records)
	if len(got) != TopN {
		t.Fatalf("PreferTypes len = %d, want %d: %+v", len(got), TopN, got)
	}
	// First must be the 4-count type (w = 4/10 = 0.4); the four 1-count types
	// that follow keep their first-appearance order.
	if got[0] != (TypePref{TypeID: 70, W: 0.4}) {
		t.Fatalf("PreferTypes[0] = %+v, want {70 0.4}", got[0])
	}
	for i := 1; i < TopN; i++ {
		if got[i] != (TypePref{TypeID: i, W: 0.1}) {
			t.Fatalf("PreferTypes[%d] = %+v, want {%d 0.1}", i, got[i], i)
		}
	}
}

func TestPreferTypesNilOnEmpty(t *testing.T) {
	if got := PreferTypes(nil); got != nil {
		t.Fatalf("PreferTypes(nil) = %+v, want nil", got)
	}
	if got := PreferTypes([]Record{{TypeID: 0}}); got != nil {
		t.Fatalf("PreferTypes(all dangling) = %+v, want nil", got)
	}
}

func TestPreferTagsExactOrderAndDedup(t *testing.T) {
	// issue #737 E4: A x3, B x2, C..G x1, take top 5 with ties by first
	// appearance (vod id ascending, then tag order).
	u := ""
	vods := map[int][]string{
		1: {"A" + u, "B" + u, "C" + u},
		2: {"A" + u, "B" + u, "D" + u},
		3: {"A" + u, "E" + u},
		4: {"F" + u, "G" + u},
	}

	got := PreferTags(vods)
	want := []string{"A", "B", "C", "D", "E"}
	if len(got) != len(want) {
		t.Fatalf("PreferTags len = %d, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("PreferTags[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestPreferTagsTieByVodThenTagOrder(t *testing.T) {
	// Tags X and Y each appear once; X belongs to a later vod but the tie is
	// broken by first appearance (vod id ascending, then tag position).
	vods := map[int][]string{
		10: {"first"},
		5:  {"second"},
	}
	got := PreferTags(vods)
	want := []string{"second", "first"} // vod 5 before vod 10
	if len(got) != len(want) {
		t.Fatalf("PreferTags len = %d, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("PreferTags[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestPreferTagsTopN(t *testing.T) {
	vods := map[int][]string{
		1: {"t0"},
		2: {"t1"},
		3: {"t2"},
		4: {"t3"},
		5: {"t4"},
		6: {"t5"},
	}
	got := PreferTags(vods)
	if len(got) != TopN {
		t.Fatalf("PreferTags len = %d, want %d: %+v", len(got), TopN, got)
	}
	want := []string{"t0", "t1", "t2", "t3", "t4"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("PreferTags[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestPreferTagsNilOnEmpty(t *testing.T) {
	if got := PreferTags(nil); got != nil {
		t.Fatalf("PreferTags(nil) = %+v, want nil", got)
	}
	if got := PreferTags(map[int][]string{1: {}}); got != nil {
		t.Fatalf("PreferTags(empty vod) = %+v, want nil", got)
	}
}

func TestAvgCompletionRate(t *testing.T) {
	records := []Record{
		{Position: 100, Duration: 100},
		{Position: 50, Duration: 100},
		{Position: 100, Duration: 100},
		{Position: 25, Duration: 100},
		{Position: 0, Duration: 100},
		{Position: 10, Duration: 20},
	}
	// (1.0+0.5+1.0+0.25+0+0.5)/6 = 3.25/6 -> 0.5417.
	if got := AvgCompletionRate(records); got != 0.5417 {
		t.Fatalf("AvgCompletionRate = %v, want 0.5417", got)
	}
}

func TestAvgCompletionRateClampAndSkip(t *testing.T) {
	// position > duration clamps to 1; duration <= 0 records are skipped.
	records := []Record{
		{Position: 150, Duration: 100}, // -> 1.0
		{Position: 5, Duration: 0},     // skipped
	}
	if got := AvgCompletionRate(records); got != 1 {
		t.Fatalf("AvgCompletionRate = %v, want 1", got)
	}
	if got := AvgCompletionRate([]Record{{Position: 5, Duration: 0}}); got != 0 {
		t.Fatalf("AvgCompletionRate(all zero duration) = %v, want 0", got)
	}
	if got := AvgCompletionRate(nil); got != 0 {
		t.Fatalf("AvgCompletionRate(nil) = %v, want 0", got)
	}
}

func TestActivityLevelBoundaries(t *testing.T) {
	cases := []struct {
		watch int
		want  int
	}{
		{0, 0}, {1, 1}, {3, 1}, {4, 2}, {15, 2}, {16, 3}, {100, 3},
	}
	for _, c := range cases {
		if got := ActivityLevel(c.watch); got != c.want {
			t.Fatalf("ActivityLevel(%d) = %d, want %d", c.watch, got, c.want)
		}
	}
}
