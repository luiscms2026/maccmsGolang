package recommend

import (
	"context"
	"reflect"
	"testing"
	"time"
)

func TestResolveLimit(t *testing.T) {
	cases := []struct {
		in   int
		want int
	}{
		// In-range values pass through unchanged.
		{1, 1},
		{12, 12},
		{30, 30},
		// < 1 falls back to the default 12 (not a clamp to the lower bound 1).
		{0, 12},
		{-5, 12},
		{-100, 12},
		// > 30 clamps to 30.
		{31, 30},
		{999999, 30},
	}
	for _, c := range cases {
		if got := ResolveLimit(c.in); got != c.want {
			t.Errorf("ResolveLimit(%d) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestValidMid(t *testing.T) {
	for _, mid := range []int{MIDVod, MIDArt, MIDManga} {
		if !ValidMid(mid) {
			t.Errorf("ValidMid(%d) = false, want true", mid)
		}
	}
	for _, mid := range []int{0, 3, 99, -1, 13} {
		if ValidMid(mid) {
			t.Errorf("ValidMid(%d) = true, want false", mid)
		}
	}
}

func TestIsVisible(t *testing.T) {
	at := time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC)
	cases := []struct {
		name       string
		status     int8
		recycledAt *time.Time
		want       bool
	}{
		{"published", 1, nil, true},
		{"status disabled", 0, nil, false},
		{"recycled", 1, &at, false},
		{"status disabled and recycled", 0, &at, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := IsVisible(c.status, c.recycledAt); got != c.want {
				t.Fatalf("IsVisible(%d, %v) = %v, want %v", c.status, c.recycledAt != nil, got, c.want)
			}
		})
	}
}

func TestRankByQuality(t *testing.T) {
	cands := []Candidate{
		{ID: 1, TotalScore: 50},
		{ID: 2, TotalScore: 80},
		{ID: 3, TotalScore: 80}, // tie on score: higher id first
		{ID: 4, TotalScore: 99},
	}
	RankByQuality(cands)

	got := make([]int32, len(cands))
	for i, c := range cands {
		got[i] = c.ID
	}
	want := []int32{4, 3, 2, 1}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("RankByQuality order = %v, want %v", got, want)
	}
}

func TestVisibleTopN(t *testing.T) {
	recycled := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	cands := []Candidate{
		{ID: 1, TypeID: 1, Status: 1, TotalScore: 10, Name: "low"},
		{ID: 2, TypeID: 1, Status: 0, TotalScore: 99, Name: "draft"},                           // invisible -> dropped
		{ID: 3, TypeID: 1, Status: 1, RecycledAt: &recycled, TotalScore: 98, Name: "recycled"}, // invisible
		{ID: 4, TypeID: 1, Status: 1, TotalScore: 80, Name: "high"},
	}

	got := VisibleTopN(cands, 2)

	want := []Item{
		{ID: 4, TypeID: 1, Name: "high", Score: 0},
		{ID: 1, TypeID: 1, Name: "low", Score: 0},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("VisibleTopN() = %#v, want %#v", got, want)
	}
}

func TestVisibleTopNEmpty(t *testing.T) {
	if got := VisibleTopN(nil, 12); got != nil && len(got) != 0 {
		t.Fatalf("VisibleTopN(nil) = %#v, want empty", got)
	}
}

func TestVisibleTopNNonPositiveLimitIsEmpty(t *testing.T) {
	cands := []Candidate{
		{ID: 1, TypeID: 1, Status: 1, TotalScore: 10},
		{ID: 2, TypeID: 1, Status: 1, TotalScore: 20},
	}
	for _, limit := range []int{0, -1} {
		if got := VisibleTopN(cands, limit); len(got) != 0 {
			t.Fatalf("VisibleTopN(limit=%d) = %#v, want empty", limit, got)
		}
	}
}

// memRepo is an in-memory Repository for tests.
type memRepo struct {
	prefer map[int64][]int16
	cands  map[int][]Candidate
	err    error
}

func (m *memRepo) PreferTypeIDs(_ context.Context, userID int64) ([]int16, error) {
	if m.err != nil {
		return nil, m.err
	}
	return append([]int16(nil), m.prefer[userID]...), nil
}

func (m *memRepo) Candidates(_ context.Context, mid int, typeIDs []int16) ([]Candidate, error) {
	if m.err != nil {
		return nil, m.err
	}
	all := m.cands[mid]
	if len(typeIDs) == 0 {
		return append([]Candidate(nil), all...), nil
	}
	want := make(map[int16]struct{}, len(typeIDs))
	for _, id := range typeIDs {
		want[id] = struct{}{}
	}
	out := make([]Candidate, 0, len(all))
	for _, c := range all {
		if _, ok := want[c.TypeID]; ok {
			out = append(out, c)
		}
	}
	return out, nil
}

func TestServiceListInvalidMid(t *testing.T) {
	svc := New(&memRepo{cands: map[int][]Candidate{}})
	for _, mid := range []int{0, 3, 99, -1} {
		_, err := svc.List(context.Background(), nil, 12, mid)
		if Code(err) != CodeValidationFailed {
			t.Fatalf("List(mid=%d) err = %v, want validation_failed", mid, err)
		}
	}
}

func TestServiceListGuestPopularRanked(t *testing.T) {
	repo := &memRepo{cands: map[int][]Candidate{
		MIDVod: {
			{ID: 1, TypeID: 1, Status: 1, TotalScore: 50, Name: "low"},
			{ID: 2, TypeID: 2, Status: 1, TotalScore: 80, Name: "tie-b"},
			{ID: 3, TypeID: 2, Status: 1, TotalScore: 80, Name: "tie-a"},
			{ID: 4, TypeID: 1, Status: 1, TotalScore: 99, Name: "top"},
		},
	}}
	got, err := New(repo).List(context.Background(), nil, 3, MIDVod)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	want := []Item{
		{ID: 4, TypeID: 1, Name: "top"},
		{ID: 3, TypeID: 2, Name: "tie-a"},
		{ID: 2, TypeID: 2, Name: "tie-b"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("List() = %#v, want %#v", got, want)
	}
}

func TestServiceListMemberPreferred(t *testing.T) {
	repo := &memRepo{
		prefer: map[int64][]int16{7: {101}},
		cands: map[int][]Candidate{
			MIDVod: {
				{ID: 1, TypeID: 101, Status: 1, TotalScore: 40, Name: "pref-low"},
				{ID: 2, TypeID: 101, Status: 1, TotalScore: 70, Name: "pref-high"},
				{ID: 3, TypeID: 202, Status: 1, TotalScore: 99, Name: "non-pref"},
			},
		},
	}
	uid := int64(7)
	got, err := New(repo).List(context.Background(), &uid, 12, MIDVod)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	ids := make([]int32, len(got))
	for i, it := range got {
		ids[i] = it.ID
	}
	// Only the preferred type is included; non-pref higher score is excluded.
	if want := []int32{2, 1}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("List() ids = %v, want %v", ids, want)
	}
}

func TestServiceListFallbackToPopular(t *testing.T) {
	// Preferred types exist but have no visible candidate in this module:
	// fall back to the full popular list (v11 list() fallback).
	recycled := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	repo := &memRepo{
		prefer: map[int64][]int16{7: {101}},
		cands: map[int][]Candidate{
			MIDVod: {
				{ID: 1, TypeID: 101, Status: 0, TotalScore: 99, Name: "pref-draft"}, // invisible preferred
				{ID: 2, TypeID: 101, Status: 1, RecycledAt: &recycled, TotalScore: 98, Name: "pref-recycled"},
				{ID: 3, TypeID: 202, Status: 1, TotalScore: 50, Name: "popular"},
			},
		},
	}
	uid := int64(7)
	got, err := New(repo).List(context.Background(), &uid, 12, MIDVod)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(got) != 1 || got[0].ID != 3 {
		t.Fatalf("List() = %#v, want the popular fallback [3]", got)
	}
}

func TestServiceListNoPreferredTypesUsesPopular(t *testing.T) {
	// A member with an empty prefer list (no profile / no positive type_id)
	// behaves like a guest: popular list, not empty.
	repo := &memRepo{
		prefer: map[int64][]int16{7: {}},
		cands: map[int][]Candidate{
			MIDVod: {
				{ID: 1, TypeID: 1, Status: 1, TotalScore: 10, Name: "only"},
			},
		},
	}
	uid := int64(7)
	got, err := New(repo).List(context.Background(), &uid, 12, MIDVod)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(got) != 1 || got[0].ID != 1 {
		t.Fatalf("List() = %#v, want [1]", got)
	}
}

func TestServiceListLimitBoundary(t *testing.T) {
	// 14 visible candidates. limit=0 must fall back to the default 12, not
	// collapse to a single item (the v11 sensitivity regression).
	cands := make([]Candidate, 14)
	for i := range cands {
		cands[i] = Candidate{ID: int32(i + 1), TypeID: 1, Status: 1, TotalScore: float64(i + 1), Name: "c"}
	}
	repo := &memRepo{cands: map[int][]Candidate{MIDVod: cands}}

	cases := []struct {
		limit int
		want  int
	}{
		{0, 12},
		{1, 1},
		{2, 2},
		{12, 12},
		{30, 14}, // clamp is 30 but only 14 candidates exist
		{500, 14},
	}
	for _, c := range cases {
		got, err := New(repo).List(context.Background(), nil, c.limit, MIDVod)
		if err != nil {
			t.Fatalf("List(limit=%d) error = %v", c.limit, err)
		}
		if len(got) != c.want {
			t.Fatalf("List(limit=%d) len = %d, want %d", c.limit, len(got), c.want)
		}
	}
}

func TestServiceListRepositoryError(t *testing.T) {
	wantErr := context.DeadlineExceeded
	repo := &memRepo{err: wantErr, cands: map[int][]Candidate{}}
	_, err := New(repo).List(context.Background(), nil, 12, MIDVod)
	if err == nil {
		t.Fatal("List() = nil, want repository error")
	}
}
