package searchcacheclear

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/l2cache"
)

// fixedNow is the wall clock the tests pin the cutoff to.
var fixedNow = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

// failStore is an l2cache.Store stub whose DeleteExpired always fails with the
// same error. It pins the failure-path contract: a persistence error surfaces
// verbatim and is never rewritten into a successful zero-count.
type failStore struct{ err error }

func (f *failStore) Get(context.Context, string) (l2cache.Row, bool, error) {
	return l2cache.Row{}, false, nil
}
func (f *failStore) IncrementHit(context.Context, string, time.Time) error { return nil }
func (f *failStore) Upsert(context.Context, l2cache.Row) error             { return nil }
func (f *failStore) DeleteExpired(context.Context, time.Time) (int64, error) {
	return 0, f.err
}

// TestClearNilDBFailsClosed pins the fail-closed contract: a command built
// without a database must return ErrNotConfigured and a zero Result, never a
// silent success.
func TestClearNilDBFailsClosed(t *testing.T) {
	cmd := New(nil, DefaultCacheMinutes)
	res, err := cmd.Clear(context.Background())
	if !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("Clear(nil db) err = %v, want ErrNotConfigured", err)
	}
	if res != (Result{}) {
		t.Fatalf("Clear(nil db) res = %+v, want zero Result", res)
	}
}

// TestClearDefaultCacheMinutes pins that a cacheMinutes <= 0 falls back to
// DefaultCacheMinutes (20160 = 14 days), matching the search service's
// normalizeConfig — not the l2cache clamp-to-1. A row aged 100 minutes is
// therefore still fresh (it would be deleted under a 1-minute window).
func TestClearDefaultCacheMinutes(t *testing.T) {
	ctx := context.Background()
	now := fixedNow
	db := openVodSearchDB(t)

	seedVodSearch(t, db, "recent", "recent", now.Add(-100*time.Minute))
	seedVodSearch(t, db, "ancient", "ancient", now.Add(-30000*time.Minute)) // > 14 days

	cmd := New(db, 0, WithClock(func() time.Time { return now }))
	res, err := cmd.Clear(ctx)
	if err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if res.Deleted != 1 {
		t.Fatalf("Clear deleted %d, want 1 (only the >14-day row)", res.Deleted)
	}
	if !existsVodSearch(t, db, "recent") {
		t.Fatalf("a 100-minute-old row must survive the default 20160-minute window")
	}
	if existsVodSearch(t, db, "ancient") {
		t.Fatalf("a >14-day-old row must be deleted under the default window")
	}
}

// TestClearStoreErrorPropagates pins that a real delete failure is returned
// verbatim (the scheduler maps a non-nil error to a failed run), never
// swallowed into a fake success.
func TestClearStoreErrorPropagates(t *testing.T) {
	boom := errors.New("vod_search unavailable")
	cmd := newCommand(l2cache.New(&failStore{err: boom}), 5, WithClock(func() time.Time { return fixedNow }))
	_, err := cmd.Clear(context.Background())
	if !errors.Is(err, boom) {
		t.Fatalf("Clear store error = %v, want the raw error", err)
	}
}

// TestOutputFormat pins the v11 command output line for the zero and non-zero
// cases.
func TestOutputFormat(t *testing.T) {
	if got := (Result{Deleted: 0}).Output(); got != "已清理 0 行过期搜索缓存" {
		t.Fatalf("Output(0) = %q", got)
	}
	if got := (Result{Deleted: 7}).Output(); got != "已清理 7 行过期搜索缓存" {
		t.Fatalf("Output(7) = %q", got)
	}
}
