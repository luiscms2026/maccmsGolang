// Package t53 is the wave-6 cross-package (跨包) integration test for the
// read-only module server/service/social/follow (D11 关注/粉丝). It drives the
// real follow.Service through its exported API from a different package, with
// only synthetic in-memory fixtures standing in for the still-unbuilt GORM
// adapter (user_follow composite-key rows + user existence check) and the v11
// CounterBuffer async counter sink.
//
// It covers the D11 acceptance 「关注互关并发」 exactly as stated in
// docs/reference/domains/11-social.md (关注互关并发: two members A,B; A→B and
// B→A run concurrently, each replayed twice; observable: exactly two
// user_follow rows with mutual=1 status=1, both sides' follow_count/fans_count
// each +1 only — replays do not double count; no deadlock; after A unfollows
// both rows' mutual reset to 0), plus the reviewer gap R16 P2#6 (a duplicate
// follow while already mutual returns mutual=true and does not double count).
//
// It deliberately does not re-model the follow rules and does not repeat the
// white-box unit tests in service/social/follow (same-package). No database,
// network, real config or external service is touched.
package t53

import (
	"context"
	"sort"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/social/follow"
)

// pair is the composite (user_id, follow_uid) primary key of a user_follow row.
type pair struct{ a, b int64 }

// memRepo is the integration fixture for follow.Repository: an in-memory
// user_follow table keyed by the composite pair, plus the user existence set. A
// single mutex serializes every TransactPair — the correct serial model for the
// still-unbuilt DeadlockRetry wrapper (no deadlock is possible here).
type memRepo struct {
	mu    sync.Mutex
	rows  map[pair]follow.Row
	users map[int64]struct{}
}

func newMemRepo(users ...int64) *memRepo {
	m := &memRepo{rows: map[pair]follow.Row{}, users: map[int64]struct{}{}}
	for _, u := range users {
		m.users[u] = struct{}{}
	}
	return m
}

func (m *memRepo) UserExists(_ context.Context, userID int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.users[userID]
	return ok, nil
}

func (m *memRepo) TransactPair(_ context.Context, a, b int64, mutate func(follow.PairView) (follow.Mutation, follow.State)) (follow.State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var view follow.PairView
	if r, ok := m.rows[pair{a, b}]; ok {
		cp := r
		view.Forward = &cp
	}
	if r, ok := m.rows[pair{b, a}]; ok {
		cp := r
		view.Reverse = &cp
	}

	mutation, state := mutate(view)
	if mutation.Forward != nil {
		m.rows[pair{mutation.Forward.UserID, mutation.Forward.FollowUID}] = *mutation.Forward
	}
	if mutation.Reverse != nil {
		m.rows[pair{mutation.Reverse.UserID, mutation.Reverse.FollowUID}] = *mutation.Reverse
	}
	return state, nil
}

// snapshot returns the stored rows sorted by (UserID, FollowUID) for
// deterministic assertions.
func (m *memRepo) snapshot() []follow.Row {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]follow.Row, 0, len(m.rows))
	for _, r := range m.rows {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].UserID != out[j].UserID {
			return out[i].UserID < out[j].UserID
		}
		return out[i].FollowUID < out[j].FollowUID
	})
	return out
}

// row returns a copy of the stored row for (a,b), or nil when absent.
func (m *memRepo) row(a, b int64) *follow.Row {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.rows[pair{a, b}]; ok {
		cp := r
		return &cp
	}
	return nil
}

type counterCall struct {
	userID, targetID int64
	delta            int
}

// recordingCounters is the integration fixture for follow.Counters (v11
// CounterBuffer): it records every IncrFollow call so the test can assert the
// follow_count/fans_count deltas are applied exactly once per real transition.
type recordingCounters struct {
	mu    sync.Mutex
	calls []counterCall
}

func (r *recordingCounters) IncrFollow(_ context.Context, userID, targetID int64, delta int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, counterCall{userID: userID, targetID: targetID, delta: delta})
}

func (r *recordingCounters) snapshot() []counterCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]counterCall, len(r.calls))
	copy(out, r.calls)
	return out
}

// counterTotals folds counter calls into the per-user denormalized counters,
// matching v11 CounterBuffer::incr('user_follow_count', userID, 'follow_count',
// delta) and incr('user_fans_count', targetID, 'fans_count', delta).
type counterTotals struct {
	follow map[int64]int
	fans   map[int64]int
}

func aggregateCounters(calls []counterCall) counterTotals {
	t := counterTotals{follow: map[int64]int{}, fans: map[int64]int{}}
	for _, c := range calls {
		t.follow[c.userID] += c.delta
		t.fans[c.targetID] += c.delta
	}
	return t
}

// TestD11 is the domain-11 integration entry (关注互关并发 / 重复关注), wired
// at the service level against the real follow.Service from another package.
// The HTTP acceptance (`go test ./... -run '^TestD11$'`) still needs the
// GORM/Valkey stack; these subtests cover the cross-package contract behind it.
func TestD11(t *testing.T) {
	t.Run("G02", func(t *testing.T) {
		t.Run("mutual_concurrent_replay_and_unfollow_reset", testD11G02MutualConcurrentReplay)
		t.Run("duplicate_follow_in_mutual_no_double_count", testD11G02DuplicateFollowInMutual)
	})
}

// testD11G02MutualConcurrentReplay reproduces the D11 acceptance verbatim: two
// members A,B; A→B and B→A run concurrently, each replayed twice (4 calls); the
// result is exactly two active mutual rows, both sides' counters +1 only (no
// double count from the replays), no deadlock error, and A's unfollow resets
// both rows' mutual to 0.
func testD11G02MutualConcurrentReplay(t *testing.T) {
	const a, b = int64(1), int64(2)
	repo := newMemRepo(a, b)
	counters := &recordingCounters{}
	svc := follow.New(repo, counters)

	// Concurrently run A→B twice and B→A twice.
	var wg sync.WaitGroup
	errs := make([]error, 4)
	res := make([]*follow.Result, 4)
	wg.Add(4)
	go func() { defer wg.Done(); res[0], errs[0] = svc.Follow(context.Background(), a, b) }()
	go func() { defer wg.Done(); res[1], errs[1] = svc.Follow(context.Background(), a, b) }()
	go func() { defer wg.Done(); res[2], errs[2] = svc.Follow(context.Background(), b, a) }()
	go func() { defer wg.Done(); res[3], errs[3] = svc.Follow(context.Background(), b, a) }()
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent Follow[%d] error = %v (no deadlock expected)", i, err)
		}
	}

	// Exactly one transition per direction: replays observe NewlyActive=false.
	transitions := 0
	for _, r := range res {
		if r.NewlyActive {
			transitions++
		}
	}
	if transitions != 2 {
		t.Fatalf("NewlyActive count = %d, want exactly 2 (one per direction)", transitions)
	}

	// Exactly two rows, both active and mutual.
	rows := repo.snapshot()
	if len(rows) != 2 {
		t.Fatalf("rows = %+v, want exactly 2", rows)
	}
	for _, r := range rows {
		if r.Status != follow.StatusActive || !r.Mutual {
			t.Fatalf("row %+v must be active and mutual", r)
		}
	}

	// Both sides' counters +1 only: A.follow_count +1 & B.fans_count +1 (A→B),
	// B.follow_count +1 & A.fans_count +1 (B→A). Replays must not double count.
	calls := counters.snapshot()
	if len(calls) != 2 {
		t.Fatalf("counter calls = %+v, want exactly 2 (+1 per direction)", calls)
	}
	totals := aggregateCounters(calls)
	if totals.follow[a] != 1 || totals.follow[b] != 1 {
		t.Fatalf("follow_count deltas = %+v, want {A:1, B:1}", totals.follow)
	}
	if totals.fans[a] != 1 || totals.fans[b] != 1 {
		t.Fatalf("fans_count deltas = %+v, want {A:1, B:1}", totals.fans)
	}

	// A unfollows: a real transition, and both rows' mutual reset to 0.
	wasActive, err := svc.Unfollow(context.Background(), a, b)
	if err != nil {
		t.Fatalf("Unfollow() error = %v", err)
	}
	if !wasActive {
		t.Fatal("Unfollow() = false, want true (real transition)")
	}
	a2b := repo.row(a, b)
	b2a := repo.row(b, a)
	if a2b == nil || a2b.Status != follow.StatusCancelled || a2b.Mutual {
		t.Fatalf("(A,B) = %+v, want cancelled non-mutual", a2b)
	}
	if b2a == nil || b2a.Status != follow.StatusActive || b2a.Mutual {
		t.Fatalf("(B,A) = %+v, want active but mutual reset", b2a)
	}
}

// testD11G02DuplicateFollowInMutual closes the R16 P2#6 gap: after a mutual
// pair is established, a duplicate follow must report mutual=true and
// NewlyActive=false, and must not double count (still exactly two +1 counter
// calls and two active mutual rows).
func testD11G02DuplicateFollowInMutual(t *testing.T) {
	const a, b = int64(1), int64(2)
	repo := newMemRepo(a, b)
	counters := &recordingCounters{}
	svc := follow.New(repo, counters)

	if _, err := svc.Follow(context.Background(), a, b); err != nil {
		t.Fatalf("A→B error = %v", err)
	}
	if _, err := svc.Follow(context.Background(), b, a); err != nil {
		t.Fatalf("B→A error = %v", err)
	}

	// Duplicate follow while already mutual.
	res, err := svc.Follow(context.Background(), a, b)
	if err != nil {
		t.Fatalf("duplicate A→B error = %v", err)
	}
	if !res.Mutual {
		t.Fatalf("duplicate follow Mutual = false, want true (still mutual)")
	}
	if res.NewlyActive {
		t.Fatalf("duplicate follow NewlyActive = true, want false")
	}

	if calls := counters.snapshot(); len(calls) != 2 {
		t.Fatalf("counter calls = %+v, want still exactly 2 (no double count)", calls)
	}

	rows := repo.snapshot()
	if len(rows) != 2 {
		t.Fatalf("rows = %+v, want exactly 2", rows)
	}
	for _, r := range rows {
		if r.Status != follow.StatusActive || !r.Mutual {
			t.Fatalf("row %+v must be active and mutual", r)
		}
	}
}
