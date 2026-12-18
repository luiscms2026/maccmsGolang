package rebuild

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/query"
)

// TestD04 is the domain acceptance entry for the D04 rebuild slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD04$'). It
// aggregates the card assertions: stale index rows never leak, module=all
// merge order, and the wd/module 422 validation owned by the query package.
func TestD04(t *testing.T) {
	ctx := context.Background()

	t.Run("G01/stale_delisted_or_recycled_rows_never_return", func(t *testing.T) {
		recycled := day(1)
		prov := &fakeProvider{
			hits: map[int8][]Hit{
				MIDVod: {
					{Mid: MIDVod, ID: 1, UpdatedAt: day(10), Status: 1},
					{Mid: MIDVod, ID: 2, UpdatedAt: day(11), Status: 0},
					{Mid: MIDVod, ID: 3, UpdatedAt: day(12), Status: 1, RecycledAt: &recycled},
				},
			},
			rows: map[int8][]Row{
				MIDVod: {
					{Mid: MIDVod, ID: 1, Name: "可见", Status: 1},
					{Mid: MIDVod, ID: 2, Name: "下架", Status: 0},
					{Mid: MIDVod, ID: 3, Name: "回收", Status: 1, RecycledAt: &recycled},
				},
			},
		}
		svc := New(prov)

		ids, err := svc.QueryOrderedIDs(ctx, []string{"vod"}, "x", 0)
		if err != nil {
			t.Fatalf("QueryOrderedIDs: %v", err)
		}
		if want := []OrderedID{{Mid: MIDVod, ID: 1}}; !reflect.DeepEqual(ids, want) {
			t.Fatalf("QueryOrderedIDs = %v, want %v", ids, want)
		}

		// Simulate a stale vod_search/Meili page still listing ids 2 and 3.
		rows, err := svc.FetchRowsForPage(ctx, []OrderedID{
			{Mid: MIDVod, ID: 2},
			{Mid: MIDVod, ID: 1},
			{Mid: MIDVod, ID: 3},
		})
		if err != nil {
			t.Fatalf("FetchRowsForPage: %v", err)
		}
		if len(rows) != 1 || rows[0].ID != 1 || rows[0].Name != "可见" {
			t.Fatalf("FetchRowsForPage = %+v, want only visible row id=1", rows)
		}
	})

	t.Run("G01/module_all_merges_by_updated_desc_mid_asc_id_desc", func(t *testing.T) {
		prov := &fakeProvider{
			hits: map[int8][]Hit{
				MIDVod:     {{Mid: MIDVod, ID: 1, UpdatedAt: day(10), Status: 1}, {Mid: MIDVod, ID: 2, UpdatedAt: day(10), Status: 1}},
				MIDArt:     {{Mid: MIDArt, ID: 9, UpdatedAt: day(10), Status: 1}},
				MIDManga:   {{Mid: MIDManga, ID: 4, UpdatedAt: day(10), Status: 1}},
				MIDTopic:   {{Mid: MIDTopic, ID: 7, UpdatedAt: day(10), Status: 1}},
				MIDActor:   {{Mid: MIDActor, ID: 3, UpdatedAt: day(10), Status: 1}},
				MIDRole:    {{Mid: MIDRole, ID: 5, UpdatedAt: day(10), Status: 1}},
				MIDWebsite: {{Mid: MIDWebsite, ID: 6, UpdatedAt: day(9), Status: 1}},
			},
		}
		got, err := New(prov).QueryOrderedIDs(ctx, Modules, "x", 0)
		if err != nil {
			t.Fatalf("QueryOrderedIDs: %v", err)
		}
		want := []OrderedID{
			{Mid: MIDVod, ID: 2},     // same updated_at/mid: id DESC
			{Mid: MIDVod, ID: 1},     //
			{Mid: MIDArt, ID: 9},     // mid ASC
			{Mid: MIDTopic, ID: 7},   //
			{Mid: MIDActor, ID: 3},   //
			{Mid: MIDRole, ID: 5},    //
			{Mid: MIDManga, ID: 4},   // mid 12 before older website row
			{Mid: MIDWebsite, ID: 6}, // updated_at day(9)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("module=all order = %v, want %v", got, want)
		}
		for _, m := range Modules {
			mid, ok := MidForModule(m)
			if !ok {
				t.Fatalf("module %q missing mid mapping", m)
			}
			if _, called := prov.searchCalls[mid]; !called {
				t.Fatalf("module %q (mid %d) was not live-queried", m, mid)
			}
		}
	})

	t.Run("G01/wd_empty_and_module_foo_are_validation_failed_422", func(t *testing.T) {
		for _, raw := range []map[string]string{
			{"wd": ""},
			{"wd": "   "},
			{"wd": "x", "module": "foo"},
		} {
			_, err := query.NormalizeList(raw, query.ListOptions{})
			if !errors.Is(err, query.ErrValidationFailed) || query.Code(err) != query.CodeValidationFailed {
				t.Fatalf("NormalizeList(%v) err = %v code=%q, want validation_failed", raw, err, query.Code(err))
			}
		}
		got, err := query.NormalizeList(map[string]string{"wd": "x", "module": "all"}, query.ListOptions{})
		if err != nil {
			t.Fatalf("module=all NormalizeList: %v", err)
		}
		if !reflect.DeepEqual(got.Modules, Modules) {
			t.Fatalf("module=all expands to %v, want seven modules %v", got.Modules, Modules)
		}
	})

	t.Run("G01/like_escape_and_default_match_columns", func(t *testing.T) {
		if got, want := LikePattern(`50%_!\`), `%50!%!_!!\%`; got != want {
			t.Fatalf("LikePattern = %q, want %q", got, want)
		}
		for _, m := range Modules {
			if cols := MatchColumns(m); len(cols) == 0 {
				t.Fatalf("MatchColumns(%q) is empty", m)
			}
		}
	})
}
