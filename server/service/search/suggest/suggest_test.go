package suggest

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestDedupeRemovesDuplicatePairs(t *testing.T) {
	in := []Candidate{
		{Mid: 1, ID: 1},
		{Mid: 1, ID: 2},
		{Mid: 1, ID: 1}, // duplicate of first
		{Mid: 1, ID: 2}, // duplicate
		{Mid: 1, ID: 3},
	}
	want := []Candidate{
		{Mid: 1, ID: 1},
		{Mid: 1, ID: 2},
		{Mid: 1, ID: 3},
	}
	if got := Dedupe(in); !reflect.DeepEqual(got, want) {
		t.Fatalf("Dedupe = %v, want %v", got, want)
	}
}

func TestDedupeKeepsSameIDAcrossMids(t *testing.T) {
	// {mid,id} is the identity, so the same content id in different modules is
	// two distinct candidates and must both survive.
	in := []Candidate{
		{Mid: 1, ID: 5},
		{Mid: 2, ID: 5},
		{Mid: 1, ID: 5},
	}
	want := []Candidate{
		{Mid: 1, ID: 5},
		{Mid: 2, ID: 5},
	}
	if got := Dedupe(in); !reflect.DeepEqual(got, want) {
		t.Fatalf("Dedupe = %v, want %v", got, want)
	}
}

func TestDedupeEmptyInput(t *testing.T) {
	if got := Dedupe(nil); len(got) != 0 {
		t.Fatalf("Dedupe(nil) = %v, want empty", got)
	}
	if got := Dedupe([]Candidate{}); len(got) != 0 {
		t.Fatalf("Dedupe([]) = %v, want empty", got)
	}
}

func TestRankPopularOrder(t *testing.T) {
	rows := []Row{
		{Mid: 1, ID: 1, HitsMonth: 10, UpdatedAt: "2024-01-01 00:00:00"},
		{Mid: 1, ID: 2, HitsMonth: 10, UpdatedAt: "2024-01-02 00:00:00"},
		{Mid: 2, ID: 5, HitsMonth: 20, UpdatedAt: "2024-01-01 00:00:00"},
		{Mid: 2, ID: 6, HitsMonth: 20, UpdatedAt: "2024-01-01 00:00:00"},
	}
	want := []Candidate{
		{Mid: 2, ID: 6}, // hits 20, id 6 > 5
		{Mid: 2, ID: 5}, // hits 20
		{Mid: 1, ID: 2}, // hits 10, updated 01-02
		{Mid: 1, ID: 1}, // hits 10, updated 01-01
	}
	if got := Rank(rows, OrderPopular, 10); !reflect.DeepEqual(got, want) {
		t.Fatalf("Rank(popular) = %v, want %v", got, want)
	}
}

func TestRankIDOrder(t *testing.T) {
	rows := []Row{
		{Mid: 2, ID: 7, HitsMonth: 1, UpdatedAt: "2024-01-01 00:00:00"},
		{Mid: 1, ID: 7, HitsMonth: 99, UpdatedAt: "2024-01-01 00:00:00"},
		{Mid: 1, ID: 9, HitsMonth: 1, UpdatedAt: "2024-01-01 00:00:00"},
		{Mid: 2, ID: 3, HitsMonth: 50, UpdatedAt: "2024-01-01 00:00:00"},
	}
	// id order ignores hits_month entirely: id DESC, then mid ASC.
	want := []Candidate{
		{Mid: 1, ID: 9},
		{Mid: 1, ID: 7},
		{Mid: 2, ID: 7},
		{Mid: 2, ID: 3},
	}
	if got := Rank(rows, OrderID, 10); !reflect.DeepEqual(got, want) {
		t.Fatalf("Rank(id) = %v, want %v", got, want)
	}
}

func TestRankMidAscTiebreak(t *testing.T) {
	// Equal hits, updated_at and id across two modules: mid ASC decides.
	rows := []Row{
		{Mid: 2, ID: 7, HitsMonth: 5, UpdatedAt: "2024-01-01 00:00:00"},
		{Mid: 1, ID: 7, HitsMonth: 5, UpdatedAt: "2024-01-01 00:00:00"},
	}
	want := []Candidate{
		{Mid: 1, ID: 7},
		{Mid: 2, ID: 7},
	}
	if got := Rank(rows, OrderPopular, 10); !reflect.DeepEqual(got, want) {
		t.Fatalf("Rank(mid tiebreak) = %v, want %v", got, want)
	}
}

func TestRankLimitsToLimit(t *testing.T) {
	rows := []Row{
		{Mid: 1, ID: 1, HitsMonth: 100, UpdatedAt: "2024-01-01 00:00:00"},
		{Mid: 1, ID: 2, HitsMonth: 90, UpdatedAt: "2024-01-01 00:00:00"},
		{Mid: 2, ID: 3, HitsMonth: 80, UpdatedAt: "2024-01-01 00:00:00"},
		{Mid: 2, ID: 4, HitsMonth: 70, UpdatedAt: "2024-01-01 00:00:00"},
	}
	want := []Candidate{
		{Mid: 1, ID: 1},
		{Mid: 1, ID: 2},
	}
	if got := Rank(rows, OrderPopular, 2); !reflect.DeepEqual(got, want) {
		t.Fatalf("Rank(limit=2) = %v, want %v", got, want)
	}
}

func TestRankLimitBelowOneIsEmpty(t *testing.T) {
	rows := []Row{{Mid: 1, ID: 1, HitsMonth: 1, UpdatedAt: "2024-01-01 00:00:00"}}
	if got := Rank(rows, OrderPopular, 0); len(got) != 0 {
		t.Fatalf("Rank(limit=0) = %v, want empty", got)
	}
}

func TestRankUpdatedAtComparedLexicographically(t *testing.T) {
	// Same hits, same id order impossible within a module, so exercise the
	// updated_at tiebreak directly: the later date string wins.
	rows := []Row{
		{Mid: 1, ID: 1, HitsMonth: 10, UpdatedAt: "2024-01-01 00:00:00"},
		{Mid: 1, ID: 2, HitsMonth: 10, UpdatedAt: "2024-01-03 00:00:00"},
		{Mid: 1, ID: 3, HitsMonth: 10, UpdatedAt: "2024-01-02 00:00:00"},
	}
	want := []Candidate{
		{Mid: 1, ID: 2}, // 01-03
		{Mid: 1, ID: 3}, // 01-02
		{Mid: 1, ID: 1}, // 01-01
	}
	if got := Rank(rows, OrderPopular, 10); !reflect.DeepEqual(got, want) {
		t.Fatalf("Rank(updated_at) = %v, want %v", got, want)
	}
}

// fakeProvider is an in-memory Provider that also records the ids it was asked
// for, so the contract test can assert de-duplication happened before fetch.
type fakeProvider struct {
	rows  map[int8][]Row
	calls map[int8][]int32
	err   error
}

func (f *fakeProvider) Rows(_ context.Context, mid int8, ids []int32) ([]Row, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.calls == nil {
		f.calls = map[int8][]int32{}
	}
	f.calls[mid] = append([]int32(nil), ids...)

	want := make(map[int32]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	var out []Row
	for _, r := range f.rows[mid] {
		if want[r.ID] {
			out = append(out, r)
		}
	}
	return out, nil
}

func TestSuggestDedupesFetchesAndRanks(t *testing.T) {
	prov := &fakeProvider{
		rows: map[int8][]Row{
			1: {
				{Mid: 1, ID: 1, HitsMonth: 100, UpdatedAt: "2024-01-01 00:00:00"},
				{Mid: 1, ID: 2, HitsMonth: 90, UpdatedAt: "2024-01-01 00:00:00"},
			},
			2: {
				{Mid: 2, ID: 10, HitsMonth: 80, UpdatedAt: "2024-01-01 00:00:00"},
			},
		},
	}
	svc := New(prov)

	candidates := []Candidate{
		{Mid: 1, ID: 1},
		{Mid: 1, ID: 1}, // duplicate
		{Mid: 1, ID: 2},
		{Mid: 2, ID: 10},
	}
	got, err := svc.Suggest(context.Background(), candidates, OrderPopular, 2)
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	want := []Candidate{
		{Mid: 1, ID: 1},
		{Mid: 1, ID: 2},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Suggest = %v, want %v", got, want)
	}

	// The provider must have received de-duplicated ids, preserving order.
	if want, got := []int32{1, 2}, prov.calls[1]; !reflect.DeepEqual(got, want) {
		t.Fatalf("provider ids for mid 1 = %v, want %v", got, want)
	}
	if want, got := []int32{10}, prov.calls[2]; !reflect.DeepEqual(got, want) {
		t.Fatalf("provider ids for mid 2 = %v, want %v", got, want)
	}
}

func TestSuggestClampsLimitToOne(t *testing.T) {
	prov := &fakeProvider{
		rows: map[int8][]Row{
			1: {
				{Mid: 1, ID: 1, HitsMonth: 100, UpdatedAt: "2024-01-01 00:00:00"},
				{Mid: 1, ID: 2, HitsMonth: 90, UpdatedAt: "2024-01-01 00:00:00"},
			},
		},
	}
	svc := New(prov)
	got, err := svc.Suggest(context.Background(), []Candidate{{Mid: 1, ID: 1}, {Mid: 1, ID: 2}}, OrderPopular, 0)
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	// limit 0 mirrors buildSuggest's max(1, suggest_limit): still one result.
	want := []Candidate{{Mid: 1, ID: 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Suggest(limit=0) = %v, want %v", got, want)
	}
}

func TestSuggestPropagatesProviderError(t *testing.T) {
	prov := &fakeProvider{err: errors.New("db down")}
	svc := New(prov)
	_, err := svc.Suggest(context.Background(), []Candidate{{Mid: 1, ID: 1}}, OrderPopular, 10)
	if err == nil {
		t.Fatal("Suggest: expected provider error, got nil")
	}
}

func TestSuggestEmptyCandidates(t *testing.T) {
	prov := &fakeProvider{rows: map[int8][]Row{}}
	svc := New(prov)
	got, err := svc.Suggest(context.Background(), nil, OrderPopular, 10)
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("Suggest(nil) = %v, want empty", got)
	}
}
