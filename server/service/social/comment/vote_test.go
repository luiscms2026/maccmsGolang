package comment

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"
)

// errFakeVoteStateUnavailable / errFakeDiggCounterUnavailable /
// errFakeVoteLimiterUnavailable are the sentinels the vote fakes return when
// told to fail. Tests assert they never leak through as themselves (the service
// maps limiter failures to too_many_requests and surfaces state/counter
// failures only as the raw repository-level error, never a fabricated success).
var (
	errFakeVoteStateUnavailable   = errors.New("fake: vote state unavailable")
	errFakeDiggCounterUnavailable = errors.New("fake: digg counter unavailable")
	errFakeVoteLimiterUnavailable = errors.New("fake: vote limiter unavailable")
)

// fakeVoteState is an in-memory VoteState keyed by (member id | guest identity,
// comment id), with fault injection (fail).
type fakeVoteState struct {
	mu    sync.Mutex
	fail  bool
	votes map[string]VoteValue
}

func newFakeVoteState() *fakeVoteState {
	return &fakeVoteState{votes: map[string]VoteValue{}}
}

func (f *fakeVoteState) setFail(v bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail = v
}

func (f *fakeVoteState) key(id int64, viewer *Viewer, identity string) string {
	if viewer != nil && viewer.ID > 0 {
		return "u:" + strconv.FormatInt(viewer.ID, 10) + ":" + strconv.FormatInt(id, 10)
	}
	return "g:" + identity + ":" + strconv.FormatInt(id, 10)
}

func (f *fakeVoteState) Swap(_ context.Context, id int64, viewer *Viewer, identity string, newVal VoteValue) (*VoteValue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return nil, errFakeVoteStateUnavailable
	}
	k := f.key(id, viewer, identity)
	old, ok := f.votes[k]
	f.votes[k] = newVal
	if !ok {
		return nil, nil
	}
	o := old
	return &o, nil
}

func (f *fakeVoteState) Clear(_ context.Context, id int64, viewer *Viewer, identity string) (*VoteValue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return nil, errFakeVoteStateUnavailable
	}
	k := f.key(id, viewer, identity)
	old, ok := f.votes[k]
	delete(f.votes, k)
	if !ok {
		return nil, nil
	}
	o := old
	return &o, nil
}

// diggCall is one recorded DiggCounter delta, for ordered assertions.
type diggCall struct {
	id    int64
	field string
	by    int
}

// fakeDiggCounter records the async comment_digg deltas per (id, field) and in
// call order, with fault injection (fail).
type fakeDiggCounter struct {
	mu    sync.Mutex
	fail  bool
	net   map[int64]map[string]int
	calls []diggCall
}

func newFakeDiggCounter() *fakeDiggCounter {
	return &fakeDiggCounter{net: map[int64]map[string]int{}}
}

func (f *fakeDiggCounter) Incr(_ context.Context, id int64, field string, by int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return errFakeDiggCounterUnavailable
	}
	if f.net[id] == nil {
		f.net[id] = map[string]int{}
	}
	f.net[id][field] += by
	f.calls = append(f.calls, diggCall{id: id, field: field, by: by})
	return nil
}

func (f *fakeDiggCounter) netDelta(id int64, field string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.net[id][field]
}

func (f *fakeDiggCounter) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// fakeVoteLimiter records Assert calls and fails when told to, mirroring the
// injected SocialRateLimiter::assert surface (the real fixed-window logic lives
// in the ratelimit package and is not re-tested here).
type fakeVoteLimiter struct {
	mu    sync.Mutex
	fail  bool
	calls []string
}

func newFakeVoteLimiter() *fakeVoteLimiter { return &fakeVoteLimiter{} }

func (f *fakeVoteLimiter) setFail(v bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail = v
}

func (f *fakeVoteLimiter) Assert(domain, identity string, max, windowSec int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return errFakeVoteLimiterUnavailable
	}
	f.calls = append(f.calls, domain+":"+identity+"@"+strconv.Itoa(max)+"/"+strconv.Itoa(windowSec))
	return nil
}

func (f *fakeVoteLimiter) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// voteFixture bundles an interaction Service with its fakes and a seeded
// approved comment for the vote tests.
type voteFixture struct {
	svc     *Service
	repo    *memRepo
	state   *fakeVoteState
	digg    *fakeDiggCounter
	limiter *fakeVoteLimiter
}

func newVoteFixture() *voteFixture {
	now := time.Date(2026, 12, 15, 20, 39, 5, 0, time.UTC)
	repo := newMemRepo(now)
	state := newFakeVoteState()
	digg := newFakeDiggCounter()
	limiter := newFakeVoteLimiter()
	svc := NewInteraction(repo, InteractionDeps{
		Exists:      repo,
		Vote:        state,
		DiggCounter: digg,
		VoteLimiter: limiter,
	})
	return &voteFixture{svc: svc, repo: repo, state: state, digg: digg, limiter: limiter}
}

// seedComment inserts an approved comment and returns its id.
func (f *voteFixture) seedComment() int64 {
	c, err := f.svc.Create(context.Background(), CreateRequest{Mid: 1, Rid: 1001, Content: "hello", Audit: false})
	if err != nil {
		panic(err)
	}
	return c.ID
}

func TestVoteUpIdempotentRepeat(t *testing.T) {
	f := newVoteFixture()
	ctx := context.Background()
	id := f.seedComment()
	member := &Viewer{ID: 42}

	if err := f.svc.Vote(ctx, id, DirectionUp, member, ""); err != nil {
		t.Fatalf("first up: %v", err)
	}
	if got := f.digg.netDelta(id, "up"); got != 1 {
		t.Fatalf("up after first vote = %d, want 1", got)
	}
	// Same identity repeating the same direction is idempotent: no double count.
	if err := f.svc.Vote(ctx, id, DirectionUp, member, ""); err != nil {
		t.Fatalf("repeat up: %v", err)
	}
	if got := f.digg.netDelta(id, "up"); got != 1 {
		t.Fatalf("up after repeat = %d, want still 1 (no double count)", got)
	}
	if got := f.digg.netDelta(id, "down"); got != 0 {
		t.Fatalf("down = %d, want 0", got)
	}
}

func TestVoteSwapDirection(t *testing.T) {
	f := newVoteFixture()
	ctx := context.Background()
	id := f.seedComment()
	member := &Viewer{ID: 42}

	if err := f.svc.Vote(ctx, id, DirectionUp, member, ""); err != nil {
		t.Fatalf("up: %v", err)
	}
	// Changing direction swaps the vote: old up -1, new down +1 in one request.
	if err := f.svc.Vote(ctx, id, DirectionDown, member, ""); err != nil {
		t.Fatalf("down: %v", err)
	}
	if got := f.digg.netDelta(id, "up"); got != 0 {
		t.Fatalf("up after swap = %d, want 0", got)
	}
	if got := f.digg.netDelta(id, "down"); got != 1 {
		t.Fatalf("down after swap = %d, want 1", got)
	}
	// The swap is one vote, not two: exactly three buffer writes (up+1, up-1, down+1).
	if got := f.digg.callCount(); got != 3 {
		t.Fatalf("buffer writes = %d, want 3", got)
	}
}

func TestVoteCancelRemovesVote(t *testing.T) {
	f := newVoteFixture()
	ctx := context.Background()
	id := f.seedComment()
	member := &Viewer{ID: 42}

	if err := f.svc.Vote(ctx, id, DirectionUp, member, ""); err != nil {
		t.Fatalf("up: %v", err)
	}
	// Cancel (撤票) removes the previous vote.
	if err := f.svc.Vote(ctx, id, DirectionCancel, member, ""); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if got := f.digg.netDelta(id, "up"); got != 0 {
		t.Fatalf("up after cancel = %d, want 0", got)
	}
	if got := f.digg.netDelta(id, "down"); got != 0 {
		t.Fatalf("down after cancel = %d, want 0", got)
	}
	// Cancel of a never-voted identity is an idempotent zero delta.
	if err := f.svc.Vote(ctx, id, DirectionCancel, member, ""); err != nil {
		t.Fatalf("second cancel: %v", err)
	}
	if got := f.digg.callCount(); got != 2 {
		t.Fatalf("buffer writes = %d, want 2 (up+1, up-1; second cancel no-op)", got)
	}
}

func TestVoteMemberGuestIsolation(t *testing.T) {
	f := newVoteFixture()
	ctx := context.Background()
	id := f.seedComment()
	member := &Viewer{ID: 42}
	guest := &Viewer{} // guest, keyed by identity

	if err := f.svc.Vote(ctx, id, DirectionUp, member, ""); err != nil {
		t.Fatalf("member up: %v", err)
	}
	if err := f.svc.Vote(ctx, id, DirectionUp, guest, "ip:10.0.0.1"); err != nil {
		t.Fatalf("guest up: %v", err)
	}
	// Member and guest are independent identities: both count.
	if got := f.digg.netDelta(id, "up"); got != 2 {
		t.Fatalf("up after member+guest = %d, want 2", got)
	}
	// A second guest identity is also independent.
	if err := f.svc.Vote(ctx, id, DirectionUp, guest, "ip:10.0.0.2"); err != nil {
		t.Fatalf("second guest up: %v", err)
	}
	if got := f.digg.netDelta(id, "up"); got != 3 {
		t.Fatalf("up after two guests = %d, want 3", got)
	}
}

func TestVoteNonExistentCommentSilentSuccess(t *testing.T) {
	f := newVoteFixture()
	ctx := context.Background()
	member := &Viewer{ID: 42}

	// v11 D42: a vote on a missing comment is a silent success with zero delta.
	if err := f.svc.Vote(ctx, 9999, DirectionUp, member, ""); err != nil {
		t.Fatalf("vote on missing comment: %v (want silent success)", err)
	}
	if err := f.svc.Vote(ctx, 9999, DirectionCancel, member, ""); err != nil {
		t.Fatalf("cancel on missing comment: %v (want silent success)", err)
	}
	if got := f.digg.callCount(); got != 0 {
		t.Fatalf("buffer writes on missing comment = %d, want 0", got)
	}
}

func TestVoteInvalidDirection(t *testing.T) {
	f := newVoteFixture()
	ctx := context.Background()
	id := f.seedComment()
	err := f.svc.Vote(ctx, id, "sideways", &Viewer{ID: 42}, "")
	if got := Code(err); got != CodeValidationFailed {
		t.Fatalf("Code = %q, want %q (err=%v)", got, CodeValidationFailed, err)
	}
}

func TestVoteAttemptLimitFailClosed(t *testing.T) {
	f := newVoteFixture()
	ctx := context.Background()
	id := f.seedComment()
	f.limiter.setFail(true)

	err := f.svc.Vote(ctx, id, DirectionUp, &Viewer{ID: 42}, "")
	if got := Code(err); got != CodeTooManyRequests {
		t.Fatalf("Code = %q, want %q (err=%v)", got, CodeTooManyRequests, err)
	}
	if !errors.Is(err, ErrTooManyRequests) {
		t.Fatalf("errors.Is(err, ErrTooManyRequests) = false")
	}
	// Fail-closed: the raw limiter error must not leak through.
	if errors.Is(err, errFakeVoteLimiterUnavailable) {
		t.Fatal("raw limiter error leaked through the too_many_requests mapping")
	}
	// No state or counter writes happened.
	if got := f.digg.callCount(); got != 0 {
		t.Fatalf("buffer writes after failed limiter = %d, want 0", got)
	}
}

func TestVoteMissingDependency(t *testing.T) {
	ctx := context.Background()
	repo := newMemRepo(time.Now())
	svc := New(repo) // no interaction deps wired
	id := int64(1)
	repo.comments[id] = Comment{ID: id, Mid: 1, Rid: 1, Status: StatusApproved}

	err := svc.Vote(ctx, id, DirectionUp, &Viewer{ID: 42}, "")
	if got := Code(err); got != CodeDependencyUnavailable {
		t.Fatalf("Code = %q, want %q (err=%v)", got, CodeDependencyUnavailable, err)
	}
}

func TestVoteStateFailureSurfaces(t *testing.T) {
	f := newVoteFixture()
	ctx := context.Background()
	id := f.seedComment()
	f.state.setFail(true)

	err := f.svc.Vote(ctx, id, DirectionUp, &Viewer{ID: 42}, "")
	if !errors.Is(err, errFakeVoteStateUnavailable) {
		t.Fatalf("err = %v, want the raw vote-state failure", err)
	}
}

func TestVoteDiggCounterFailureSurfaces(t *testing.T) {
	f := newVoteFixture()
	ctx := context.Background()
	id := f.seedComment()
	f.digg.fail = true

	err := f.svc.Vote(ctx, id, DirectionUp, &Viewer{ID: 42}, "")
	if !errors.Is(err, errFakeDiggCounterUnavailable) {
		t.Fatalf("err = %v, want the raw counter failure", err)
	}
}
