package history

import (
	"context"
	"reflect"
	"testing"
)

// TestD04 is the domain acceptance entry for the D04 history slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD04$'). It
// aggregates the card assertions from inventory.json#D04.gaps[6] and the
// 04-search.md G7 history clauses: a guest's history is always empty and its
// clear is a 204 no-op, and clearing a member's history empties it.
func TestD04(t *testing.T) {
	ctx := context.Background()

	t.Run("G07/member_clear_empties_history", func(t *testing.T) {
		repo := &fakeRepo{rows: map[int64][]Row{
			7: {
				{ID: 1, Keyword: "vod-a", Mid: 1, Lang: "en"},
				{ID: 2, Keyword: "art-b", Mid: 2, Lang: "zh"},
				{ID: 3, Keyword: "vod-a", Mid: 1, Lang: "ja"},
			},
		}}
		svc := New(repo)

		// Before clear: de-duplicated (vod-a appears once with its latest row),
		// ordered by MAX(id) DESC.
		got, err := svc.UserHistory(ctx, 7, DefaultLimit)
		if err != nil {
			t.Fatalf("UserHistory: %v", err)
		}
		want := []Item{
			{Keyword: "vod-a", Mid: 1, Lang: "ja"},
			{Keyword: "art-b", Mid: 2, Lang: "zh"},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("UserHistory before clear = %+v, want %+v", got, want)
		}

		if err := svc.ClearUserHistory(ctx, 7); err != nil {
			t.Fatalf("ClearUserHistory: %v", err)
		}

		got, err = svc.UserHistory(ctx, 7, DefaultLimit)
		if err != nil {
			t.Fatalf("UserHistory after clear: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("UserHistory after clear = %+v, want empty", got)
		}
	})

	t.Run("G07/guest_history_is_always_empty", func(t *testing.T) {
		repo := &fakeRepo{rows: map[int64][]Row{
			0: {{ID: 1, Keyword: "should-not-be-read"}},
		}}
		svc := New(repo)

		for _, uid := range []int64{0, -1} {
			got, err := svc.UserHistory(ctx, uid, DefaultLimit)
			if err != nil {
				t.Fatalf("UserHistory(%d): %v", uid, err)
			}
			if len(got) != 0 {
				t.Fatalf("UserHistory(%d) = %+v, want empty", uid, got)
			}
		}
		if len(repo.rowsCalls) != 0 {
			t.Fatalf("guest UserHistory touched repo: %v", repo.rowsCalls)
		}
	})

	t.Run("G07/guest_clear_is_204_noop", func(t *testing.T) {
		repo := &fakeRepo{rows: map[int64][]Row{
			0: {{ID: 1, Keyword: "must-survive"}},
		}}
		svc := New(repo)

		// The HTTP adapter maps a nil error on the guest path to 204 without
		// deleting anything. The repository must not be consulted.
		if err := svc.ClearUserHistory(ctx, 0); err != nil {
			t.Fatalf("ClearUserHistory(0): %v", err)
		}
		if len(repo.clearCalls) != 0 {
			t.Fatalf("guest ClearUserHistory touched repo: %v", repo.clearCalls)
		}
		if _, ok := repo.rows[0]; !ok {
			t.Fatal("guest clear must not delete any row")
		}
	})

	t.Run("G07/member_history_dedup_maxid_desc_20", func(t *testing.T) {
		// More than 20 distinct keywords: only the 20 most recent survive,
		// ordered by MAX(id) DESC. The keyword encodes its id ('a'+i has id
		// i+1), so id-DESC means keyword-DESC ('y' down to 'f').
		repo := &fakeRepo{rows: map[int64][]Row{9: make([]Row, 25)}}
		for i := range repo.rows[9] {
			repo.rows[9][i] = Row{ID: int64(i + 1), Keyword: string(rune('a' + i))}
		}
		svc := New(repo)

		got, err := svc.UserHistory(ctx, 9, DefaultLimit)
		if err != nil {
			t.Fatalf("UserHistory: %v", err)
		}
		if len(got) != DefaultLimit {
			t.Fatalf("UserHistory len = %d, want %d", len(got), DefaultLimit)
		}
		if got[0].Keyword != "y" || got[DefaultLimit-1].Keyword != "f" {
			t.Fatalf("UserHistory first/last keyword = %q/%q, want %q/%q",
				got[0].Keyword, got[DefaultLimit-1].Keyword, "y", "f")
		}
		for i := 1; i < len(got); i++ {
			if got[i-1].Keyword[0] <= got[i].Keyword[0] {
				t.Fatalf("UserHistory not strictly id-DESC at %d: %q <= %q",
					i, got[i-1].Keyword, got[i].Keyword)
			}
		}
	})
}
