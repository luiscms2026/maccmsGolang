package vodpublishdue

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// fixed clock for deterministic tests.
func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	ts, err := time.Parse("2006-01-02 15:04:05", s)
	if err != nil {
		t.Fatalf("parse time %q: %v", s, err)
	}
	return ts
}

func timePtr(t time.Time) *time.Time { return &t }

// fakeLock is an in-memory Lock for tests.
type fakeLock struct {
	acquired bool
	acqErr   error
	relErr   error
	acquires int
	releases int
}

func (f *fakeLock) Acquire(context.Context) (bool, error) {
	f.acquires++
	return f.acquired, f.acqErr
}

func (f *fakeLock) Release(context.Context) error {
	f.releases++
	return f.relErr
}

// fakeInvalidator records bumps.
type fakeInvalidator struct {
	bumps int
	err   error
}

func (f *fakeInvalidator) Bump(context.Context) error {
	f.bumps++
	return f.err
}

// newService builds a Service with the given store, lock and invalidator over a
// fixed clock.
func newService(store Store, lock Lock, invalidate DomainInvalidator, now time.Time) *Service {
	s := New(store, lock, invalidate)
	s.now = func() time.Time { return now }
	return s
}

// --- positive cases ---

// TestPublishDuePublishesDueRows locks the core transition: status 4 and status
// 3 rows with an elapsed published_at are flipped to status 1 with published_at
// cleared; future-dated, nil-published_at and already-approved rows are left
// untouched, and the bump fires exactly once because count > 0.
func TestPublishDuePublishesDueRows(t *testing.T) {
	now := mustTime(t, "2026-01-01 12:00:00")
	past := mustTime(t, "2026-01-01 11:00:00")
	future := mustTime(t, "2026-01-01 13:00:00")

	store := NewMemoryStore(
		Seed{ID: 1, Status: statusScheduled, PublishedAt: timePtr(past)},
		Seed{ID: 2, Status: statusDraft, PublishedAt: timePtr(past)},
		Seed{ID: 3, Status: statusScheduled, PublishedAt: timePtr(future)}, // not yet due
		Seed{ID: 4, Status: statusScheduled, PublishedAt: nil},             // no time, never due
		Seed{ID: 5, Status: statusApproved, PublishedAt: timePtr(past)},    // already approved
	)
	lock := &fakeLock{acquired: true}
	inv := &fakeInvalidator{}
	svc := newService(store, lock, inv, now)

	count, err := svc.PublishDue(context.Background(), DefaultLimit)
	if err != nil {
		t.Fatalf("PublishDue err = %v, want nil", err)
	}
	if count != 2 {
		t.Fatalf("count = %d, want 2", count)
	}
	for id, want := range map[uint32]int{1: statusApproved, 2: statusApproved, 3: statusScheduled, 4: statusScheduled, 5: statusApproved} {
		if got := store.Status(id); got != want {
			t.Errorf("status[%d] = %d, want %d", id, got, want)
		}
	}
	for id := uint32(1); id <= 2; id++ {
		if pa := store.PublishedAt(id); pa != nil {
			t.Errorf("published_at[%d] = %v, want nil", id, pa)
		}
	}
	if pa := store.PublishedAt(3); pa == nil || !pa.Equal(future) {
		t.Errorf("published_at[3] = %v, want %v (untouched)", pa, future)
	}
	if inv.bumps != 1 {
		t.Fatalf("bumps = %d, want 1", inv.bumps)
	}
	if lock.acquires != 1 || lock.releases != 1 {
		t.Fatalf("lock acquires/releases = %d/%d, want 1/1", lock.acquires, lock.releases)
	}
}

// TestPublishDueRespectsLimitAndOrder locks the --limit semantics: when more
// than limit rows are due, only the earliest (published_at, then id) are
// published and the rest stay scheduled for the next pass.
func TestPublishDueRespectsLimitAndOrder(t *testing.T) {
	now := mustTime(t, "2026-01-01 12:00:00")
	p1 := mustTime(t, "2026-01-01 09:00:00")
	p2 := mustTime(t, "2026-01-01 10:00:00")
	p3 := mustTime(t, "2026-01-01 11:00:00")

	store := NewMemoryStore(
		Seed{ID: 10, Status: statusScheduled, PublishedAt: timePtr(p2)}, // second due
		Seed{ID: 20, Status: statusScheduled, PublishedAt: timePtr(p3)}, // third due
		Seed{ID: 30, Status: statusScheduled, PublishedAt: timePtr(p1)}, // first due
	)
	svc := newService(store, &fakeLock{acquired: true}, &fakeInvalidator{}, now)

	count, err := svc.PublishDue(context.Background(), 2)
	if err != nil {
		t.Fatalf("PublishDue err = %v, want nil", err)
	}
	if count != 2 {
		t.Fatalf("count = %d, want 2", count)
	}
	if store.Status(30) != statusApproved || store.Status(10) != statusApproved {
		t.Fatalf("earliest two by published_at (30 then 10) should be published")
	}
	if store.Status(20) != statusScheduled {
		t.Fatalf("row 20 should remain scheduled (limit reached)")
	}
}

// TestPublishDueReplayIsIdempotent locks the "每条只上架一次" guarantee: a
// second scan over the same store publishes nothing (the first scan already
// moved every due row to status 1) and does not bump again.
func TestPublishDueReplayIsIdempotent(t *testing.T) {
	now := mustTime(t, "2026-01-01 12:00:00")
	past := mustTime(t, "2026-01-01 11:00:00")

	store := NewMemoryStore(Seed{ID: 1, Status: statusScheduled, PublishedAt: timePtr(past)})
	inv := &fakeInvalidator{}
	svc := newService(store, &fakeLock{acquired: true}, inv, now)

	first, err := svc.PublishDue(context.Background(), DefaultLimit)
	if err != nil || first != 1 {
		t.Fatalf("first = (%d, %v), want (1, nil)", first, err)
	}
	second, err := svc.PublishDue(context.Background(), DefaultLimit)
	if err != nil || second != 0 {
		t.Fatalf("second = (%d, %v), want (0, nil)", second, err)
	}
	if store.Status(1) != statusApproved {
		t.Fatalf("status = %d, want approved", store.Status(1))
	}
	if inv.bumps != 1 {
		t.Fatalf("bumps = %d, want exactly 1 (only the non-empty scan bumps)", inv.bumps)
	}
}

// TestRunOutput locks the command output line and the fail-closed error path.
func TestRunOutput(t *testing.T) {
	now := mustTime(t, "2026-01-01 12:00:00")
	past := mustTime(t, "2026-01-01 11:00:00")
	store := NewMemoryStore(
		Seed{ID: 1, Status: statusScheduled, PublishedAt: timePtr(past)},
		Seed{ID: 2, Status: statusScheduled, PublishedAt: timePtr(past)},
	)
	svc := newService(store, &fakeLock{acquired: true}, &fakeInvalidator{}, now)

	out, err := svc.Run(context.Background(), DefaultLimit)
	if err != nil {
		t.Fatalf("Run err = %v, want nil", err)
	}
	if out != "已上架 2 条" {
		t.Fatalf("out = %q, want %q", out, "已上架 2 条")
	}
}

// --- negative / fail-closed cases ---

func TestPublishDueInvalidLimit(t *testing.T) {
	now := mustTime(t, "2026-01-01 12:00:00")
	past := mustTime(t, "2026-01-01 11:00:00")
	store := NewMemoryStore(Seed{ID: 1, Status: statusScheduled, PublishedAt: timePtr(past)})
	svc := newService(store, &fakeLock{acquired: true}, &fakeInvalidator{}, now)

	for _, limit := range []int{0, -1, 501, 1000} {
		count, err := svc.PublishDue(context.Background(), limit)
		if !errors.Is(err, ErrInvalidLimit) {
			t.Fatalf("limit=%d err = %v, want ErrInvalidLimit", limit, err)
		}
		if count != 0 {
			t.Fatalf("limit=%d count = %d, want 0", limit, count)
		}
	}
	if store.Status(1) != statusScheduled {
		t.Fatalf("invalid limit must not publish: status = %d, want scheduled", store.Status(1))
	}
}

// TestPublishDueLockContentionSkips is the "another instance running" normal
// no-work path: Acquire returns ok=false, so nothing is scanned, nothing is
// published and nothing is bumped.
func TestPublishDueLockContentionSkips(t *testing.T) {
	now := mustTime(t, "2026-01-01 12:00:00")
	past := mustTime(t, "2026-01-01 11:00:00")
	store := NewMemoryStore(Seed{ID: 1, Status: statusScheduled, PublishedAt: timePtr(past)})
	lock := &fakeLock{acquired: false}
	inv := &fakeInvalidator{}
	svc := newService(store, lock, inv, now)

	count, err := svc.PublishDue(context.Background(), DefaultLimit)
	if err != nil {
		t.Fatalf("lock contention err = %v, want nil (normal no-work)", err)
	}
	if count != 0 {
		t.Fatalf("count = %d, want 0", count)
	}
	if store.Status(1) != statusScheduled {
		t.Fatalf("status = %d, want scheduled (untouched)", store.Status(1))
	}
	if inv.bumps != 0 {
		t.Fatalf("bumps = %d, want 0", inv.bumps)
	}
	if lock.releases != 0 {
		t.Fatalf("release = %d, want 0 (never acquired)", lock.releases)
	}
}

func TestPublishDueLockAcquireFailure(t *testing.T) {
	now := mustTime(t, "2026-01-01 12:00:00")
	past := mustTime(t, "2026-01-01 11:00:00")
	store := NewMemoryStore(Seed{ID: 1, Status: statusScheduled, PublishedAt: timePtr(past)})
	svc := newService(store, &fakeLock{acqErr: errors.New("redis down")}, &fakeInvalidator{}, now)

	_, err := svc.PublishDue(context.Background(), DefaultLimit)
	if err == nil || !strings.Contains(err.Error(), "acquire lock") {
		t.Fatalf("err = %v, want acquire lock failure", err)
	}
	if store.Status(1) != statusScheduled {
		t.Fatalf("acquire failure must not publish")
	}
}

// TestPublishDueLockReleaseFailure locks fail-closed on a release failure: the
// rows were already published, but the command must report an error rather than
// a false success.
func TestPublishDueLockReleaseFailure(t *testing.T) {
	now := mustTime(t, "2026-01-01 12:00:00")
	past := mustTime(t, "2026-01-01 11:00:00")
	store := NewMemoryStore(Seed{ID: 1, Status: statusScheduled, PublishedAt: timePtr(past)})
	svc := newService(store, &fakeLock{acquired: true, relErr: errors.New("redis down")}, &fakeInvalidator{}, now)

	_, err := svc.PublishDue(context.Background(), DefaultLimit)
	if err == nil || !strings.Contains(err.Error(), "release lock") {
		t.Fatalf("err = %v, want release lock failure", err)
	}
	// The work happened (v11 finally semantics: publish committed, release then
	// failed); the command still fails so it is never a silent success.
	if store.Status(1) != statusApproved {
		t.Fatalf("status = %d, want approved (publish committed before release failure)", store.Status(1))
	}
}

// TestPublishDueStoreReadFailure locks fail-closed on a read failure and proves
// the lock is still released (no stuck lock) after the error.
func TestPublishDueStoreReadFailure(t *testing.T) {
	now := mustTime(t, "2026-01-01 12:00:00")
	store := NewMemoryStore(Seed{ID: 1, Status: statusScheduled, PublishedAt: timePtr(mustTime(t, "2026-01-01 11:00:00"))})
	store.FailDue(errors.New("db down"))
	lock := &fakeLock{acquired: true}
	svc := newService(store, lock, &fakeInvalidator{}, now)

	_, err := svc.PublishDue(context.Background(), DefaultLimit)
	if err == nil {
		t.Fatalf("err = nil, want store read failure")
	}
	if lock.releases != 1 {
		t.Fatalf("releases = %d, want 1 (lock released after failure)", lock.releases)
	}
}

// TestPublishDueStoreWriteFailure locks fail-closed on a conditional-update
// failure: the error propagates and the bump never fires for a failed scan.
func TestPublishDueStoreWriteFailure(t *testing.T) {
	now := mustTime(t, "2026-01-01 12:00:00")
	store := NewMemoryStore(Seed{ID: 1, Status: statusScheduled, PublishedAt: timePtr(mustTime(t, "2026-01-01 11:00:00"))})
	store.FailPublish(errors.New("db down"))
	inv := &fakeInvalidator{}
	svc := newService(store, &fakeLock{acquired: true}, inv, now)

	_, err := svc.PublishDue(context.Background(), DefaultLimit)
	if err == nil {
		t.Fatalf("err = nil, want store write failure")
	}
	if inv.bumps != 0 {
		t.Fatalf("bumps = %d, want 0 (failed scan never bumps)", inv.bumps)
	}
}

// TestPublishDueBumpFailureFailClosed locks the v11 "bump throws → command
// fails" semantics: rows are published (auto-committed per row) but the overall
// command reports failure.
func TestPublishDueBumpFailureFailClosed(t *testing.T) {
	now := mustTime(t, "2026-01-01 12:00:00")
	store := NewMemoryStore(Seed{ID: 1, Status: statusScheduled, PublishedAt: timePtr(mustTime(t, "2026-01-01 11:00:00"))})
	inv := &fakeInvalidator{err: errors.New("valkey down")}
	svc := newService(store, &fakeLock{acquired: true}, inv, now)

	_, err := svc.PublishDue(context.Background(), DefaultLimit)
	if err == nil || !strings.Contains(err.Error(), "bump vod domain") {
		t.Fatalf("err = %v, want bump vod domain failure", err)
	}
	if store.Status(1) != statusApproved {
		t.Fatalf("status = %d, want approved (row published before bump failed)", store.Status(1))
	}
}

func TestPublishDueMissingDependencies(t *testing.T) {
	now := mustTime(t, "2026-01-01 12:00:00")
	past := mustTime(t, "2026-01-01 11:00:00")

	cases := []struct {
		name       string
		store      Store
		lock       Lock
		invalidate DomainInvalidator
		wantSubstr string
	}{
		{name: "nil store", store: nil, lock: &fakeLock{acquired: true}, invalidate: &fakeInvalidator{}, wantSubstr: "store not configured"},
		{name: "nil lock", store: NewMemoryStore(Seed{ID: 1, Status: statusScheduled, PublishedAt: timePtr(past)}), lock: nil, invalidate: &fakeInvalidator{}, wantSubstr: "lock not configured"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			svc := newService(c.store, c.lock, c.invalidate, now)
			_, err := svc.PublishDue(context.Background(), DefaultLimit)
			if err == nil || !strings.Contains(err.Error(), c.wantSubstr) {
				t.Fatalf("err = %v, want substring %q", err, c.wantSubstr)
			}
		})
	}
}

// TestPublishDueMissingInvalidatorFailClosed locks the missing-invalidator
// fail-closed path: publishing without a cache bump would leave cached pages
// stale, so it must error (only when count > 0).
func TestPublishDueMissingInvalidatorFailClosed(t *testing.T) {
	now := mustTime(t, "2026-01-01 12:00:00")
	past := mustTime(t, "2026-01-01 11:00:00")

	// count == 0: nil invalidator is fine (no bump needed).
	empty := NewMemoryStore()
	svcEmpty := newService(empty, &fakeLock{acquired: true}, nil, now)
	if _, err := svcEmpty.PublishDue(context.Background(), DefaultLimit); err != nil {
		t.Fatalf("empty scan with nil invalidator err = %v, want nil", err)
	}

	// count > 0: nil invalidator must fail closed.
	store := NewMemoryStore(Seed{ID: 1, Status: statusScheduled, PublishedAt: timePtr(past)})
	svc := newService(store, &fakeLock{acquired: true}, nil, now)
	_, err := svc.PublishDue(context.Background(), DefaultLimit)
	if err == nil || !strings.Contains(err.Error(), "invalidator not configured") {
		t.Fatalf("err = %v, want invalidator not configured", err)
	}
}

// TestD02 is the domain-02 entry for the vod:publish-due command. It aggregates
// the specification's C-section "4定时→1 由 vod:publish-due 上架" behavior plus
// its negatives so `go test -run '^TestD02$'` runs real cases (no zero-test
// pass). V 对照条目为 commands.tsv 的 `02 vod:publish-due`（VodPublishDue.php:21）。
func TestD02(t *testing.T) {
	t.Run("publish_due_rows", TestPublishDuePublishesDueRows)
	t.Run("limit_and_order", TestPublishDueRespectsLimitAndOrder)
	t.Run("replay_idempotent", TestPublishDueReplayIsIdempotent)
	t.Run("run_output", TestRunOutput)
	t.Run("invalid_limit", TestPublishDueInvalidLimit)
	t.Run("lock_contention_skips", TestPublishDueLockContentionSkips)
	t.Run("lock_acquire_failure", TestPublishDueLockAcquireFailure)
	t.Run("lock_release_failure", TestPublishDueLockReleaseFailure)
	t.Run("store_read_failure", TestPublishDueStoreReadFailure)
	t.Run("store_write_failure", TestPublishDueStoreWriteFailure)
	t.Run("bump_failure", TestPublishDueBumpFailureFailClosed)
	t.Run("missing_dependencies", TestPublishDueMissingDependencies)
	t.Run("missing_invalidator", TestPublishDueMissingInvalidatorFailClosed)
}
