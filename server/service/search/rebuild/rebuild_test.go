package rebuild

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

func day(d int) time.Time {
	return time.Date(2026, 12, d, 0, 0, 0, 0, time.UTC)
}

func TestIsVisible(t *testing.T) {
	at := day(1)
	cases := []struct {
		name       string
		status     int8
		recycledAt *time.Time
		want       bool
	}{
		{"published", 1, nil, true},
		{"delisted", 0, nil, false},
		{"recycled", 1, &at, false},
		{"delisted and recycled", 0, &at, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := IsVisible(c.status, c.recycledAt); got != c.want {
				t.Fatalf("IsVisible(%d, %v) = %v, want %v", c.status, c.recycledAt != nil, got, c.want)
			}
		})
	}
}

func TestLikePatternEscapesWildcards(t *testing.T) {
	cases := []struct{ in, want string }{
		{"hero", "%hero%"},
		{"100%", `%100!%%`},
		{"a_b", `%a!_b%`},
		{`a\b`, `%a\b%`}, // backslash is a literal under ESCAPE '!'
		{"a!b", `%a!!b%`},
		{"", "%%"},
	}
	for _, c := range cases {
		if got := LikePattern(c.in); got != c.want {
			t.Fatalf("LikePattern(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestMatchColumnsDefaults(t *testing.T) {
	cases := []struct {
		module string
		want   []string
	}{
		{"vod", []string{"name", "en", "sub"}},
		{"art", []string{"name", "en", "sub"}},
		{"manga", []string{"name"}},
		{"topic", []string{"name", "en", "sub"}},
		{"actor", []string{"name", "en"}},
		{"role", []string{"name", "en"}},
		{"website", []string{"name", "en"}},
		{"bogus", nil},
	}
	for _, c := range cases {
		if got := MatchColumns(c.module); !reflect.DeepEqual(got, c.want) {
			t.Fatalf("MatchColumns(%q) = %v, want %v", c.module, got, c.want)
		}
	}
}

func TestMidMapping(t *testing.T) {
	for module, wantMid := range map[string]int8{
		"vod": MIDVod, "art": MIDArt, "manga": MIDManga, "topic": MIDTopic,
		"actor": MIDActor, "role": MIDRole, "website": MIDWebsite,
	} {
		got, ok := MidForModule(module)
		if !ok || got != wantMid {
			t.Fatalf("MidForModule(%q) = %d,%v want %d,true", module, got, ok, wantMid)
		}
		if ModuleForMid(got) != module {
			t.Fatalf("ModuleForMid(%d) = %q, want %q", got, ModuleForMid(got), module)
		}
	}
	if _, ok := MidForModule("bogus"); ok {
		t.Fatal("MidForModule(bogus) ok = true, want false")
	}
	if got := ModuleForMid(99); got != "" {
		t.Fatalf("ModuleForMid(99) = %q, want empty", got)
	}
}

func TestSortHitsOrder(t *testing.T) {
	hits := []Hit{
		{Mid: MIDArt, ID: 1, UpdatedAt: day(5)},
		{Mid: MIDVod, ID: 9, UpdatedAt: day(5)}, // tie on updated_at: mid ASC puts vod first
		{Mid: MIDVod, ID: 7, UpdatedAt: day(5)}, // same mid, same day: id DESC puts 9 before 7
		{Mid: MIDManga, ID: 2, UpdatedAt: day(1)},
		{Mid: MIDVod, ID: 3, UpdatedAt: day(9)},
	}
	SortHits(hits)
	want := []OrderedID{
		{Mid: MIDVod, ID: 3},   // day 9
		{Mid: MIDVod, ID: 9},   // day 5, mid 1
		{Mid: MIDVod, ID: 7},   // day 5, mid 1, id 9 > 7
		{Mid: MIDArt, ID: 1},   // day 5, mid 2
		{Mid: MIDManga, ID: 2}, // day 1
	}
	for i, h := range hits {
		if got := (OrderedID{Mid: h.Mid, ID: h.ID}); got != want[i] {
			t.Fatalf("SortHits[%d] = %v, want %v", i, got, want[i])
		}
	}
}

// fakeProvider is an in-memory Provider that also records the Search
// arguments, so contract tests can assert the service passed the right match
// columns and LIKE patterns.
type fakeProvider struct {
	hits map[int8][]Hit
	rows map[int8][]Row
	err  error

	searchCalls map[int8]struct {
		columns  []string
		patterns []string
	}
}

func (f *fakeProvider) Search(_ context.Context, mid int8, columns, patterns []string) ([]Hit, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.searchCalls == nil {
		f.searchCalls = map[int8]struct {
			columns  []string
			patterns []string
		}{}
	}
	f.searchCalls[mid] = struct {
		columns  []string
		patterns []string
	}{columns: append([]string(nil), columns...), patterns: append([]string(nil), patterns...)}
	return append([]Hit(nil), f.hits[mid]...), nil
}

func (f *fakeProvider) Rows(_ context.Context, mid int8, ids []int32) ([]Row, error) {
	if f.err != nil {
		return nil, f.err
	}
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

func TestQueryOrderedIDsFiltersMergesAndLimits(t *testing.T) {
	recycled := day(1)
	prov := &fakeProvider{
		hits: map[int8][]Hit{
			MIDVod: {
				{Mid: MIDVod, ID: 1, UpdatedAt: day(10), Status: 1},
				{Mid: MIDVod, ID: 2, UpdatedAt: day(9), Status: 0},                         // delisted -> dropped
				{Mid: MIDVod, ID: 3, UpdatedAt: day(11), Status: 1, RecycledAt: &recycled}, // recycled -> dropped
			},
			MIDArt: {
				{Mid: MIDArt, ID: 10, UpdatedAt: day(10), Status: 1},
			},
		},
	}
	svc := New(prov)

	got, err := svc.QueryOrderedIDs(context.Background(), []string{"vod", "art"}, "英雄", 0)
	if err != nil {
		t.Fatalf("QueryOrderedIDs: %v", err)
	}
	want := []OrderedID{
		{Mid: MIDVod, ID: 1},  // day 10, mid 1
		{Mid: MIDArt, ID: 10}, // day 10, mid 2
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("QueryOrderedIDs = %v, want %v", got, want)
	}

	// The service must have asked for the default match columns and the escaped
	// %wd% pattern.
	if call := prov.searchCalls[MIDVod]; !reflect.DeepEqual(call.columns, []string{"name", "en", "sub"}) {
		t.Fatalf("Search(vod) columns = %v, want [name en sub]", call.columns)
	}
	if call := prov.searchCalls[MIDVod]; !reflect.DeepEqual(call.patterns, []string{"%英雄%"}) {
		t.Fatalf("Search(vod) patterns = %v, want [%%英雄%%]", call.patterns)
	}
	if call := prov.searchCalls[MIDArt]; !reflect.DeepEqual(call.patterns, []string{"%英雄%"}) {
		t.Fatalf("Search(art) patterns = %v, want [%%英雄%%]", call.patterns)
	}
}

func TestQueryOrderedIDsLimitTruncates(t *testing.T) {
	prov := &fakeProvider{
		hits: map[int8][]Hit{
			MIDVod: {
				{Mid: MIDVod, ID: 1, UpdatedAt: day(3), Status: 1},
				{Mid: MIDVod, ID: 2, UpdatedAt: day(2), Status: 1},
				{Mid: MIDVod, ID: 3, UpdatedAt: day(1), Status: 1},
			},
		},
	}
	got, err := New(prov).QueryOrderedIDs(context.Background(), []string{"vod"}, "x", 2)
	if err != nil {
		t.Fatalf("QueryOrderedIDs: %v", err)
	}
	want := []OrderedID{{Mid: MIDVod, ID: 1}, {Mid: MIDVod, ID: 2}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("QueryOrderedIDs(limit=2) = %v, want %v", got, want)
	}
}

func TestQueryOrderedIDsSkipsUnknownModule(t *testing.T) {
	prov := &fakeProvider{
		hits: map[int8][]Hit{
			MIDVod: {{Mid: MIDVod, ID: 1, UpdatedAt: day(1), Status: 1}},
		},
	}
	got, err := New(prov).QueryOrderedIDs(context.Background(), []string{"vod", "bogus"}, "x", 0)
	if err != nil {
		t.Fatalf("QueryOrderedIDs: %v", err)
	}
	want := []OrderedID{{Mid: MIDVod, ID: 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("QueryOrderedIDs = %v, want %v", got, want)
	}
}

func TestQueryOrderedIDsEmptyModulesAndKeyword(t *testing.T) {
	prov := &fakeProvider{hits: map[int8][]Hit{}}
	got, err := New(prov).QueryOrderedIDs(context.Background(), nil, "x", 0)
	if err != nil {
		t.Fatalf("QueryOrderedIDs: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("QueryOrderedIDs(nil modules) = %v, want empty", got)
	}
}

func TestQueryOrderedIDsPropagatesError(t *testing.T) {
	prov := &fakeProvider{err: errors.New("db down"), hits: map[int8][]Hit{}}
	_, err := New(prov).QueryOrderedIDs(context.Background(), []string{"vod"}, "x", 0)
	if err == nil {
		t.Fatal("QueryOrderedIDs: expected provider error, got nil")
	}
}

func TestFetchRowsForPageDropsStaleDelistedOrRecycled(t *testing.T) {
	// The D04 exit assertion「撤下内容在旧索引中也不得返回」: a delisted or
	// recycled row must not be returned even when its id survives in a stale
	// vod_search / Meili result list.
	recycled := day(1)
	prov := &fakeProvider{
		rows: map[int8][]Row{
			MIDVod: {
				{Mid: MIDVod, ID: 1, Name: "可见", Status: 1},
				{Mid: MIDVod, ID: 2, Name: "下架", Status: 0},                        // delisted -> dropped
				{Mid: MIDVod, ID: 3, Name: "回收", Status: 1, RecycledAt: &recycled}, // recycled -> dropped
			},
		},
	}
	svc := New(prov)

	pageIDs := []OrderedID{
		{Mid: MIDVod, ID: 2}, // stale: delisted
		{Mid: MIDVod, ID: 1}, // visible
		{Mid: MIDVod, ID: 3}, // stale: recycled
	}
	got, err := svc.FetchRowsForPage(context.Background(), pageIDs)
	if err != nil {
		t.Fatalf("FetchRowsForPage: %v", err)
	}
	want := []Row{
		{Mid: MIDVod, ID: 1, Name: "可见", Status: 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("FetchRowsForPage = %#v, want %#v", got, want)
	}
}

func TestFetchRowsForPagePreservesOrderAndSkipsMissing(t *testing.T) {
	prov := &fakeProvider{
		rows: map[int8][]Row{
			MIDVod: {
				{Mid: MIDVod, ID: 1, Name: "a", Status: 1},
				{Mid: MIDVod, ID: 3, Name: "c", Status: 1},
			},
			MIDManga: {
				{Mid: MIDManga, ID: 7, Name: "m", Status: 1},
			},
		},
	}
	pageIDs := []OrderedID{
		{Mid: MIDVod, ID: 3},
		{Mid: MIDManga, ID: 7},
		{Mid: MIDVod, ID: 99}, // missing -> skipped, no error, no back-fill
		{Mid: MIDVod, ID: 1},
	}
	got, err := New(prov).FetchRowsForPage(context.Background(), pageIDs)
	if err != nil {
		t.Fatalf("FetchRowsForPage: %v", err)
	}
	want := []Row{
		{Mid: MIDVod, ID: 3, Name: "c", Status: 1},
		{Mid: MIDManga, ID: 7, Name: "m", Status: 1},
		{Mid: MIDVod, ID: 1, Name: "a", Status: 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("FetchRowsForPage = %#v, want %#v", got, want)
	}
}

func TestFetchRowsForPageEmptyInput(t *testing.T) {
	prov := &fakeProvider{rows: map[int8][]Row{}}
	got, err := New(prov).FetchRowsForPage(context.Background(), nil)
	if err != nil {
		t.Fatalf("FetchRowsForPage: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("FetchRowsForPage(nil) = %#v, want empty", got)
	}
}

func TestFetchRowsForPagePropagatesError(t *testing.T) {
	prov := &fakeProvider{err: errors.New("db down"), rows: map[int8][]Row{}}
	_, err := New(prov).FetchRowsForPage(context.Background(), []OrderedID{{Mid: MIDVod, ID: 1}})
	if err == nil {
		t.Fatal("FetchRowsForPage: expected provider error, got nil")
	}
}

func TestFetchRowsForPageDuplicateIDsKept(t *testing.T) {
	// v11 fetchRowsForPage re-emits one row per pageIds entry, so a duplicate
	// {mid,id} in the (normally unique) ordered list is reproduced, not
	// collapsed.
	prov := &fakeProvider{
		rows: map[int8][]Row{
			MIDVod: {{Mid: MIDVod, ID: 1, Name: "a", Status: 1}},
		},
	}
	got, err := New(prov).FetchRowsForPage(context.Background(), []OrderedID{{Mid: MIDVod, ID: 1}, {Mid: MIDVod, ID: 1}})
	if err != nil {
		t.Fatalf("FetchRowsForPage: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("FetchRowsForPage duplicate = %#v, want 2 rows", got)
	}
}
