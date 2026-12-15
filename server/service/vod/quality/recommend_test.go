package quality

import (
	"context"
	"errors"
	"testing"
)

// memRepo is an in-memory Repository for tests. It tracks whether HasScoreRow
// was ever called and never writes anything, mirroring the markRecommend
// contract.
type memRepo struct {
	rows   map[[2]int]bool
	called int
	err    error
}

func (m *memRepo) HasScoreRow(_ context.Context, mid, rid int) (bool, error) {
	m.called++
	if m.err != nil {
		return false, m.err
	}
	return m.rows[[2]int{mid, rid}], nil
}

func TestMarkRecommendConfirmsWithoutWrite(t *testing.T) {
	repo := &memRepo{rows: map[[2]int]bool{{MIDVod, 42}: true}}
	svc := New(repo)

	got, err := svc.MarkRecommend(context.Background(), MIDVod, 42)
	if err != nil {
		t.Fatalf("MarkRecommend = %v, want nil", err)
	}
	if got != (Confirm{Mid: MIDVod, RID: 42}) {
		t.Fatalf("MarkRecommend = %+v, want {1 42}", got)
	}
	// The confirmation must not mutate the repository.
	if len(repo.rows) != 1 || !repo.rows[[2]int{MIDVod, 42}] {
		t.Fatalf("repository mutated by MarkRecommend: %+v", repo.rows)
	}
}

func TestMarkRecommendUnknownMid(t *testing.T) {
	svc := New(&memRepo{rows: map[[2]int]bool{}})

	_, err := svc.MarkRecommend(context.Background(), 3, 42)
	if got := ErrorCode(err); got != CodeValidationFailed {
		t.Fatalf("MarkRecommend(unknown mid) code = %q, want %q", got, CodeValidationFailed)
	}
}

func TestMarkRecommendNotFound(t *testing.T) {
	svc := New(&memRepo{rows: map[[2]int]bool{{MIDVod, 1}: true}})

	_, err := svc.MarkRecommend(context.Background(), MIDVod, 999)
	if got := ErrorCode(err); got != CodeNotFound {
		t.Fatalf("MarkRecommend(missing row) code = %q, want %q", got, CodeNotFound)
	}
}

func TestMarkRecommendPropagatesRepoError(t *testing.T) {
	want := errors.New("db down")
	svc := New(&memRepo{err: want})

	_, err := svc.MarkRecommend(context.Background(), MIDVod, 42)
	if !errors.Is(err, want) {
		t.Fatalf("MarkRecommend error = %v, want %v", err, want)
	}
}
