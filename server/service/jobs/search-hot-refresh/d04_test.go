package searchhotrefresh

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/bufferflush"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/querylog"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestD04 is the D04 domain acceptance entry for the search:hot-refresh command
// (commands.tsv 04 search:hot-refresh, 04-search.md A7/G7; the CLI twin of
// V21550 POST /admin/search-logs/refresh-hot). It aggregates the positive and
// negative cases owned by this slice:
//
//  1. the command drives the real querylog.Refresher over the real
//     querylog.Flusher into SQLite — the buffered search words land in
//     search_query_log, the hot cache is invalidated, and the v11 output is
//     rendered (positive, G07);
//  2. a locked=false flush renders the "已有刷写者…跳过" output but still
//     invalidates the hot cache (v11 bumps unconditionally);
//  3. a flush failure fails closed — Run returns a non-nil error so the
//     schedule worker records failed, never success (negative);
//  4. the SearchHotCache bump (SETNX baseline + INCR) advances the cache
//     version and propagates a real failure (the refresher swallows it only
//     after a committed flush).
//
// The granular TestXxx tests in command_test.go / hotcache_test.go cover the
// individual branches; this entry runs the full Record → flush → refresh →
// invalidate → render chain against SQLite, so a `-run '^TestD04$'` run is
// never empty and never delegates to a placeholder.
func TestD04(t *testing.T) {
	ctx := context.Background()

	t.Run("G07/refresh_flushes_invalidates_and_renders", func(t *testing.T) {
		buf := newMemBuffer()
		rec := querylog.NewRecorder(buf, newMemSetNX())

		// alpha once (guest); beta twice under different users (dedupe does not
		// collapse distinct user_id); hello twice under the same key (dedupe
		// collapses it to one).
		for _, in := range []querylog.Input{
			{Wd: "alpha", Modules: []string{"vod"}, Lang: "zh-Hans", UserID: 0, Enabled: true, DedupeSec: 120},
			{Wd: "beta", Modules: []string{"vod"}, Lang: "zh-Hans", UserID: 1, Enabled: true, DedupeSec: 120},
			{Wd: "beta", Modules: []string{"vod"}, Lang: "zh-Hans", UserID: 2, Enabled: true, DedupeSec: 120},
			{Wd: "hello", Modules: []string{"vod"}, Lang: "zh-Hans", UserID: 0, Enabled: true, DedupeSec: 120},
			{Wd: "hello", Modules: []string{"vod"}, Lang: "zh-Hans", UserID: 0, Enabled: true, DedupeSec: 120},
		} {
			if err := rec.Record(ctx, in); err != nil {
				t.Fatalf("Record(%q): %v", in.Wd, err)
			}
		}

		// The real command drives the real refresher over the real Flusher
		// into SQLite, then invalidates the hot cache.
		db := openSearchHotDB(t)
		hot := &fakeHot{}
		cmd := New(querylog.NewRefresher(&flushServiceAdapter{db: db, buf: buf}, hot))

		out, err := cmd.Run(ctx)
		if err != nil {
			t.Fatalf("Run() error = %v, want nil", err)
		}
		if want := "搜索关键词缓冲：1 个批次，4 行"; out != want {
			t.Fatalf("Run() output = %q, want %q", out, want)
		}
		if !hot.called {
			t.Fatal("hot cache not invalidated after refresh")
		}

		var rows int64
		if err := db.Raw("SELECT COUNT(*) FROM search_query_log").Scan(&rows).Error; err != nil {
			t.Fatalf("count rows: %v", err)
		}
		if rows != 4 {
			t.Fatalf("search_query_log rows after refresh = %d, want 4 (alpha 1 + beta 2 + hello 1)", rows)
		}
	})

	t.Run("G07/locked_false_skips_but_invalidates", func(t *testing.T) {
		fl := &fakeFlush{res: bufferflush.FlushResult{Locked: false}}
		hot := &fakeHot{}
		cmd := New(querylog.NewRefresher(fl, hot))

		out, err := cmd.Run(ctx)
		if err != nil {
			t.Fatalf("Run = %v", err)
		}
		if want := "已有刷写者在处理搜索关键词缓冲，本次跳过"; out != want {
			t.Fatalf("output = %q, want %q", out, want)
		}
		if !hot.called {
			t.Fatal("hot cache not invalidated on locked=false")
		}
	})

	t.Run("G07/flush_failure_fails_closed", func(t *testing.T) {
		fl := &fakeFlush{err: errors.New("db down")}
		hot := &fakeHot{}
		cmd := New(querylog.NewRefresher(fl, hot))

		if _, err := cmd.Run(ctx); err == nil {
			t.Fatal("Run = nil, want flush error (fail-closed)")
		}
		if hot.called {
			t.Fatal("hot cache invalidated despite flush failure")
		}
	})

	t.Run("negative/nil_refresher_fails_closed", func(t *testing.T) {
		cmd := New(nil)
		if _, err := cmd.Run(ctx); err == nil {
			t.Fatal("Run(nil refresher) = nil, want error")
		}
	})

	t.Run("negative/hot_cache_bump_advances_and_propagates", func(t *testing.T) {
		fc := &fakeCache{}
		c := NewSearchHotCache(fc, "")
		if err := c.Invalidate(ctx); err != nil {
			t.Fatalf("Invalidate = %v", err)
		}
		if len(fc.setNXCalled) != 1 || len(fc.incrCalled) != 1 {
			t.Fatalf("SetNX/Incr calls = %d/%d, want 1/1", len(fc.setNXCalled), len(fc.incrCalled))
		}
		if fc.setNXCalled[0] != "cachever:search_hot" || fc.incrCalled[0] != "cachever:search_hot" {
			t.Fatalf("keys = %v/%v, want cachever:search_hot", fc.setNXCalled, fc.incrCalled)
		}
		// A real failure propagates (the refresher swallows it only after a
		// committed flush).
		fc.err = errors.New("valkey down")
		if err := c.Invalidate(ctx); err == nil {
			t.Fatal("Invalidate = nil, want propagated error")
		}
	})
}

// ---- end-to-end fakes / helpers ----

// memBuffer is an in-memory querylog.Buffer (the CounterBuffer accumulation
// half) standing in for the real D16 jobs/buffer CounterBuffer.
type memBuffer struct {
	mu     sync.Mutex
	counts map[string]uint32
}

func newMemBuffer() *memBuffer { return &memBuffer{counts: map[string]uint32{}} }

func (b *memBuffer) Incr(_ context.Context, member string, by uint32) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.counts[member] += by
	return nil
}

// memSetNX is an in-memory querylog.SetNXer for the dedupe slot.
type memSetNX struct {
	mu   sync.Mutex
	keys map[string]time.Time
	now  func() time.Time
}

func newMemSetNX() *memSetNX {
	return &memSetNX{keys: map[string]time.Time{}, now: func() time.Time { return time.Now() }}
}

func (m *memSetNX) SetNX(_ context.Context, key, _ string, ttl time.Duration) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if exp, ok := m.keys[key]; ok && m.now().Before(exp) {
		return false, nil
	}
	m.keys[key] = m.now().Add(ttl)
	return true, nil
}

// flushServiceAdapter adapts a memBuffer to the querylog.FlushService boundary:
// it drains the in-memory buffer through the real querylog.Flusher into SQLite,
// standing in for the D16 bufferflush.Service (which drains the same member =>
// count shape from Valkey) so the command can be exercised end-to-end.
type flushServiceAdapter struct {
	db  *gorm.DB
	buf *memBuffer
}

func (a *flushServiceAdapter) Flush(ctx context.Context, name string) (bufferflush.FlushResult, error) {
	if name != querylog.BufferName {
		return bufferflush.FlushResult{}, errors.New("searchhotrefresh: adapter: unexpected buffer name")
	}
	a.buf.mu.Lock()
	rows := make(map[string]map[string]uint32, len(a.buf.counts))
	for m, c := range a.buf.counts {
		rows[m] = map[string]uint32{querylog.FieldCount: c}
	}
	a.buf.mu.Unlock()
	if err := querylog.NewFlusher().UpsertChunk(ctx, a.db, rows); err != nil {
		return bufferflush.FlushResult{}, err
	}
	return bufferflush.FlushResult{Locked: true, Batches: 1, Rows: len(rows)}, nil
}

// openSearchHotDB opens an isolated SQLite with the search_query_log table (the
// real querylog.Flusher target shape, matching migration
// 20260910000013_create_search_seo_ai_tables.php).
func openSearchHotDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "searchhotrefresh.db")
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec(`CREATE TABLE search_query_log (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
		mid INTEGER NOT NULL DEFAULT 1,
		keyword TEXT NOT NULL DEFAULT '',
		lang TEXT NOT NULL DEFAULT '',
		created_at DATETIME
	)`).Error; err != nil {
		t.Fatalf("create search_query_log: %v", err)
	}
	return db
}
