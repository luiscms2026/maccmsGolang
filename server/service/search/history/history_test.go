package history

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"
)

// at returns a pointer to a time, for nullable created_at values.
func at(s string) *time.Time {
	t, err := time.Parse("2006-01-02 15:04:05", s)
	if err != nil {
		panic(err)
	}
	return &t
}

func TestLimitClamp(t *testing.T) {
	cases := []struct {
		in   int
		want int
	}{
		{0, MinLimit},
		{-5, MinLimit},
		{1, 1},
		{20, 20},
		{50, 50},
		{51, MaxLimit},
		{100, MaxLimit},
	}
	for _, c := range cases {
		if got := Limit(c.in); got != c.want {
			t.Errorf("Limit(%d) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestSelectDedupesByKeywordKeepingMaxID(t *testing.T) {
	rows := []Row{
		{ID: 1, Keyword: "a", Mid: 1, Lang: "en", CreatedAt: at("2024-01-01 00:00:00")},
		{ID: 2, Keyword: "b", Mid: 2, Lang: "zh", CreatedAt: at("2024-01-02 00:00:00")},
		{ID: 3, Keyword: "a", Mid: 1, Lang: "ja", CreatedAt: at("2024-01-03 00:00:00")}, // a's latest
	}
	want := []Item{
		{Keyword: "a", Mid: 1, Lang: "ja", CreatedAt: at("2024-01-03 00:00:00")},
		{Keyword: "b", Mid: 2, Lang: "zh", CreatedAt: at("2024-01-02 00:00:00")},
	}
	if got := Select(rows, DefaultLimit); !reflect.DeepEqual(got, want) {
		t.Fatalf("Select = %+v, want %+v", got, want)
	}
}

func TestSelectOrdersByIDDesc(t *testing.T) {
	rows := []Row{
		{ID: 1, Keyword: "first"},
		{ID: 5, Keyword: "fifth"},
		{ID: 3, Keyword: "third"},
	}
	want := []Item{
		{Keyword: "fifth"},
		{Keyword: "third"},
		{Keyword: "first"},
	}
	if got := Select(rows, DefaultLimit); !reflect.DeepEqual(got, want) {
		t.Fatalf("Select = %+v, want %+v", got, want)
	}
}

func TestSelectTruncatesToDefaultLimit(t *testing.T) {
	// 30 distinct keywords each encoding their id (k01..k30), so the id-DESC
	// order is directly visible in the keywords: the 20 survivors are the ids
	// 30..11, i.e. k30 down to k11.
	rows := make([]Row, 30)
	for i := range rows {
		rows[i] = Row{ID: int64(i + 1), Keyword: fmt.Sprintf("k%02d", i+1)}
	}
	got := Select(rows, DefaultLimit)
	if len(got) != 20 {
		t.Fatalf("Select len = %d, want 20", len(got))
	}
	if got[0].Keyword != "k30" || got[19].Keyword != "k11" {
		t.Fatalf("Select first/last keyword = %q/%q, want %q/%q",
			got[0].Keyword, got[19].Keyword, "k30", "k11")
	}
}

func TestSelectClampsLimitBelowOneToOne(t *testing.T) {
	rows := []Row{
		{ID: 2, Keyword: "b"},
		{ID: 1, Keyword: "a"},
	}
	got := Select(rows, 0)
	if len(got) != 1 || got[0].Keyword != "b" {
		t.Fatalf("Select(limit=0) = %+v, want single most-recent item", got)
	}
}

func TestSelectClampsLimitAboveMaxToFifty(t *testing.T) {
	rows := make([]Row, 60)
	for i := range rows {
		rows[i] = Row{ID: int64(i + 1), Keyword: string(rune('A' + i))}
	}
	got := Select(rows, 100)
	if len(got) != MaxLimit {
		t.Fatalf("Select(limit=100) len = %d, want %d", len(got), MaxLimit)
	}
}

func TestSelectEmptyInput(t *testing.T) {
	for _, in := range [][]Row{nil, {}} {
		got := Select(in, DefaultLimit)
		if got == nil {
			t.Fatalf("Select(%v) = nil, want non-nil empty slice", in)
		}
		if len(got) != 0 {
			t.Fatalf("Select(%v) = %+v, want empty", in, got)
		}
	}
}

func TestSelectEmptyKeywordIsDistinct(t *testing.T) {
	// v11 userHistory does not filter empty keywords (unlike hotWords); it only
	// groups by keyword. An empty keyword is therefore a distinct history entry.
	rows := []Row{
		{ID: 1, Keyword: "", Mid: 1},
		{ID: 2, Keyword: "", Mid: 2}, // later, same empty keyword
		{ID: 3, Keyword: "x"},
	}
	want := []Item{
		{Keyword: "x"},
		{Keyword: "", Mid: 2},
	}
	if got := Select(rows, DefaultLimit); !reflect.DeepEqual(got, want) {
		t.Fatalf("Select = %+v, want %+v", got, want)
	}
}

func TestSelectNilCreatedAtStaysNil(t *testing.T) {
	rows := []Row{{ID: 1, Keyword: "a", CreatedAt: nil}}
	got := Select(rows, DefaultLimit)
	if len(got) != 1 || got[0].CreatedAt != nil {
		t.Fatalf("Select nil created_at = %+v, want nil preserved", got)
	}
}

// fakeRepo is an in-memory Repository that records calls so the guest no-op
// contract can be asserted (guest paths must not touch the repository).
type fakeRepo struct {
	rows       map[int64][]Row
	rowsCalls  []int64
	clearCalls []int64
	rowsErr    error
	clearErr   error
}

func (f *fakeRepo) Rows(_ context.Context, userID int64) ([]Row, error) {
	f.rowsCalls = append(f.rowsCalls, userID)
	if f.rowsErr != nil {
		return nil, f.rowsErr
	}
	return f.rows[userID], nil
}

func (f *fakeRepo) Clear(_ context.Context, userID int64) error {
	f.clearCalls = append(f.clearCalls, userID)
	if f.clearErr != nil {
		return f.clearErr
	}
	delete(f.rows, userID)
	return nil
}

func TestUserHistoryGuestIsEmptyWithoutRepo(t *testing.T) {
	repo := &fakeRepo{rows: map[int64][]Row{}}
	svc := New(repo)

	for _, uid := range []int64{0, -1, -100} {
		got, err := svc.UserHistory(context.Background(), uid, DefaultLimit)
		if err != nil {
			t.Fatalf("UserHistory(%d): %v", uid, err)
		}
		if got == nil || len(got) != 0 {
			t.Fatalf("UserHistory(%d) = %+v, want non-nil empty", uid, got)
		}
	}
	if len(repo.rowsCalls) != 0 {
		t.Fatalf("guest UserHistory touched repo: %v", repo.rowsCalls)
	}
}

func TestUserHistoryMemberDelegates(t *testing.T) {
	repo := &fakeRepo{rows: map[int64][]Row{
		7: {
			{ID: 1, Keyword: "a"},
			{ID: 2, Keyword: "b"},
			{ID: 3, Keyword: "a"},
		},
	}}
	svc := New(repo)

	got, err := svc.UserHistory(context.Background(), 7, DefaultLimit)
	if err != nil {
		t.Fatalf("UserHistory: %v", err)
	}
	want := []Item{{Keyword: "a"}, {Keyword: "b"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("UserHistory = %+v, want %+v", got, want)
	}
	if !reflect.DeepEqual(repo.rowsCalls, []int64{7}) {
		t.Fatalf("rowsCalls = %v, want [7]", repo.rowsCalls)
	}
}

func TestUserHistoryPropagatesRepoError(t *testing.T) {
	repo := &fakeRepo{rowsErr: errors.New("db down")}
	svc := New(repo)
	_, err := svc.UserHistory(context.Background(), 7, DefaultLimit)
	if err == nil {
		t.Fatal("UserHistory: expected repo error, got nil")
	}
}

func TestClearUserHistoryGuestNoopWithoutRepo(t *testing.T) {
	repo := &fakeRepo{rows: map[int64][]Row{}}
	svc := New(repo)

	for _, uid := range []int64{0, -1, -100} {
		if err := svc.ClearUserHistory(context.Background(), uid); err != nil {
			t.Fatalf("ClearUserHistory(%d): %v", uid, err)
		}
	}
	if len(repo.clearCalls) != 0 {
		t.Fatalf("guest ClearUserHistory touched repo: %v", repo.clearCalls)
	}
}

func TestClearUserHistoryMemberDelegates(t *testing.T) {
	repo := &fakeRepo{rows: map[int64][]Row{
		7: {{ID: 1, Keyword: "a"}},
		8: {{ID: 2, Keyword: "b"}},
	}}
	svc := New(repo)

	if err := svc.ClearUserHistory(context.Background(), 7); err != nil {
		t.Fatalf("ClearUserHistory: %v", err)
	}
	if !reflect.DeepEqual(repo.clearCalls, []int64{7}) {
		t.Fatalf("clearCalls = %v, want [7]", repo.clearCalls)
	}
	if _, ok := repo.rows[7]; ok {
		t.Fatal("member 7 rows still present after Clear")
	}
	if _, ok := repo.rows[8]; !ok {
		t.Fatal("member 8 rows must be untouched")
	}
}

func TestClearUserHistoryPropagatesRepoError(t *testing.T) {
	repo := &fakeRepo{clearErr: errors.New("db down")}
	svc := New(repo)
	if err := svc.ClearUserHistory(context.Background(), 7); err == nil {
		t.Fatal("ClearUserHistory: expected repo error, got nil")
	}
}
