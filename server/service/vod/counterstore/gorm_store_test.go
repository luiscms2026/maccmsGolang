// Gorm store adapter tests. They exercise the production
// counterstore.GormVisibilityStore / GormSnapshotStore — the vod-table
// replacement for the counter package's Memory stores — against an isolated
// temp-file SQLite database whose vod table is created from a hand-built DDL
// mirroring the v11 counter/visibility column shapes (status, recycled_at,
// hits, hits_day, hits_week, hits_month, hits_at). All data is synthetic and
// lives in t.TempDir() — no MySQL, network or real data is involved.
//
// The acceptance surface mirrors domains/02-vod.md G04: a status=0 or recycled
// film Find→invisible (404 not_found), a visible film hit twice adds exactly
// +2 after one flush, and a replayed flush is idempotent (no double add).
package counterstore

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/counter"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/publish"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// counterDDL is the minimal synthetic schema for the Gorm store tests: the
// columns the counter adapters read/write, mirroring the v11 vod migration's
// counter/visibility column shapes. hits_at and recycled_at are nullable
// DATETIME (NULL until first hit / until recycled).
var counterDDL = []string{
	`CREATE TABLE vod (
		id INTEGER PRIMARY KEY,
		status INTEGER NOT NULL DEFAULT 0,
		recycled_at DATETIME,
		hits INTEGER NOT NULL DEFAULT 0,
		hits_day INTEGER NOT NULL DEFAULT 0,
		hits_week INTEGER NOT NULL DEFAULT 0,
		hits_month INTEGER NOT NULL DEFAULT 0,
		hits_at DATETIME
	)`,
}

// openCounterDB opens a temp-file SQLite DB and creates the v11-shaped vod
// table from the hand-built DDL above.
func openCounterDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + filepath.Join(t.TempDir(), "counter.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	for _, stmt := range counterDDL {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("exec ddl: %v", err)
		}
	}
	return db
}

// seedVod inserts one vod row with explicit counter/visibility columns.
func seedVod(t *testing.T, db *gorm.DB, id int64, status int, recycledAt *time.Time, hits, day, week, month uint32, hitsAt *time.Time) {
	t.Helper()
	if err := db.Exec(
		"INSERT INTO vod (id, status, recycled_at, hits, hits_day, hits_week, hits_month, hits_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		id, status, recycledAt, hits, day, week, month, hitsAt,
	).Error; err != nil {
		t.Fatalf("seed vod %d: %v", id, err)
	}
}

// TestD02 groups the counterstore GORM adapter acceptance for the D02 domain
// entry, so checkgojson can verify non-empty run/pass events for this slice.
func TestD02(t *testing.T) {
	t.Run("G04", func(t *testing.T) {
		t.Run("find_invisible_status_or_recycled", testFindInvisible)
		t.Run("hit_invisible_or_missing_returns_not_found", testHitInvisibleNotFound)
		t.Run("hit_replay_adds_two_and_flush_idempotent", testHitReplayAndFlushIdempotent)
	})
}

// testFindInvisible pins the G04 negative half at the adapter level: a status=0
// film and a recycled status=1 film both Find→invisible (counter.Visible
// false), while a status=1 not-recycled film is visible and a missing row
// yields found=false with no error.
func testFindInvisible(t *testing.T) {
	db := openCounterDB(t)
	ctx := context.Background()
	recycled := time.Now().Add(-time.Hour)

	seedVod(t, db, 1, int(publish.StatusApproved), nil, 0, 0, 0, 0, nil)       // visible
	seedVod(t, db, 2, int(publish.StatusPending), nil, 0, 0, 0, 0, nil)        // status=0
	seedVod(t, db, 3, int(publish.StatusApproved), &recycled, 0, 0, 0, 0, nil) // recycled

	vis := NewGormVisibilityStore(db)

	status, ra, found, err := vis.Find(ctx, 1)
	if err != nil || !found {
		t.Fatalf("Find(1) = (%v, %v, %v, %v), want found", status, ra, found, err)
	}
	if !counter.Visible(status, ra) {
		t.Fatalf("Find(1) visible = false, want true (status=1, not recycled)")
	}

	status, ra, found, err = vis.Find(ctx, 2)
	if err != nil || !found || counter.Visible(status, ra) {
		t.Fatalf("Find(2) status=0 → Visible = %v, want false", counter.Visible(status, ra))
	}

	status, ra, found, err = vis.Find(ctx, 3)
	if err != nil || !found || counter.Visible(status, ra) {
		t.Fatalf("Find(3) recycled → Visible = %v, want false", counter.Visible(status, ra))
	}

	if _, _, found, err := vis.Find(ctx, 4); err != nil || found {
		t.Fatalf("Find(4) missing = found=%v err=%v, want found=false err=nil", found, err)
	}
}

// testHitInvisibleNotFound pins the G04 negative half end-to-end: the counter
// Service over the GORM stores rejects every invisible/missing id with
// ErrNotFound (404 not_found) and leaves no buffered increment behind.
func testHitInvisibleNotFound(t *testing.T) {
	db := openCounterDB(t)
	ctx := context.Background()
	recycled := time.Now().Add(-time.Hour)

	seedVod(t, db, 1, int(publish.StatusPending), nil, 0, 0, 0, 0, nil)        // status=0
	seedVod(t, db, 2, int(publish.StatusApproved), &recycled, 0, 0, 0, 0, nil) // recycled

	svc := counter.New(NewGormVisibilityStore(db), NewGormSnapshotStore(db), counter.NewMemoryBuffer())

	for _, id := range []int64{1, 2, 999999} {
		if _, err := svc.Hit(ctx, id); err == nil || counter.Code(err) != counter.CodeNotFound {
			t.Fatalf("Hit(%d) err = %v, want ErrNotFound (404 not_found)", id, err)
		}
	}
}

// testHitReplayAndFlushIdempotent reproduces the G04 acceptance verbatim over
// the GORM stores: a visible, never-hit film hit twice echoes {1,1,1,1} then
// {2,2,2,2}; one flush persists exactly +2 (hits/day/week/month all 2, hits_at
// advanced); a replayed flush is a no-op that does not double-add.
func testHitReplayAndFlushIdempotent(t *testing.T) {
	db := openCounterDB(t)
	ctx := context.Background()

	seedVod(t, db, 1, int(publish.StatusApproved), nil, 0, 0, 0, 0, nil) // visible, never hit

	vis := NewGormVisibilityStore(db)
	snaps := NewGormSnapshotStore(db)
	buf := counter.NewMemoryBuffer()

	svc := counter.New(vis, snaps, buf)
	fl := counter.NewFlusher(snaps)

	first, err := svc.Hit(ctx, 1)
	if err != nil {
		t.Fatalf("Hit(1) first err = %v, want nil (200)", err)
	}
	if first != (counter.Counts{Hits: 1, HitsDay: 1, HitsWeek: 1, HitsMonth: 1}) {
		t.Fatalf("Hit(1) first = %+v, want {1,1,1,1}", first)
	}

	second, err := svc.Hit(ctx, 1)
	if err != nil {
		t.Fatalf("Hit(1) second err = %v, want nil (200)", err)
	}
	if second != (counter.Counts{Hits: 2, HitsDay: 2, HitsWeek: 2, HitsMonth: 2}) {
		t.Fatalf("Hit(1) second = %+v, want {2,2,2,2} (replay +2)", second)
	}

	// Persisted counters are still untouched before the flush (buffered).
	if snap, _ := snaps.FindSnapshot(ctx, 1); snap != (counter.Snapshot{}) {
		t.Fatalf("pre-flush snapshot = %+v, want zero (still buffered)", snap)
	}

	res, err := fl.Flush(ctx, buf, counter.NameHits)
	if err != nil {
		t.Fatalf("Flush(vod_hits) err = %v, want nil", err)
	}
	if res.Members != 1 {
		t.Fatalf("Flush members = %d, want 1", res.Members)
	}

	snap, _ := snaps.FindSnapshot(ctx, 1)
	// rolling merge on a never-hit row (hits_at=0) resets day/week/month to the
	// buffered chunk n=2; hits=2 and hits_at advances to the flush time.
	if snap.Hits != 2 || snap.HitsDay != 2 || snap.HitsWeek != 2 || snap.HitsMonth != 2 {
		t.Fatalf("post-flush snapshot = %+v, want hits/day/week/month all 2", snap)
	}
	if snap.HitsAt == 0 {
		t.Fatalf("post-flush HitsAt = 0, want non-zero (flush advances hits_at)")
	}

	// Idempotent replay: the drain happened before the write, so a second flush
	// over the same buffer finds nothing pending and must not double-add.
	res, err = fl.Flush(ctx, buf, counter.NameHits)
	if err != nil {
		t.Fatalf("second Flush err = %v, want nil", err)
	}
	if res.Members != 0 {
		t.Fatalf("second Flush members = %d, want 0", res.Members)
	}
	if snap2, _ := snaps.FindSnapshot(ctx, 1); snap2 != snap {
		t.Fatalf("second flush changed snapshot: %+v -> %+v (must be idempotent)", snap, snap2)
	}
}

// TestGormSnapshotStoreFindSnapshot reads the five persisted counter columns
// through the adapter: non-null hits_at maps to its unix seconds, NULL hits_at
// maps to 0, and a missing row folds to a zero Snapshot with a nil error.
func TestGormSnapshotStoreFindSnapshot(t *testing.T) {
	db := openCounterDB(t)
	ctx := context.Background()
	hitAt := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)

	seedVod(t, db, 1, 0, nil, 100, 5, 6, 7, &hitAt)
	seedVod(t, db, 2, 0, nil, 0, 0, 0, 0, nil) // never hit → hits_at NULL

	snaps := NewGormSnapshotStore(db)

	snap, err := snaps.FindSnapshot(ctx, 1)
	if err != nil {
		t.Fatalf("FindSnapshot(1): %v", err)
	}
	if snap.Hits != 100 || snap.HitsDay != 5 || snap.HitsWeek != 6 || snap.HitsMonth != 7 {
		t.Fatalf("FindSnapshot(1) = %+v, want {100,5,6,7}", snap)
	}
	if snap.HitsAt != hitAt.Unix() {
		t.Fatalf("FindSnapshot(1).HitsAt = %d, want %d", snap.HitsAt, hitAt.Unix())
	}

	snap, err = snaps.FindSnapshot(ctx, 2)
	if err != nil || snap != (counter.Snapshot{}) {
		t.Fatalf("FindSnapshot(2) = %+v (err=%v), want zero (hits_at NULL → 0)", snap, err)
	}

	snap, err = snaps.FindSnapshot(ctx, 999)
	if err != nil || snap != (counter.Snapshot{}) {
		t.Fatalf("FindSnapshot(999) = %+v (err=%v), want zero snapshot, nil error", snap, err)
	}
}

// TestGormSnapshotStoreWriteSnapshot pins the write half: a rolling write
// persists all five columns with hits_at as a DATETIME; a HitsAt==0 write keeps
// hits_at NULL (never 1970-01-01); and a write for a missing row is a silent
// no-op (v11 UPDATE ... JOIN never inserts).
func TestGormSnapshotStoreWriteSnapshot(t *testing.T) {
	db := openCounterDB(t)
	ctx := context.Background()

	seedVod(t, db, 1, 0, nil, 10, 1, 2, 3, nil)

	snaps := NewGormSnapshotStore(db)

	hitAt := time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)
	if err := snaps.WriteSnapshot(ctx, 1, counter.Snapshot{
		Hits: 17, HitsDay: 3, HitsWeek: 4, HitsMonth: 5, HitsAt: hitAt.Unix(),
	}); err != nil {
		t.Fatalf("WriteSnapshot rolling: %v", err)
	}
	snap, _ := snaps.FindSnapshot(ctx, 1)
	if snap.Hits != 17 || snap.HitsDay != 3 || snap.HitsWeek != 4 || snap.HitsMonth != 5 || snap.HitsAt != hitAt.Unix() {
		t.Fatalf("after rolling write = %+v, want {17,3,4,5,%d}", snap, hitAt.Unix())
	}

	// HitsAt==0 write must keep hits_at NULL (never 1970-01-01).
	if err := snaps.WriteSnapshot(ctx, 1, counter.Snapshot{
		Hits: 20, HitsDay: 3, HitsWeek: 4, HitsMonth: 5, HitsAt: 0,
	}); err != nil {
		t.Fatalf("WriteSnapshot HitsAt==0: %v", err)
	}
	var raw struct {
		HitsAt *time.Time `gorm:"column:hits_at"`
	}
	if err := db.Table("vod").Select("hits_at").Where("id = ?", 1).Take(&raw).Error; err != nil {
		t.Fatalf("read raw hits_at: %v", err)
	}
	if raw.HitsAt != nil {
		t.Fatalf("hits_at after HitsAt==0 write = %v, want NULL", raw.HitsAt)
	}

	// Missing row: write is a silent no-op, never inserts.
	if err := snaps.WriteSnapshot(ctx, 999, counter.Snapshot{
		Hits: 1, HitsDay: 1, HitsWeek: 1, HitsMonth: 1, HitsAt: hitAt.Unix(),
	}); err != nil {
		t.Fatalf("WriteSnapshot(missing): %v", err)
	}
	var n int64
	if err := db.Table("vod").Where("id = ?", 999).Count(&n).Error; err != nil || n != 0 {
		t.Fatalf("missing id 999 rows = %d (err=%v), want 0", n, err)
	}
}

// TestGormSnapshotStoreRoundTripsMaxCount proves the uint32 column cap
// (4294967295) round-trips through the adapter without SQLite truncation — the
// saturation clamp (counter.MaxCount) is applied by the counter merge before
// this adapter writes, so the full cap must survive the write/read cycle.
func TestGormSnapshotStoreRoundTripsMaxCount(t *testing.T) {
	db := openCounterDB(t)
	ctx := context.Background()
	seedVod(t, db, 1, 0, nil, 0, 0, 0, 0, nil)
	snaps := NewGormSnapshotStore(db)

	hitAt := time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)
	if err := snaps.WriteSnapshot(ctx, 1, counter.Snapshot{
		Hits: counter.MaxCount, HitsDay: counter.MaxCount, HitsWeek: counter.MaxCount, HitsMonth: counter.MaxCount, HitsAt: hitAt.Unix(),
	}); err != nil {
		t.Fatalf("WriteSnapshot max: %v", err)
	}
	snap, _ := snaps.FindSnapshot(ctx, 1)
	if snap.Hits != counter.MaxCount || snap.HitsDay != counter.MaxCount || snap.HitsWeek != counter.MaxCount || snap.HitsMonth != counter.MaxCount {
		t.Fatalf("round-trip MaxCount = %+v, want all MaxCount", snap)
	}
}
