package bufferflush

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// hitsSchemaDDL is the minimal synthetic schema for the hit-flusher regression
// tests: the five counter columns the flusher reads/writes, plus a name column
// so the row is a realistic business row.
var hitsSchemaDDL = []string{
	`CREATE TABLE vod (
		id INTEGER PRIMARY KEY,
		name TEXT NOT NULL DEFAULT '',
		hits INTEGER NOT NULL DEFAULT 0,
		hits_day INTEGER NOT NULL DEFAULT 0,
		hits_week INTEGER NOT NULL DEFAULT 0,
		hits_month INTEGER NOT NULL DEFAULT 0,
		hits_at DATETIME
	)`,
	`CREATE TABLE live (
		id INTEGER PRIMARY KEY,
		name TEXT NOT NULL DEFAULT '',
		hits INTEGER NOT NULL DEFAULT 0,
		hits_day INTEGER NOT NULL DEFAULT 0,
		hits_week INTEGER NOT NULL DEFAULT 0,
		hits_month INTEGER NOT NULL DEFAULT 0,
		hits_at DATETIME
	)`,
}

func openHitsDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "hits.db")
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, s := range hitsSchemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func seedHitsRow(t *testing.T, db *gorm.DB, table string, id int, hits, day, week, month uint32, hitsAt *time.Time) {
	t.Helper()
	if err := db.Exec(
		"INSERT INTO "+table+" (id, name, hits, hits_day, hits_week, hits_month, hits_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
		id, "synthetic", hits, day, week, month, hitsAt,
	).Error; err != nil {
		t.Fatalf("seed %s %d: %v", table, id, err)
	}
}

func readHits(t *testing.T, db *gorm.DB, table string, id int) (hits, day, week, month uint32) {
	t.Helper()
	row := struct {
		Hits      uint32 `gorm:"column:hits"`
		HitsDay   uint32 `gorm:"column:hits_day"`
		HitsWeek  uint32 `gorm:"column:hits_week"`
		HitsMonth uint32 `gorm:"column:hits_month"`
	}{}
	if err := db.Table(table).Select("hits", "hits_day", "hits_week", "hits_month").Where("id = ?", id).Take(&row).Error; err != nil {
		t.Fatalf("read %s %d: %v", table, id, err)
	}
	return row.Hits, row.HitsDay, row.HitsWeek, row.HitsMonth
}

// TestVodHitsFlusherRollingMerge 锁定 vod_hits 复用 vod/counter.Merge（滚动口径）：
// 同日点击累加、跨日 hits_day 归零为该块增量、hits 恒累加。
func TestVodHitsFlusherRollingMerge(t *testing.T) {
	db := openHitsDB(t)
	now := time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)
	seedHitsRow(t, db, "vod", 1, 100, 10, 20, 30, &now)
	seedHitsRow(t, db, "vod", 2, 5, 0, 0, 0, nil) // never hit → hits_at NULL

	f := VodHitsFlusher().(*hitFlusher)
	f.now = func() time.Time { return now }
	if err := f.UpsertChunk(context.Background(), db, map[string]map[string]uint32{
		"1": {"hits": 7},
		"2": {"hits": 3},
	}); err != nil {
		t.Fatalf("UpsertChunk: %v", err)
	}

	// id=1: same day → day/week/month accumulate; hits 107.
	if h, d, w, m := readHits(t, db, "vod", 1); h != 107 || d != 17 || w != 27 || m != 37 {
		t.Fatalf("vod 1 = hits=%d day=%d week=%d month=%d, want 107/17/27/37", h, d, w, m)
	}
	// id=2: never hit (hits_at NULL) → day/week/month reset to n; hits 8.
	if h, d, w, m := readHits(t, db, "vod", 2); h != 8 || d != 3 || w != 3 || m != 3 {
		t.Fatalf("vod 2 = hits=%d day=%d week=%d month=%d, want 8/3/3/3", h, d, w, m)
	}
}

// TestVodHitsTotalFlusher 锁定 vod_hits_total 复用 vod/counter.MergeTotal：只累加
// hits 一列，不碰 hits_day/week/month。
func TestVodHitsTotalFlusher(t *testing.T) {
	db := openHitsDB(t)
	seedHitsRow(t, db, "vod", 1, 10, 1, 2, 3, nil)
	if err := VodHitsTotalFlusher().UpsertChunk(context.Background(), db, map[string]map[string]uint32{
		"1": {"hits": 5},
	}); err != nil {
		t.Fatalf("UpsertChunk: %v", err)
	}
	if h, d, w, m := readHits(t, db, "vod", 1); h != 15 || d != 1 || w != 2 || m != 3 {
		t.Fatalf("vod 1 = hits=%d day=%d week=%d month=%d, want 15/1/2/3", h, d, w, m)
	}
}

// TestVodHitsTotalFlusherLeavesHitsAtNull 锁定 totalOnly 不重写 hits_at 等无关列：
// v11 ContentHitsFlusher(totalOnly=true) 只发 `SET hits = ...`，绝不把 NULL hits_at
// 写成 1970-01-01（check-command-2 P1#2 修复）。
func TestVodHitsTotalFlusherLeavesHitsAtNull(t *testing.T) {
	db := openHitsDB(t)
	seedHitsRow(t, db, "vod", 1, 10, 1, 2, 3, nil) // hits_at NULL
	if err := VodHitsTotalFlusher().UpsertChunk(context.Background(), db, map[string]map[string]uint32{
		"1": {"hits": 5},
	}); err != nil {
		t.Fatalf("UpsertChunk: %v", err)
	}
	// 直接读原始值：NULL 仍是 NULL（不出现 1970-01-01 的非零值）。
	var raw sql.NullString
	if err := db.Raw("SELECT hits_at FROM vod WHERE id = 1").Scan(&raw).Error; err != nil {
		t.Fatalf("read raw hits_at: %v", err)
	}
	if raw.Valid {
		t.Fatalf("vod 1 hits_at = %q, want NULL (totalOnly must not touch hits_at)", raw.String)
	}
	if h, d, w, m := readHits(t, db, "vod", 1); h != 15 || d != 1 || w != 2 || m != 3 {
		t.Fatalf("vod 1 = hits=%d day=%d week=%d month=%d, want 15/1/2/3", h, d, w, m)
	}
}

// TestLiveHitsFlusherNonRolling 锁定 live_hits 复用 live/hits.Merge（非滚动）：四列
// 无条件累加、从不归零。
func TestLiveHitsFlusherNonRolling(t *testing.T) {
	db := openHitsDB(t)
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seedHitsRow(t, db, "live", 1, 10, 40, 50, 60, &old)
	now := time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)
	f := LiveHitsFlusher().(*hitFlusher)
	f.now = func() time.Time { return now }
	if err := f.UpsertChunk(context.Background(), db, map[string]map[string]uint32{
		"1": {"hits": 4},
	}); err != nil {
		t.Fatalf("UpsertChunk: %v", err)
	}
	// 40 天前命中也不归零：day/week/month 均累加。
	if h, d, w, m := readHits(t, db, "live", 1); h != 14 || d != 44 || w != 54 || m != 64 {
		t.Fatalf("live 1 = hits=%d day=%d week=%d month=%d, want 14/44/54/64", h, d, w, m)
	}
}

// TestHitFlusherDropsMissingRow 锁定 v11 UPDATE ... JOIN 语义：不存在的 id 不重建、
// 不报错。
func TestHitFlusherDropsMissingRow(t *testing.T) {
	db := openHitsDB(t)
	if err := VodHitsFlusher().UpsertChunk(context.Background(), db, map[string]map[string]uint32{
		"999": {"hits": 5},
	}); err != nil {
		t.Fatalf("UpsertChunk: %v", err)
	}
	var n int64
	_ = db.Raw("SELECT COUNT(*) FROM vod WHERE id = 999").Scan(&n)
	if n != 0 {
		t.Fatalf("missing id 999 was inserted, want dropped")
	}
}
