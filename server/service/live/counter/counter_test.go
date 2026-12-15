package counter

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/live/hits"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/visibility"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func utc(y int, mo time.Month, d, h, mi, s int) time.Time {
	return time.Date(y, mo, d, h, mi, s, 0, time.UTC)
}

// --- SQLite adapters for the delivered stores ---------------------------------

// visStore adapts the live table to visibility.Store (status-only read).
type visStore struct{ db *gorm.DB }

func (s *visStore) FindStatus(ctx context.Context, id uint32) (visibility.Status, bool, error) {
	var row struct {
		Status int8 `gorm:"column:status"`
	}
	err := s.db.WithContext(ctx).Table("live").
		Select("status").Where("id = ?", id).Take(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, false, nil
		}
		return 0, false, err
	}
	return visibility.Status(row.Status), true, nil
}

// hitsStore adapts the live table to hits.Store (five counter columns).
type hitsStore struct{ db *gorm.DB }

func (s *hitsStore) FindSnapshot(ctx context.Context, id uint32) (hits.Snapshot, error) {
	var row struct {
		Hits      uint32     `gorm:"column:hits"`
		HitsDay   uint32     `gorm:"column:hits_day"`
		HitsWeek  uint32     `gorm:"column:hits_week"`
		HitsMonth uint32     `gorm:"column:hits_month"`
		HitsAt    *time.Time `gorm:"column:hits_at"`
	}
	err := s.db.WithContext(ctx).Table("live").
		Select("hits", "hits_day", "hits_week", "hits_month", "hits_at").
		Where("id = ?", id).Take(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return hits.Snapshot{}, nil
		}
		return hits.Snapshot{}, err
	}
	return hits.Snapshot{
		Hits:      row.Hits,
		HitsDay:   row.HitsDay,
		HitsWeek:  row.HitsWeek,
		HitsMonth: row.HitsMonth,
		HitsAt:    unixOrZero(row.HitsAt),
	}, nil
}

// --- test harness -------------------------------------------------------------

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type env struct {
	db     *gorm.DB
	svc    *Service
	buffer *MemoryBuffer
	clk    *testClock
}

func newEnv(t *testing.T) *env {
	t.Helper()
	clk := &testClock{t: utc(2024, time.June, 5, 12, 0, 0)}

	dsn := filepath.Join(t.TempDir(), "live-counter.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)

	if err := db.Exec(`
		CREATE TABLE live (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			status INTEGER NOT NULL DEFAULT 1,
			hits INTEGER NOT NULL DEFAULT 0,
			hits_day INTEGER NOT NULL DEFAULT 0,
			hits_week INTEGER NOT NULL DEFAULT 0,
			hits_month INTEGER NOT NULL DEFAULT 0,
			hits_at DATETIME
		)
	`).Error; err != nil {
		t.Fatalf("create table live: %v", err)
	}

	visSvc := visibility.New(&visStore{db: db})
	hitsSvc := hits.New(&hitsStore{db: db})
	buffer := NewMemoryBuffer()
	cache := NewMemoryCache(clk.Now)
	flusher := NewSQLFlusher(db, clk.Now)
	svc := New(visSvc, hitsSvc, buffer, cache, flusher, WithClock(clk.Now))

	return &env{db: db, svc: svc, buffer: buffer, clk: clk}
}

// seed inserts one synthetic live row. at==nil leaves hits_at NULL (never hit).
func (e *env) seed(id uint32, status int8, h, d, w, m uint32, at *time.Time) {
	if err := e.db.Exec(
		`INSERT INTO live (id, status, hits, hits_day, hits_week, hits_month, hits_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, status, h, d, w, m, at,
	).Error; err != nil {
		panic(err)
	}
}

// counters reads the four persisted counter columns for id.
func (e *env) counters(id uint32) (h, d, w, m uint32) {
	var row struct {
		Hits      uint32 `gorm:"column:hits"`
		HitsDay   uint32 `gorm:"column:hits_day"`
		HitsWeek  uint32 `gorm:"column:hits_week"`
		HitsMonth uint32 `gorm:"column:hits_month"`
	}
	if err := e.db.Table("live").
		Select("hits", "hits_day", "hits_week", "hits_month").
		Where("id = ?", id).Take(&row).Error; err != nil {
		panic(err)
	}
	return row.Hits, row.HitsDay, row.HitsWeek, row.HitsMonth
}

// flusherFunc adapts a plain function to the Flusher contract for fault
// injection in tests.
type flusherFunc func(ctx context.Context, chunks map[uint32]uint32) error

func (f flusherFunc) UpsertChunk(ctx context.Context, chunks map[uint32]uint32) error {
	return f(ctx, chunks)
}

// newServiceSharing returns a second Service that shares env's buffer and
// database, simulating a second node in a two-node synthetic counting setup
// (same SQLite connection + same in-memory buffer). It gets its own cache and
// flusher, matching how a real second node would own its own process-local
// adapters while sharing the Valkey buffer and the MySQL rows.
func newServiceSharing(e *env) *Service {
	visSvc := visibility.New(&visStore{db: e.db})
	hitsSvc := hits.New(&hitsStore{db: e.db})
	cache := NewMemoryCache(e.clk.Now)
	flusher := NewSQLFlusher(e.db, e.clk.Now)
	return New(visSvc, hitsSvc, e.buffer, cache, flusher, WithClock(e.clk.Now))
}

// TestD13 is the D13 domain entry point for the live hit-counter wiring. It
// groups the G4 acceptance assertions (and the R16 wiring locks) so checkgojson
// can verify non-empty run/pass events for this domain.
func TestD13(t *testing.T) {
	t.Run("G04", func(t *testing.T) {
		t.Run("hit_30_flush_adds_30", TestHit30TimesFlushAdds30)
		t.Run("flush_non_rolling_40_day_old", TestFlushNonRolling40DayOldChannel)
		t.Run("hit_disabled_or_missing_404", TestHitDisabledOrMissingNotFound)
		t.Run("hit_visible_cache_300s", TestHitVisibleCache300s)
		t.Run("hit_visible_cache_caches_false", TestHitVisibleCacheCachesFalse)
	})
	t.Run("R16", func(t *testing.T) {
		t.Run("peek_before_incr_order", TestHitPeekBeforeIncrOrder)
		t.Run("flush_drops_deleted_channel", TestFlushDropsDeletedChannel)
		t.Run("flush_empty_and_zero_noop", TestFlushEmptyAndZeroChunkIsNoop)
	})
	t.Run("recovery", func(t *testing.T) {
		t.Run("flush_failure_restores_chunks", TestFlushFailureRestoresChunks)
		t.Run("flush_failure_merges_concurrent_hits", TestFlushFailureMergesConcurrentHits)
	})
}

// --- acceptance (spec 13-live.md G4) ------------------------------------------

// TestHit30TimesFlushAdds30 is the first G4 acceptance: a status=1 channel hit
// 30 times flushes to an exact DB hits=+30 (v11 LiveCounterHttpTest 首条).
func TestHit30TimesFlushAdds30(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.seed(1, 1, 0, 0, 0, 0, nil)

	for i := 0; i < 30; i++ {
		echo, err := e.svc.Hit(ctx, 1)
		if err != nil {
			t.Fatalf("hit %d: %v", i, err)
		}
		if echo.Hits != uint32(i+1) {
			t.Fatalf("hit %d echo.hits = %d, want %d", i, echo.Hits, i+1)
		}
	}

	if err := e.svc.Flush(ctx); err != nil {
		t.Fatalf("flush: %v", err)
	}
	h, _, _, _ := e.counters(1)
	if h != 30 {
		t.Fatalf("hits after flush = %d, want 30", h)
	}
}

// TestFlushNonRolling40DayOldChannel is the second G4 acceptance (v11 D28): a
// channel last hit 40 days ago with persisted [100,5,6,7], hit 4 times, flushes
// to [104,9,10,11] — day/week/month never reset (rolling=false).
func TestFlushNonRolling40DayOldChannel(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	old := e.clk.t.AddDate(0, 0, -40)
	e.seed(1, 1, 100, 5, 6, 7, &old)

	for i := 0; i < 4; i++ {
		if _, err := e.svc.Hit(ctx, 1); err != nil {
			t.Fatalf("hit %d: %v", i, err)
		}
	}
	if err := e.svc.Flush(ctx); err != nil {
		t.Fatalf("flush: %v", err)
	}

	h, d, w, m := e.counters(1)
	if [4]uint32{h, d, w, m} != [4]uint32{104, 9, 10, 11} {
		t.Fatalf("counters after flush = [%d,%d,%d,%d], want [104,9,10,11]", h, d, w, m)
	}
}

// TestHitDisabledOrMissingNotFound is the third G4 acceptance: a disabled or
// missing channel hits to a single 404 (ErrNotFound), indistinguishable.
func TestHitDisabledOrMissingNotFound(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.seed(1, 0, 0, 0, 0, 0, nil) // status=0

	if _, err := e.svc.Hit(ctx, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Hit(disabled) err = %v, want ErrNotFound", err)
	}
	if _, err := e.svc.Hit(ctx, 999999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Hit(missing) err = %v, want ErrNotFound", err)
	}
	if Code(ErrNotFound) != visibility.CodeNotFound {
		t.Fatalf("Code(ErrNotFound) = %q, want %q", Code(ErrNotFound), visibility.CodeNotFound)
	}
}

// --- wiring locks (wave8 R16 leftovers) ---------------------------------------

// TestHitPeekBeforeIncrOrder locks the CounterBuffer peek/incr order: the echo
// is snapshot + this hit (+1) + the PENDING increment read BEFORE incr. With a
// 3-buffered channel the echo is [14,9,10,11]; reading after incr would yield
// [15,10,11,12] (v11 HitsRoller doc: "必须在 incr() 之前读快照与增量").
func TestHitPeekBeforeIncrOrder(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	at := e.clk.t // same day as now
	e.seed(1, 1, 10, 5, 6, 7, &at)
	e.buffer.Incr(ctx, 1, 3) // already-buffered increment

	echo, err := e.svc.Hit(ctx, 1)
	if err != nil {
		t.Fatalf("hit: %v", err)
	}
	want := Echo{Hits: 14, HitsDay: 9, HitsWeek: 10, HitsMonth: 11}
	if echo != want {
		t.Fatalf("echo = %+v, want %+v", echo, want)
	}
	if got := e.buffer.Peek(ctx, 1); got != 4 {
		t.Fatalf("buffer pending after hit = %d, want 4", got)
	}
}

// TestFlushDropsDeletedChannel locks the "deleted channel is not re-inserted"
// leftover: a buffered increment for a now-deleted channel is dropped by the
// flush (v11 UPDATE ... JOIN never inserts a missing row).
func TestFlushDropsDeletedChannel(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.seed(1, 1, 0, 0, 0, 0, nil)
	e.buffer.Incr(ctx, 1, 9)

	if err := e.db.Exec(`DELETE FROM live WHERE id = 1`).Error; err != nil {
		t.Fatalf("delete: %v", err)
	}
	var before int64
	if err := e.db.Table("live").Count(&before).Error; err != nil {
		t.Fatalf("count before: %v", err)
	}

	if err := e.svc.Flush(ctx); err != nil {
		t.Fatalf("flush: %v", err)
	}

	var after int64
	if err := e.db.Table("live").Count(&after).Error; err != nil {
		t.Fatalf("count after: %v", err)
	}
	if after != before {
		t.Fatalf("live count after flush = %d, want %d (no re-insert)", after, before)
	}
}

// TestHitVisibleCache300s locks the 300s hit-visible cache: a cached
// visible=true survives a DB disable within the TTL, and expires after 300s so
// the next hit re-resolves and 404s.
func TestHitVisibleCache300s(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.seed(1, 1, 0, 0, 0, 0, nil)

	if _, err := e.svc.Hit(ctx, 1); err != nil {
		t.Fatalf("hit: %v", err)
	}

	if err := e.db.Exec(`UPDATE live SET status = 0 WHERE id = 1`).Error; err != nil {
		t.Fatalf("disable: %v", err)
	}
	if _, err := e.svc.Hit(ctx, 1); err != nil {
		t.Fatalf("hit after disable (cached visible) err = %v, want nil within TTL", err)
	}

	e.clk.Advance(VisibleCacheTTL + time.Second)
	if _, err := e.svc.Hit(ctx, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("hit after TTL expiry err = %v, want ErrNotFound", err)
	}
}

// TestHitVisibleCacheCachesFalse locks the other half of the cache: a cached
// visible=false survives a DB enable within the TTL (both booleans are cached).
func TestHitVisibleCacheCachesFalse(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.seed(2, 0, 0, 0, 0, 0, nil) // disabled

	if _, err := e.svc.Hit(ctx, 2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Hit(disabled) err = %v, want ErrNotFound", err)
	}

	if err := e.db.Exec(`UPDATE live SET status = 1 WHERE id = 2`).Error; err != nil {
		t.Fatalf("enable: %v", err)
	}
	if _, err := e.svc.Hit(ctx, 2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("hit after enable (cached false) err = %v, want ErrNotFound within TTL", err)
	}
}

// TestFlushEmptyAndZeroChunkIsNoop locks the upsertChunk skip contract at the
// wiring level: an empty buffer flushes to a no-op, and a zero increment never
// touches a column (hits.Merge n==0 leaves the row — including hits_at —
// unchanged).
func TestFlushEmptyAndZeroChunkIsNoop(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	at := e.clk.t.Add(-time.Hour)
	e.seed(1, 1, 100, 5, 6, 7, &at)

	// Empty flush: no error, nothing changed.
	if err := e.svc.Flush(ctx); err != nil {
		t.Fatalf("flush empty: %v", err)
	}

	// A zero-increment chunk must not advance hits_at or any counter.
	e.buffer.Incr(ctx, 1, 0)
	if err := e.svc.Flush(ctx); err != nil {
		t.Fatalf("flush zero: %v", err)
	}
	h, d, w, m := e.counters(1)
	if [4]uint32{h, d, w, m} != [4]uint32{100, 5, 6, 7} {
		t.Fatalf("counters after zero flush = [%d,%d,%d,%d], want [100,5,6,7]", h, d, w, m)
	}
}

// --- flush-failure recovery (closeout T13, basis R01/T49) ---------------------

// TestFlushFailureRestoresChunks locks the count-recovery contract: when the
// flush write fails after the buffer was drained, the drained increments are
// put back into the buffer (not lost), the persisted row is unchanged (the
// upsert is atomic), and a retry applies each hit exactly once — replay never
// double-accumulates.
func TestFlushFailureRestoresChunks(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.seed(1, 1, 0, 0, 0, 0, nil)

	for i := 0; i < 5; i++ {
		if _, err := e.svc.Hit(ctx, 1); err != nil {
			t.Fatalf("hit %d: %v", i, err)
		}
	}

	// Inject a flush failure on the first call only.
	inner := NewSQLFlusher(e.db, e.clk.Now)
	calls := 0
	e.svc.flusher = flusherFunc(func(ctx context.Context, chunks map[uint32]uint32) error {
		calls++
		if calls == 1 {
			return errors.New("injected flush failure")
		}
		return inner.UpsertChunk(ctx, chunks)
	})

	if err := e.svc.Flush(ctx); err == nil {
		t.Fatalf("first flush err = nil, want injected failure")
	}
	// Count recovered: the drained chunk is back in the buffer.
	if got := e.buffer.Peek(ctx, 1); got != 5 {
		t.Fatalf("buffer pending after failed flush = %d, want 5 (recovered)", got)
	}
	// DB unchanged: the atomic upsert persisted nothing on failure.
	if h, _, _, _ := e.counters(1); h != 0 {
		t.Fatalf("hits after failed flush = %d, want 0 (unchanged)", h)
	}

	// Retry: the same 5 hits flush exactly once.
	if err := e.svc.Flush(ctx); err != nil {
		t.Fatalf("retry flush: %v", err)
	}
	if h, _, _, _ := e.counters(1); h != 5 {
		t.Fatalf("hits after retry flush = %d, want 5", h)
	}

	// A further replay finds an empty buffer and is a no-op — no double count.
	if err := e.svc.Flush(ctx); err != nil {
		t.Fatalf("replay flush: %v", err)
	}
	if h, _, _, _ := e.counters(1); h != 5 {
		t.Fatalf("hits after replay = %d, want 5 (no double count)", h)
	}
}

// TestFlushFailureMergesConcurrentHits locks the two-node synthetic counting
// guarantee: while node A's flush is failing (between its DrainAll and its
// restore), node B records hits into the same shared buffer; the restore must
// MERGE node A's drained chunk with node B's increments (add, not overwrite),
// so a retry persists every hit exactly once — none lost, none double-counted.
func TestFlushFailureMergesConcurrentHits(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.seed(1, 1, 0, 0, 0, 0, nil)

	// node A buffers 5 hits.
	for i := 0; i < 5; i++ {
		if _, err := e.svc.Hit(ctx, 1); err != nil {
			t.Fatalf("node A hit %d: %v", i, err)
		}
	}

	// node B shares the same buffer and database.
	nodeB := newServiceSharing(e)

	inner := NewSQLFlusher(e.db, e.clk.Now)
	calls := 0
	e.svc.flusher = flusherFunc(func(ctx context.Context, chunks map[uint32]uint32) error {
		calls++
		if calls == 1 {
			// Between node A's DrainAll and its restore, node B records 3 hits
			// into the now-fresh buffer.
			for i := 0; i < 3; i++ {
				if _, err := nodeB.Hit(ctx, 1); err != nil {
					t.Fatalf("node B hit %d: %v", i, err)
				}
			}
			return errors.New("injected flush failure")
		}
		return inner.UpsertChunk(ctx, chunks)
	})

	if err := e.svc.Flush(ctx); err == nil {
		t.Fatalf("flush err = nil, want injected failure")
	}
	// node A's 5 restored + node B's 3 concurrent = 8 pending; nothing lost.
	if got := e.buffer.Peek(ctx, 1); got != 8 {
		t.Fatalf("buffer pending after failed flush = %d, want 8 (5 restored + 3 concurrent)", got)
	}

	// Retry persists exactly 8: node B's hits are not lost, node A's not doubled.
	if err := e.svc.Flush(ctx); err != nil {
		t.Fatalf("retry flush: %v", err)
	}
	if h, _, _, _ := e.counters(1); h != 8 {
		t.Fatalf("hits after retry flush = %d, want 8", h)
	}
}
