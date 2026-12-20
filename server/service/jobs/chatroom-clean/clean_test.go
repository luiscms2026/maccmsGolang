package chatroomclean

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fixedNow is the wall clock the tests pin the cutoff to.
var fixedNow = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

// staticResolver is a RetainDaysResolver stub returning a fixed value.
type staticResolver int

func (r staticResolver) RetainDays(context.Context) (int, error) { return int(r), nil }

// errResolver is a RetainDaysResolver stub that always fails with the same
// error (config authority unavailable).
type errResolver struct{ err error }

func (r errResolver) RetainDays(context.Context) (int, error) { return 0, r.err }

func newTestCleaner(store Store, days int) *Cleaner {
	c := New(store, staticResolver(days))
	c.now = func() time.Time { return fixedNow }
	return c
}

func msgAt(id int64, created time.Time) Message {
	return Message{ID: id, CreatedAt: created}
}

// TestCleanRetainDaysZeroSkips locks the retain_days<=0 contract: no delete, no
// store mutation, Skipped=true, and the store is not even consulted.
func TestCleanRetainDaysZeroSkips(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		msgAt(1, fixedNow.Add(-30*24*time.Hour)), // long-expired
		msgAt(2, fixedNow),                       // fresh
	)

	res, err := newTestCleaner(store, 0).Clean(ctx)
	if err != nil {
		t.Fatalf("Clean(retain_days=0) = %v, want nil", err)
	}
	if !res.Skipped || res.Deleted != 0 || res.Days != 0 {
		t.Fatalf("Clean(retain_days=0) = %+v, want Skipped=true Deleted=0 Days=0", res)
	}
	if got := res.Summary(); got != "config.chatroom.retain_days<=0，不自动清理，跳过" {
		t.Fatalf("Summary() = %q, want the v11 skip line", got)
	}

	if n := len(store.Snapshot()); n != 2 {
		t.Fatalf("rows after Clean(retain_days=0) = %d, want 2 (nothing deleted)", n)
	}
}

// TestCleanRetainDaysNegativeSkips locks that a negative retain_days also skips
// (v11 `<=0`), with no error — unlike notify:prune's out-of-range days, v11
// ChatroomClean never errors on days, it only skips.
func TestCleanRetainDaysNegativeSkips(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		msgAt(1, fixedNow.Add(-30*24*time.Hour)),
		msgAt(2, fixedNow),
	)

	res, err := newTestCleaner(store, -1).Clean(ctx)
	if err != nil {
		t.Fatalf("Clean(retain_days=-1) = %v, want nil (v11 skips, never errors)", err)
	}
	if !res.Skipped || res.Deleted != 0 {
		t.Fatalf("Clean(retain_days=-1) = %+v, want Skipped=true Deleted=0", res)
	}
	if n := len(store.Snapshot()); n != 2 {
		t.Fatalf("rows after Clean(retain_days=-1) = %d, want 2 (nothing deleted)", n)
	}
}

// TestCleanDeletesOnlyOverAgeRows locks the created_at cutoff: rows strictly
// older than now-days*86400s are deleted, rows at the cutoff boundary and
// inside the window survive. The cutoff is strict (<, not <=), matching v11
// `where created_at < threshold`.
func TestCleanDeletesOnlyOverAgeRows(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		msgAt(1, fixedNow.Add(-2*24*time.Hour)), // older than 1 day → deleted
		msgAt(2, fixedNow.Add(-25*time.Hour)),   // over-age → deleted
		msgAt(3, fixedNow.Add(-24*time.Hour)),   // exactly the 1-day cutoff → survives
		msgAt(4, fixedNow.Add(-time.Hour)),      // inside window → survives
		msgAt(5, fixedNow),                      // fresh → survives
	)

	res, err := newTestCleaner(store, 1).Clean(ctx)
	if err != nil {
		t.Fatalf("Clean(retain_days=1) = %v", err)
	}
	if res.Skipped || res.Deleted != 2 || res.Days != 1 {
		t.Fatalf("Clean(retain_days=1) = %+v, want Skipped=false Deleted=2 Days=1", res)
	}
	if got := res.Summary(); got != "已清理 2 行超过 1 天的聊天室历史消息" {
		t.Fatalf("Summary() = %q, want the v11 cleaned line", got)
	}

	rows := store.Snapshot()
	if len(rows) != 3 {
		t.Fatalf("rows after Clean(retain_days=1) = %d, want 3 (ids 3, 4, 5 survive)", len(rows))
	}
	ids := map[int64]bool{}
	for _, r := range rows {
		ids[r.ID] = true
	}
	if !ids[3] || !ids[4] || !ids[5] {
		t.Fatalf("surviving ids = %v, want {3, 4, 5}", ids)
	}
}

// TestCleanIdempotent locks the idempotence contract: re-running the same pass
// deletes nothing further (the over-age rows are already gone).
func TestCleanIdempotent(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		msgAt(1, fixedNow.Add(-2*24*time.Hour)),
		msgAt(2, fixedNow.Add(-time.Hour)),
	)
	c := newTestCleaner(store, 1)

	first, err := c.Clean(ctx)
	if err != nil {
		t.Fatalf("first Clean = %v", err)
	}
	if first.Deleted != 1 {
		t.Fatalf("first Clean Deleted = %d, want 1", first.Deleted)
	}

	second, err := c.Clean(ctx)
	if err != nil {
		t.Fatalf("second Clean = %v", err)
	}
	if second.Skipped || second.Deleted != 0 {
		t.Fatalf("second Clean = %+v, want Skipped=false Deleted=0", second)
	}
	if n := len(store.Snapshot()); n != 1 {
		t.Fatalf("rows after two passes = %d, want 1", n)
	}
}

// TestCleanResolverErrorPropagates locks the fail-closed config-read contract:
// a config authority failure is returned verbatim and nothing is deleted — the
// command never guesses a window or reports a fake success.
func TestCleanResolverErrorPropagates(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("config store unavailable")
	store := NewMemoryStore(msgAt(1, fixedNow.Add(-30*24*time.Hour)))

	c := New(store, errResolver{err: boom})
	c.now = func() time.Time { return fixedNow }

	res, err := c.Clean(ctx)
	if !errors.Is(err, boom) {
		t.Fatalf("Clean resolver error = %v, want the raw config error", err)
	}
	if res != (Result{}) {
		t.Fatalf("Clean resolver error res = %+v, want zero Result", res)
	}
	if n := len(store.Snapshot()); n != 1 {
		t.Fatalf("rows after resolver failure = %d, want 1 (nothing deleted)", n)
	}
}

// errStore is a Store stub whose DeleteOlderThan always fails with the same
// error. It pins the failure-path contract: a persistence error is returned
// verbatim and never rewritten into a skipped or fake-success result.
type errStore struct{ err error }

func (e *errStore) DeleteOlderThan(context.Context, time.Time) (int64, error) {
	return 0, e.err
}

// TestCleanStoreErrorPropagates pins that store failures surface verbatim.
func TestCleanStoreErrorPropagates(t *testing.T) {
	boom := errors.New("database unavailable")
	_, err := newTestCleaner(&errStore{err: boom}, 30).Clean(context.Background())
	if !errors.Is(err, boom) {
		t.Fatalf("Clean store error = %v, want the raw database error", err)
	}
}

// TestCleanNilDependencies locks the wiring precondition: a nil store or nil
// resolver fails closed with errMissingDependency instead of panicking or
// reporting a fake success.
func TestCleanNilDependencies(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(msgAt(1, fixedNow))

	cases := []struct {
		name    string
		cleaner *Cleaner
	}{
		{"nil_store", New(nil, staticResolver(30))},
		{"nil_resolver", New(store, nil)},
		{"nil_cleaner", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := c.cleaner.Clean(ctx)
			if !errors.Is(err, errMissingDependency) {
				t.Fatalf("Clean(%s) err = %v, want errMissingDependency", c.name, err)
			}
			if res != (Result{}) {
				t.Fatalf("Clean(%s) res = %+v, want zero Result", c.name, res)
			}
		})
	}
	if n := len(store.Snapshot()); n != 1 {
		t.Fatalf("rows after nil-dependency cases = %d, want 1 (nothing deleted)", n)
	}
}
