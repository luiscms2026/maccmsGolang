package follow

import (
	"context"
	"errors"
	"sort"
	"sync"
	"testing"
	"time"
)

func TestStatusValidAndString(t *testing.T) {
	if !StatusCancelled.Valid() || !StatusActive.Valid() {
		t.Fatal("both defined statuses must be valid")
	}
	if Status(-1).Valid() || Status(2).Valid() {
		t.Fatal("out-of-range status must be invalid")
	}
	if StatusCancelled.String() != "cancelled" || StatusActive.String() != "active" {
		t.Fatalf("unexpected Status.String(): %q %q", StatusCancelled.String(), StatusActive.String())
	}
}

func TestCode(t *testing.T) {
	if got := Code(ErrValidationFailed); got != CodeValidationFailed {
		t.Fatalf("Code(ErrValidationFailed) = %q, want %q", got, CodeValidationFailed)
	}
	if got := Code(ErrNotFound); got != CodeNotFound {
		t.Fatalf("Code(ErrNotFound) = %q, want %q", got, CodeNotFound)
	}
	if got := Code(nil); got != "" {
		t.Fatalf("Code(nil) = %q, want empty", got)
	}
	if got := Code(context.Canceled); got != "" {
		t.Fatalf("Code(non-Error) = %q, want empty", got)
	}
	if !errors.Is(ErrValidationFailed, ErrValidationFailed) {
		t.Fatal("ErrValidationFailed must be errors.Is-equal to itself")
	}
}

// pair is the composite (user_id, follow_uid) key of a user_follow row.
type pair struct{ a, b int64 }

// userProfile is the synthetic `user` projection for the read slice's join:
// name/nick_name/portrait, mirroring the columns FollowService::list() selects.
type userProfile struct {
	name, nickName, portrait string
}

// memRepo is an in-memory Repository + Querier: users for the existence check
// and read-slice join, and rows keyed by the composite pair. A single mutex
// serializes every TransactPair, which is stronger than v11's per-pair ordering
// but is the correct serial model for these tests (no deadlock is possible).
type memRepo struct {
	mu    sync.Mutex
	rows  map[pair]Row
	users map[int64]userProfile
}

func newMemRepo(users ...int64) *memRepo {
	m := &memRepo{rows: map[pair]Row{}, users: map[int64]userProfile{}}
	for _, u := range users {
		m.users[u] = userProfile{}
	}
	return m
}

// seedProfile attaches a name/nick_name/portrait to an existing user for the
// read-slice list join.
func (m *memRepo) seedProfile(id int64, name, nickName, portrait string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.users[id] = userProfile{name: name, nickName: nickName, portrait: portrait}
}

func (m *memRepo) UserExists(_ context.Context, userID int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.users[userID]
	return ok, nil
}

// ListFollowing implements Querier for the in-memory fixture: status=1 rows
// where user_id=targetID, joined to the peer user's profile, ordered by
// created_at desc then peer id asc.
func (m *memRepo) ListFollowing(_ context.Context, targetID int64, offset, limit int) ([]FollowListItem, int, error) {
	return m.listFollows(true, targetID, offset, limit)
}

// ListFollowers implements Querier: status=1 rows where follow_uid=targetID.
func (m *memRepo) ListFollowers(_ context.Context, targetID int64, offset, limit int) ([]FollowListItem, int, error) {
	return m.listFollows(false, targetID, offset, limit)
}

func (m *memRepo) listFollows(following bool, targetID int64, offset, limit int) ([]FollowListItem, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	type entry struct {
		peerID    int64
		mutual    bool
		createdAt string
	}
	entries := make([]entry, 0, len(m.rows))
	for key, r := range m.rows {
		if r.Status != StatusActive {
			continue
		}
		var peer int64
		if following {
			if key.a != targetID {
				continue
			}
			peer = key.b
		} else {
			if key.b != targetID {
				continue
			}
			peer = key.a
		}
		entries = append(entries, entry{peerID: peer, mutual: r.Mutual, createdAt: r.CreatedAt})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].createdAt != entries[j].createdAt {
			return entries[i].createdAt > entries[j].createdAt
		}
		return entries[i].peerID < entries[j].peerID
	})

	total := len(entries)
	start, end := offset, offset+limit
	if start > total {
		start = total
	}
	if end > total {
		end = total
	}

	items := make([]FollowListItem, 0, end-start)
	for _, e := range entries[start:end] {
		p := m.users[e.peerID]
		items = append(items, FollowListItem{
			UserID:    e.peerID,
			Name:      p.name,
			NickName:  p.nickName,
			Portrait:  p.portrait,
			Mutual:    e.mutual,
			CreatedAt: e.createdAt,
		})
	}
	return items, total, nil
}

func (m *memRepo) IsFollowing(_ context.Context, userID, targetID int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[pair{userID, targetID}]
	return ok && r.Status == StatusActive, nil
}

func (m *memRepo) IsMutual(_ context.Context, userID, targetID int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[pair{userID, targetID}]
	return ok && r.Status == StatusActive && r.Mutual, nil
}

func (m *memRepo) FollowingCount(_ context.Context, userID int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for key, r := range m.rows {
		if key.a == userID && r.Status == StatusActive {
			n++
		}
	}
	return n, nil
}

func (m *memRepo) FansCount(_ context.Context, userID int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for key, r := range m.rows {
		if key.b == userID && r.Status == StatusActive {
			n++
		}
	}
	return n, nil
}

func (m *memRepo) TransactPair(_ context.Context, a, b int64, mutate func(PairView) (Mutation, State)) (State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var view PairView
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
func (m *memRepo) snapshot() []Row {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Row, 0, len(m.rows))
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

// seed inserts rows directly for transition tests.
func (m *memRepo) seed(rows ...Row) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range rows {
		m.rows[pair{r.UserID, r.FollowUID}] = r
	}
}

type counterCall struct {
	userID, targetID int64
	delta            int
}

// recordingCounters records every IncrFollow call.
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

// newTestService builds a Service over a memRepo with the given users existing,
// a recording counter sink, and a fixed clock.
func newTestService(users ...int64) (*Service, *memRepo, *recordingCounters) {
	repo := newMemRepo(users...)
	counters := &recordingCounters{}
	svc := New(repo, counters)
	svc.now = func() time.Time { return time.Date(2026, 12, 15, 22, 0, 0, 0, time.UTC) }
	return svc, repo, counters
}

func TestFollowSelfRejected(t *testing.T) {
	svc, _, _ := newTestService(1)
	_, err := svc.Follow(context.Background(), 1, 1)
	if got := Code(err); got != CodeValidationFailed {
		t.Fatalf("Follow(self) code = %q, want %q (err=%v)", got, CodeValidationFailed, err)
	}
}

func TestUnfollowSelfRejected(t *testing.T) {
	svc, _, _ := newTestService(1)
	_, err := svc.Unfollow(context.Background(), 1, 1)
	if got := Code(err); got != CodeValidationFailed {
		t.Fatalf("Unfollow(self) code = %q, want %q (err=%v)", got, CodeValidationFailed, err)
	}
}

func TestFollowTargetMissing(t *testing.T) {
	svc, _, _ := newTestService(1)
	_, err := svc.Follow(context.Background(), 1, 999)
	if got := Code(err); got != CodeNotFound {
		t.Fatalf("Follow(missing target) code = %q, want %q (err=%v)", got, CodeNotFound, err)
	}
}

func TestUnfollowTargetMissing(t *testing.T) {
	svc, _, _ := newTestService(1)
	_, err := svc.Unfollow(context.Background(), 1, 999)
	if got := Code(err); got != CodeNotFound {
		t.Fatalf("Unfollow(missing target) code = %q, want %q (err=%v)", got, CodeNotFound, err)
	}
}

func TestFollowCreatesActiveRow(t *testing.T) {
	svc, repo, counters := newTestService(1, 2)
	res, err := svc.Follow(context.Background(), 1, 2)
	if err != nil {
		t.Fatalf("Follow() error = %v", err)
	}
	if !res.NewlyActive || res.Mutual {
		t.Fatalf("Follow() = %+v, want NewlyActive=true Mutual=false", res)
	}

	rows := repo.snapshot()
	if len(rows) != 1 {
		t.Fatalf("rows = %+v, want exactly 1", rows)
	}
	r := rows[0]
	if r.UserID != 1 || r.FollowUID != 2 || r.Status != StatusActive || r.Mutual {
		t.Fatalf("row = %+v, want (1,2) active non-mutual", r)
	}
	if r.CreatedAt == "" {
		t.Fatal("created_at must be filled")
	}

	calls := counters.snapshot()
	if len(calls) != 1 || calls[0] != (counterCall{userID: 1, targetID: 2, delta: 1}) {
		t.Fatalf("counter calls = %+v, want single +1 for (1,2)", calls)
	}
}

// TestDuplicateFollowIdempotent reproduces the issue #819 rule: re-following an
// active row refreshes created_at and recomputes mutual but does not re-count.
func TestDuplicateFollowIdempotent(t *testing.T) {
	svc, repo, counters := newTestService(1, 2)

	if _, err := svc.Follow(context.Background(), 1, 2); err != nil {
		t.Fatalf("first Follow() error = %v", err)
	}
	first := repo.snapshot()[0].CreatedAt

	// Advance the clock to prove created_at is refreshed on the duplicate.
	svc.now = func() time.Time { return time.Date(2026, 12, 15, 23, 30, 0, 0, time.UTC) }
	res, err := svc.Follow(context.Background(), 1, 2)
	if err != nil {
		t.Fatalf("duplicate Follow() error = %v", err)
	}
	if res.NewlyActive {
		t.Fatalf("duplicate Follow() NewlyActive = true, want false")
	}
	if res.Mutual {
		t.Fatalf("duplicate Follow() Mutual = true, want false (2 does not follow 1)")
	}

	rows := repo.snapshot()
	if len(rows) != 1 {
		t.Fatalf("rows = %+v, want still exactly 1", rows)
	}
	if rows[0].CreatedAt == first {
		t.Fatalf("created_at not refreshed on duplicate follow: %q", rows[0].CreatedAt)
	}

	if calls := counters.snapshot(); len(calls) != 1 {
		t.Fatalf("counter calls = %+v, want only the first +1 (no double count)", calls)
	}
}

// TestMutualFollow reproduces the G2 mutual double-entry invariant: A follows B
// then B follows A yields two rows with mutual=1 on both sides.
func TestMutualFollow(t *testing.T) {
	svc, repo, counters := newTestService(1, 2)

	resA, err := svc.Follow(context.Background(), 1, 2)
	if err != nil {
		t.Fatalf("A follow B error = %v", err)
	}
	if resA.Mutual {
		t.Fatalf("A follow B Mutual = true, want false (one-way)")
	}

	resB, err := svc.Follow(context.Background(), 2, 1)
	if err != nil {
		t.Fatalf("B follow A error = %v", err)
	}
	if !resB.Mutual {
		t.Fatalf("B follow A Mutual = false, want true (A already follows B)")
	}

	rows := repo.snapshot()
	if len(rows) != 2 {
		t.Fatalf("rows = %+v, want exactly 2", rows)
	}
	byPair := map[pair]Row{}
	for _, r := range rows {
		byPair[pair{r.UserID, r.FollowUID}] = r
	}
	a2b := byPair[pair{1, 2}]
	b2a := byPair[pair{2, 1}]
	if a2b.Status != StatusActive || !a2b.Mutual {
		t.Fatalf("(1,2) = %+v, want active mutual", a2b)
	}
	if b2a.Status != StatusActive || !b2a.Mutual {
		t.Fatalf("(2,1) = %+v, want active mutual", b2a)
	}

	calls := counters.snapshot()
	if len(calls) != 2 {
		t.Fatalf("counter calls = %+v, want 2 (+1 each direction)", calls)
	}
}

// TestUnfollowResetsMutual reproduces G2: after a mutual pair, A unfollows and
// both rows' mutual flags fall back to 0.
func TestUnfollowResetsMutual(t *testing.T) {
	svc, repo, counters := newTestService(1, 2)

	if _, err := svc.Follow(context.Background(), 1, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Follow(context.Background(), 2, 1); err != nil {
		t.Fatal(err)
	}

	wasActive, err := svc.Unfollow(context.Background(), 1, 2)
	if err != nil {
		t.Fatalf("Unfollow() error = %v", err)
	}
	if !wasActive {
		t.Fatal("Unfollow() = false, want true (real transition)")
	}

	rows := repo.snapshot()
	if len(rows) != 2 {
		t.Fatalf("rows = %+v, want 2 (soft-cancel keeps both rows)", rows)
	}
	byPair := map[pair]Row{}
	for _, r := range rows {
		byPair[pair{r.UserID, r.FollowUID}] = r
	}
	a2b := byPair[pair{1, 2}]
	b2a := byPair[pair{2, 1}]
	if a2b.Status != StatusCancelled || a2b.Mutual {
		t.Fatalf("(1,2) = %+v, want cancelled non-mutual", a2b)
	}
	if b2a.Status != StatusActive || b2a.Mutual {
		t.Fatalf("(2,1) = %+v, want active but mutual reset to false", b2a)
	}

	calls := counters.snapshot()
	// Two +1 follows and one -1 unfollow.
	if len(calls) != 3 || calls[2] != (counterCall{userID: 1, targetID: 2, delta: -1}) {
		t.Fatalf("counter calls = %+v, want two +1 then one -1 for (1,2)", calls)
	}
}

func TestUnfollowNotFollowingIdempotent(t *testing.T) {
	svc, repo, counters := newTestService(1, 2)

	wasActive, err := svc.Unfollow(context.Background(), 1, 2)
	if err != nil {
		t.Fatalf("Unfollow(never followed) error = %v", err)
	}
	if wasActive {
		t.Fatal("Unfollow(never followed) = true, want false")
	}
	if rows := repo.snapshot(); len(rows) != 0 {
		t.Fatalf("rows = %+v, want none created", rows)
	}
	if calls := counters.snapshot(); len(calls) != 0 {
		t.Fatalf("counter calls = %+v, want none", calls)
	}
}

// TestRefollowAfterUnfollow reproduces the three-state migration: a cancelled
// row re-activates to active and counts as a new transition.
func TestRefollowAfterUnfollow(t *testing.T) {
	svc, repo, counters := newTestService(1, 2)

	if _, err := svc.Follow(context.Background(), 1, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Unfollow(context.Background(), 1, 2); err != nil {
		t.Fatal(err)
	}

	res, err := svc.Follow(context.Background(), 1, 2)
	if err != nil {
		t.Fatalf("re-follow error = %v", err)
	}
	if !res.NewlyActive {
		t.Fatal("re-follow NewlyActive = false, want true (cancelled -> active)")
	}

	rows := repo.snapshot()
	if len(rows) != 1 || rows[0].Status != StatusActive {
		t.Fatalf("rows = %+v, want single active row", rows)
	}
	if calls := counters.snapshot(); len(calls) != 3 {
		t.Fatalf("counter calls = %+v, want +1 -1 +1 (three transitions)", calls)
	}
}

// TestConcurrentBidirectionalFollow reproduces G2's concurrency anchor: two
// concurrent Follow calls (A→B and B→A) must settle on exactly two active,
// mutually-flagged rows — no one-sided mutual — with each counter bumped once.
func TestConcurrentBidirectionalFollow(t *testing.T) {
	svc, repo, counters := newTestService(1, 2)

	var wg sync.WaitGroup
	errs := make([]error, 2)
	res := make([]*Result, 2)
	wg.Add(2)
	go func() { defer wg.Done(); res[0], errs[0] = svc.Follow(context.Background(), 1, 2) }()
	go func() { defer wg.Done(); res[1], errs[1] = svc.Follow(context.Background(), 2, 1) }()
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent Follow[%d] error = %v", i, err)
		}
	}

	rows := repo.snapshot()
	if len(rows) != 2 {
		t.Fatalf("rows = %+v, want exactly 2", rows)
	}
	for _, r := range rows {
		if r.Status != StatusActive || !r.Mutual {
			t.Fatalf("row %+v must be active and mutual (no one-sided mutual)", r)
		}
	}

	calls := counters.snapshot()
	if len(calls) != 2 {
		t.Fatalf("counter calls = %+v, want exactly 2 (one +1 each)", calls)
	}
}

// TestConcurrentDuplicateFollowNoDoubleCount replays the same direction twice
// concurrently: only one transition may count.
func TestConcurrentDuplicateFollowNoDoubleCount(t *testing.T) {
	svc, _, counters := newTestService(1, 2)

	var wg sync.WaitGroup
	errs := make([]error, 2)
	res := make([]*Result, 2)
	wg.Add(2)
	go func() { defer wg.Done(); res[0], errs[0] = svc.Follow(context.Background(), 1, 2) }()
	go func() { defer wg.Done(); res[1], errs[1] = svc.Follow(context.Background(), 1, 2) }()
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent Follow[%d] error = %v", i, err)
		}
	}

	// Exactly one of the two calls observed the transition.
	transitions := 0
	for _, r := range res {
		if r.NewlyActive {
			transitions++
		}
	}
	if transitions != 1 {
		t.Fatalf("NewlyActive count = %d, want exactly 1", transitions)
	}

	if calls := counters.snapshot(); len(calls) != 1 {
		t.Fatalf("counter calls = %+v, want exactly 1 (no double count)", calls)
	}
}
