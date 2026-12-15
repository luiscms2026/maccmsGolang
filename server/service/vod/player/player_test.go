package player

import (
	"reflect"
	"testing"
)

func TestStatusEnabled(t *testing.T) {
	if StatusDisabled.Enabled() {
		t.Fatal("StatusDisabled.Enabled() = true, want false")
	}
	if !StatusEnabled.Enabled() {
		t.Fatal("StatusEnabled.Enabled() = false, want true")
	}
	if Status(2).Enabled() || Status(-1).Enabled() {
		t.Fatal("out-of-range status must not be enabled")
	}
}

func TestIsValidCode(t *testing.T) {
	cases := []struct {
		code string
		want bool
	}{
		{"dplayer", true},
		{"DPLAYER", true},
		{"123", true}, // pure digits are pattern-valid (normalized to "123_" at write)
		{"abc-def_9", true},
		{"a", true},
		{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", true},   // 30 chars
		{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", false}, // 31 chars
		{"", false},
		{"ab.cd", false},
		{"ab cd", false},
		{"ab/cd", false},
		{"中文", false},
	}
	for _, c := range cases {
		if got := IsValidCode(c.code); got != c.want {
			t.Errorf("IsValidCode(%q) = %v, want %v", c.code, got, c.want)
		}
	}
}

func TestEnabledFiltersDisabled(t *testing.T) {
	entries := []Entry{
		{Code: "a", Status: StatusEnabled, Sort: 10},
		{Code: "b", Status: StatusDisabled, Sort: 20},
		{Code: "c", Status: StatusEnabled, Sort: 5},
		{Code: "d", Status: Status(2), Sort: 30}, // out-of-range → not enabled
	}
	got := Enabled(entries)
	want := map[string]Player{
		"a": {Code: "a", Sort: 10},
		"c": {Code: "c", Sort: 5},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Enabled() = %#v, want %#v", got, want)
	}
}

func TestEnabledEmpty(t *testing.T) {
	if got := Enabled(nil); len(got) != 0 {
		t.Fatalf("Enabled(nil) = %#v, want empty map", got)
	}
}

func TestMatchDropsUnmatchedAndDisabled(t *testing.T) {
	sources := []Source{
		{SID: 1, Flag: "a"},
		{SID: 2, Flag: "missing"}, // no enabled player
		{SID: 3, Flag: "c"},       // player exists but disabled
	}
	players := Enabled([]Entry{
		{Code: "a", Status: StatusEnabled, Sort: 9},
		{Code: "b", Status: StatusEnabled, Sort: 1},  // not referenced
		{Code: "c", Status: StatusDisabled, Sort: 1}, // disabled → not in map
	})
	got := Match(sources, players, false)
	// Only sid 1 survives (sid 2 missing, sid 3 disabled). Order = sid asc.
	if len(got) != 1 || got[0].SID != 1 || got[0].Flag != "a" {
		t.Fatalf("Match() = %#v, want single sid=1 flag=a", got)
	}
	if got[0].Player.Code != "a" || got[0].Player.Sort != 9 {
		t.Fatalf("Match() player = %#v, want {a 9}", got[0].Player)
	}
}

func TestMatchKeepsSIDOrderWhenPlayerSortOff(t *testing.T) {
	sources := []Source{
		{SID: 5, Flag: "b"},
		{SID: 2, Flag: "a"},
		{SID: 9, Flag: "c"},
	}
	players := Enabled([]Entry{
		{Code: "a", Status: StatusEnabled, Sort: 100},
		{Code: "b", Status: StatusEnabled, Sort: 1},
		{Code: "c", Status: StatusEnabled, Sort: 50},
	})
	got := Match(sources, players, false)
	if want := []int{2, 5, 9}; !reflect.DeepEqual(sidsOf(got), want) {
		t.Fatalf("Match(playerSort=false) sids = %v, want %v (sid asc, player sort ignored)", sidsOf(got), want)
	}
}

func TestMatchReordersByPlayerSort(t *testing.T) {
	sources := []Source{
		{SID: 1, Flag: "a"},
		{SID: 2, Flag: "b"},
		{SID: 3, Flag: "c"},
	}
	players := Enabled([]Entry{
		{Code: "a", Status: StatusEnabled, Sort: 30},
		{Code: "b", Status: StatusEnabled, Sort: 10},
		{Code: "c", Status: StatusEnabled, Sort: 20},
	})
	got := Match(sources, players, true)
	// sort asc: b(10), c(20), a(30) → sids 2,3,1.
	if want := []int{2, 3, 1}; !reflect.DeepEqual(sidsOf(got), want) {
		t.Fatalf("Match(playerSort=true) sids = %v, want %v", sidsOf(got), want)
	}
}

func TestMatchPlayerSortTieBreaksBySID(t *testing.T) {
	sources := []Source{
		{SID: 9, Flag: "a"},
		{SID: 1, Flag: "b"},
		{SID: 5, Flag: "c"},
	}
	players := Enabled([]Entry{
		{Code: "a", Status: StatusEnabled, Sort: 7},
		{Code: "b", Status: StatusEnabled, Sort: 7},
		{Code: "c", Status: StatusEnabled, Sort: 7},
	})
	got := Match(sources, players, true)
	if want := []int{1, 5, 9}; !reflect.DeepEqual(sidsOf(got), want) {
		t.Fatalf("Match(sort tie) sids = %v, want %v (sid asc)", sidsOf(got), want)
	}
}

func TestMatchSingleSourceNoReorder(t *testing.T) {
	// v11: player_sort only applies when count($result) > 1.
	sources := []Source{{SID: 4, Flag: "a"}}
	players := Enabled([]Entry{{Code: "a", Status: StatusEnabled, Sort: 999}})
	got := Match(sources, players, true)
	if len(got) != 1 || got[0].SID != 4 {
		t.Fatalf("Match(single) = %#v, want sid=4", got)
	}
}

func TestMatchEmpty(t *testing.T) {
	if got := Match(nil, nil, true); len(got) != 0 {
		t.Fatalf("Match(nil) = %#v, want empty", got)
	}
}

func TestMatchCaseSensitiveCode(t *testing.T) {
	// v11 exact-match quirk: array_column keys by stored code and lookup is a
	// case-sensitive PHP map key, so a flag whose case differs does not match.
	sources := []Source{{SID: 1, Flag: "dplayer"}}
	players := Enabled([]Entry{{Code: "DPlayer", Status: StatusEnabled, Sort: 1}})
	if got := Match(sources, players, false); len(got) != 0 {
		t.Fatalf("Match(case mismatch) = %#v, want empty (exact code match)", got)
	}
}

func TestOrderSids(t *testing.T) {
	got := OrderSids(map[int]int{1: 30, 2: 10, 3: 20, 4: 10})
	if want := []int{2, 4, 3, 1}; !reflect.DeepEqual(got, want) {
		t.Fatalf("OrderSids() = %v, want %v", got, want)
	}
}

func TestOrderSidsEmpty(t *testing.T) {
	if got := OrderSids(nil); len(got) != 0 {
		t.Fatalf("OrderSids(nil) = %v, want empty", got)
	}
}

// sidsOf extracts the SIDs of a matched list in order.
func sidsOf(matched []Matched) []int {
	out := make([]int, len(matched))
	for i, m := range matched {
		out[i] = m.SID
	}
	return out
}
