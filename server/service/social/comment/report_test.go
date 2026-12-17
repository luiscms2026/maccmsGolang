package comment

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"
)

// errFakeWindowUnavailable / errFakeReportCounterUnavailable are the sentinels
// the report fakes return when told to fail. Tests assert they never leak
// through as themselves (the service maps window failures to too_many_requests,
// surfacing only the raw counter failure).
var (
	errFakeWindowUnavailable        = errors.New("fake: report window unavailable")
	errFakeReportCounterUnavailable = errors.New("fake: report counter unavailable")
)

// fakeReportWindow is an in-memory (identity, comment id) dedup window keyed by
// "domain:identity", with fault injection. A second acquire of the same slot
// returns errWindowDuplicate, mirroring SocialRateLimiter::acquireWindow's
// "slot already claimed" outcome (the service maps it to too_many_requests).
var errWindowDuplicate = errors.New("fake: window slot already claimed")

type fakeReportWindow struct {
	mu      sync.Mutex
	fail    bool
	claimed map[string]bool
}

func newFakeReportWindow() *fakeReportWindow {
	return &fakeReportWindow{claimed: map[string]bool{}}
}

func (f *fakeReportWindow) setFail(v bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail = v
}

func (f *fakeReportWindow) AcquireWindow(domain, identity string, windowSec int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return errFakeWindowUnavailable
	}
	k := domain + ":" + identity + "@" + strconv.Itoa(windowSec)
	if f.claimed[k] {
		return errWindowDuplicate
	}
	f.claimed[k] = true
	return nil
}

func (f *fakeReportWindow) claimedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.claimed)
}

// reportCall is one recorded ReportCounter delta, for ordered assertions.
type reportCall struct {
	id int64
	by int
}

// fakeReportCounter records the async comment_report deltas per id, with fault
// injection.
type fakeReportCounter struct {
	mu    sync.Mutex
	fail  bool
	net   map[int64]int
	calls []reportCall
}

func newFakeReportCounter() *fakeReportCounter {
	return &fakeReportCounter{net: map[int64]int{}}
}

func (f *fakeReportCounter) Incr(_ context.Context, id int64, by int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return errFakeReportCounterUnavailable
	}
	f.net[id] += by
	f.calls = append(f.calls, reportCall{id: id, by: by})
	return nil
}

func (f *fakeReportCounter) netDelta(id int64) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.net[id]
}

func (f *fakeReportCounter) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// reportFixture bundles an interaction Service with its report fakes and a
// seeded comment.
type reportFixture struct {
	svc     *Service
	repo    *memRepo
	window  *fakeReportWindow
	counter *fakeReportCounter
}

func newReportFixture() *reportFixture {
	now := time.Date(2026, 12, 15, 20, 39, 5, 0, time.UTC)
	repo := newMemRepo(now)
	window := newFakeReportWindow()
	counter := newFakeReportCounter()
	svc := NewInteraction(repo, InteractionDeps{
		Exists:        repo,
		ReportWindow:  window,
		ReportCounter: counter,
	})
	return &reportFixture{svc: svc, repo: repo, window: window, counter: counter}
}

func (f *reportFixture) seedComment() int64 {
	c, err := f.svc.Create(context.Background(), CreateRequest{Mid: 1, Rid: 1001, Content: "hello", Audit: false})
	if err != nil {
		panic(err)
	}
	return c.ID
}

func TestReportCountsOncePerWindow(t *testing.T) {
	f := newReportFixture()
	ctx := context.Background()
	id := f.seedComment()
	identity := "ip:10.0.0.1"

	// First report counts.
	if err := f.svc.Report(ctx, id, identity); err != nil {
		t.Fatalf("first report: %v", err)
	}
	if got := f.counter.netDelta(id); got != 1 {
		t.Fatalf("report count = %d, want 1", got)
	}
	// Repeat report within 86400s is deduplicated: too_many_requests, no +1.
	err := f.svc.Report(ctx, id, identity)
	if got := Code(err); got != CodeTooManyRequests {
		t.Fatalf("repeat report Code = %q, want %q (err=%v)", got, CodeTooManyRequests, err)
	}
	if !errors.Is(err, ErrTooManyRequests) {
		t.Fatalf("errors.Is(err, ErrTooManyRequests) = false")
	}
	if got := f.counter.netDelta(id); got != 1 {
		t.Fatalf("report count after repeat = %d, want still 1", got)
	}
	if got := f.counter.callCount(); got != 1 {
		t.Fatalf("counter writes = %d, want 1", got)
	}
}

func TestReportIdentityAndCommentIsolation(t *testing.T) {
	f := newReportFixture()
	ctx := context.Background()
	id := f.seedComment()
	other, err := f.svc.Create(ctx, CreateRequest{Mid: 1, Rid: 1001, Content: "other", Audit: false})
	if err != nil {
		t.Fatalf("seed second comment: %v", err)
	}

	// Different identity on the same comment is independent.
	if err := f.svc.Report(ctx, id, "ip:10.0.0.1"); err != nil {
		t.Fatalf("report ip1: %v", err)
	}
	if err := f.svc.Report(ctx, id, "ip:10.0.0.2"); err != nil {
		t.Fatalf("report ip2: %v", err)
	}
	if got := f.counter.netDelta(id); got != 2 {
		t.Fatalf("report count across identities = %d, want 2", got)
	}
	// Same identity on a different comment is independent.
	if err := f.svc.Report(ctx, other.ID, "ip:10.0.0.1"); err != nil {
		t.Fatalf("report other comment: %v", err)
	}
	if got := f.counter.netDelta(other.ID); got != 1 {
		t.Fatalf("report count for other comment = %d, want 1", got)
	}
}

func TestReportNonExistentCommentSilentSuccess(t *testing.T) {
	f := newReportFixture()
	ctx := context.Background()

	// A report on a missing comment silently succeeds with zero delta.
	if err := f.svc.Report(ctx, 9999, "ip:10.0.0.1"); err != nil {
		t.Fatalf("report on missing comment: %v (want silent success)", err)
	}
	if got := f.counter.callCount(); got != 0 {
		t.Fatalf("counter writes on missing comment = %d, want 0", got)
	}
	// The dedup slot was still claimed (v11 order): a second report in the
	// window is too_many_requests, not another silent success.
	err := f.svc.Report(ctx, 9999, "ip:10.0.0.1")
	if got := Code(err); got != CodeTooManyRequests {
		t.Fatalf("second report on missing comment Code = %q, want %q (err=%v)", got, CodeTooManyRequests, err)
	}
}

func TestReportWindowFailClosed(t *testing.T) {
	f := newReportFixture()
	ctx := context.Background()
	id := f.seedComment()
	f.window.setFail(true)

	err := f.svc.Report(ctx, id, "ip:10.0.0.1")
	if got := Code(err); got != CodeTooManyRequests {
		t.Fatalf("Code = %q, want %q (err=%v)", got, CodeTooManyRequests, err)
	}
	if errors.Is(err, errFakeWindowUnavailable) {
		t.Fatal("raw window error leaked through the too_many_requests mapping")
	}
	if got := f.counter.callCount(); got != 0 {
		t.Fatalf("counter writes after failed window = %d, want 0", got)
	}
}

func TestReportMissingDependency(t *testing.T) {
	ctx := context.Background()
	repo := newMemRepo(time.Now())
	svc := New(repo) // no interaction deps wired
	id := int64(1)
	repo.comments[id] = Comment{ID: id, Mid: 1, Rid: 1, Status: StatusApproved}

	err := svc.Report(ctx, id, "ip:10.0.0.1")
	if got := Code(err); got != CodeDependencyUnavailable {
		t.Fatalf("Code = %q, want %q (err=%v)", got, CodeDependencyUnavailable, err)
	}
}

func TestReportCounterFailureSurfaces(t *testing.T) {
	f := newReportFixture()
	ctx := context.Background()
	id := f.seedComment()
	f.counter.fail = true

	err := f.svc.Report(ctx, id, "ip:10.0.0.1")
	if !errors.Is(err, errFakeReportCounterUnavailable) {
		t.Fatalf("err = %v, want the raw counter failure", err)
	}
}
